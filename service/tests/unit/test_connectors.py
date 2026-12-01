import sqlite3
from pathlib import Path

import pytest
import yaml
from pydantic import ValidationError

from semnexus.connectors import ConnectorError, build_connector
from semnexus.connectors.openapi import parse_openapi
from semnexus.connectors.secrets import find_secret_keys, redact, resolve_credential
from semnexus.connectors.sql import SqlConnector
from semnexus.schemas.datasource import BindingManifest, ManifestBinding

DEMO = Path(__file__).resolve().parents[3] / "scripts" / "demo"


# ---------------- OpenAPI ----------------
@pytest.fixture(scope="module")
def api_specs():
    spec = yaml.safe_load((DEMO / "trade_api.yaml").read_text(encoding="utf-8"))
    return {d.name: d for d in parse_openapi(spec)}


def test_openapi_operations(api_specs):
    stats = api_specs["getTradeStats"]
    assert stats.kind == "api"
    assert stats.props["method"] == "GET"
    assert stats.props["path"] == "/v1/trade/stats"
    assert stats.props["base_url"] == "https://trade-api.example.internal"
    assert api_specs["searchCustomers"].props["method"] == "POST"


def test_openapi_params_and_refs(api_specs):
    f = {x.name: x for x in api_specs["getTradeStats"].fields}
    assert f["query.start_date"].required and f["query.start_date"].data_type == "string(date)"
    assert f["query.shop_id"].location == "query"  # 來自 components.parameters 的 $ref
    assert f["response.data.gmv"].json_path == "$.data.gmv"  # 來自 components.schemas 的 $ref
    assert f["response.data.daily[].gmv"].json_path == "$.data.daily[*].gmv"
    assert f["response.data.gmv"].description == "下单金额"


def test_openapi_body_and_array_items(api_specs):
    f = {x.name: x for x in api_specs["searchCustomers"].fields}
    assert f["body.filters.level"].location == "body"
    assert f["body.filters.level"].json_path == "$.filters.level"
    assert f["response.data.items[].level"].props["enum"] == ["VIP1", "VIP2", "VIP3", "VIP4"]
    assert f["body.page"].props["default"] == 1


def test_openapi_filters_and_cycles():
    spec = {
        "openapi": "3.1.0",
        "paths": {
            "/a": {
                "get": {
                    "operationId": "a",
                    "tags": ["x"],
                    "responses": {
                        "200": {
                            "content": {
                                "application/json": {
                                    "schema": {"$ref": "#/components/schemas/Node"}
                                }
                            }
                        }
                    },
                }
            },
            "/b": {"get": {"tags": ["y"], "responses": {}}},
        },
        "components": {
            "schemas": {
                "Node": {
                    "type": "object",
                    "properties": {
                        "name": {"type": ["string", "null"]},
                        "child": {"$ref": "#/components/schemas/Node"},
                    },
                }
            }
        },
    }
    only_x = parse_openapi(spec, {"include_tags": ["x"]})
    assert [d.name for d in only_x] == ["a"]
    names = [f.name for f in only_x[0].fields]
    assert "response.name" in names  # 3.1 的 type 數組
    assert len(names) < 20  # 循環引用不會無限展開
    assert [d.name for d in parse_openapi(spec, {"include_paths": ["/b"]})] == ["get_b"]


def test_swagger2_rejected():
    with pytest.raises(ConnectorError, match="3.x"):
        parse_openapi({"swagger": "2.0", "paths": {}})


# ---------------- SQL ----------------
@pytest.fixture
def sqlite_url(tmp_path):
    path = tmp_path / "dw.db"
    con = sqlite3.connect(path)
    con.executescript("""
        CREATE TABLE dws_trade_d (dt TEXT NOT NULL, shop_id INTEGER NOT NULL, gmv_amt REAL,
                                  PRIMARY KEY (dt, shop_id));
        CREATE TABLE dim_customer (customer_id INTEGER PRIMARY KEY, customer_level TEXT);
        CREATE TABLE tmp_scratch (x INTEGER);
        CREATE VIEW v_gmv AS SELECT dt, SUM(gmv_amt) AS gmv FROM dws_trade_d GROUP BY dt;
    """)
    con.close()
    return f"sqlite:///{path}"


def test_sql_introspect(sqlite_url):
    c = SqlConnector(sqlite_url, {"exclude": ["tmp_*"]})
    assert c.test()["dialect"] == "sqlite"
    specs = {d.name: d for d in c.introspect()}
    assert set(specs) == {"dws_trade_d", "dim_customer", "v_gmv"}
    assert specs["v_gmv"].kind == "view"
    f = {x.name: x for x in specs["dws_trade_d"].fields}
    assert f["dt"].props == {"primary_key": True} and f["dt"].required
    assert f["gmv_amt"].data_type == "REAL" and not f["gmv_amt"].required
    assert [x.ordinal for x in specs["dws_trade_d"].fields] == [0, 1, 2]


def test_sql_include_and_limit(sqlite_url):
    specs = SqlConnector(sqlite_url, {"include": ["dim_*"], "include_views": False}).introspect()
    assert [d.name for d in specs] == ["dim_customer"]
    with pytest.raises(ConnectorError, match="max_tables"):
        SqlConnector(sqlite_url, {"max_tables": 1}).introspect()


def test_sql_bad_url():
    with pytest.raises(ConnectorError):
        SqlConnector("nosuchdialect://x", {}).test()


# ---------------- 憑據 ----------------
def test_credentials(monkeypatch):
    monkeypatch.setenv("DS_URL", "postgresql://u:p@h/db")
    assert resolve_credential("env:DS_URL") == "postgresql://u:p@h/db"
    assert resolve_credential(None) is None
    with pytest.raises(ConnectorError, match="未設置"):
        resolve_credential("env:NOT_SET_XYZ")
    with pytest.raises(ConnectorError, match="格式"):
        resolve_credential("vault:x")
    with pytest.raises(ConnectorError, match="credential_ref"):
        build_connector("sql", {}, None)


def test_secret_hygiene():
    assert find_secret_keys(
        {"schemas": [], "password": "x", "api_key": "y", "spec": {"token": 1}}
    ) == ["password", "api_key"]
    msg = redact("could not connect postgresql://admin:s3cret@db:5432/x; token abc", "abc")
    assert "s3cret" not in msg and "abc" not in msg and "admin:***@" in msg


# ---------------- 清單 ----------------
def test_manifest_item_validation():
    ok = ManifestBinding(
        term="ecommerce/gmv", source="dw", dataset="dw.t", field="c", role="metric"
    )
    assert ok.dataset_ref == "dw:dw.t"
    with pytest.raises(ValidationError, match="role"):
        ManifestBinding(term="t", dataset="d", field="f", role="metric", values=["x"])
    with pytest.raises(ValidationError, match="role"):
        ManifestBinding(term="t", dataset="d", field="f")
    m = BindingManifest.model_validate(yaml.safe_load((DEMO / "bindings.yaml").read_text("utf-8")))
    assert len(m.bindings) == 10
