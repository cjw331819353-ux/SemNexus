"""端到端：需要 PostgreSQL（pgvector）。設置 SEMNEXUS_TEST_DATABASE_URL 後運行：

make test-integration
"""

import os

import pytest

TEST_DB = os.environ.get("SEMNEXUS_TEST_DATABASE_URL")
pytestmark = pytest.mark.skipif(not TEST_DB, reason="SEMNEXUS_TEST_DATABASE_URL 未設置")

ADMIN = {"Authorization": "Bearer test-admin"}
READER = {"X-API-Key": "test-reader"}


@pytest.fixture(scope="module")
def client():
    from sqlalchemy import create_engine, text
    from sqlalchemy.engine import make_url

    url = make_url(TEST_DB)
    admin_engine = create_engine(url.set(database="postgres"), isolation_level="AUTOCOMMIT")
    with admin_engine.connect() as c:
        c.execute(text(f'DROP DATABASE IF EXISTS "{url.database}" WITH (FORCE)'))
        c.execute(text(f'CREATE DATABASE "{url.database}"'))
    admin_engine.dispose()

    os.environ["SEMNEXUS_DATABASE_URL"] = TEST_DB
    os.environ["SEMNEXUS_API_KEYS"] = "test-admin:admin:tester,test-reader:reader:agent"
    os.environ["SEMNEXUS_INDEX_SYNC"] = "true"
    os.environ["SEMNEXUS_LEXICON_REFRESH_SECONDS"] = "0"
    from semnexus.config import get_settings

    get_settings.cache_clear()

    from alembic import command
    from alembic.config import Config

    here = os.path.dirname(__file__)
    cfg = Config(os.path.join(here, "../../alembic.ini"))
    cfg.set_main_option("script_location", os.path.join(here, "../../migrations"))
    command.upgrade(cfg, "head")

    from fastapi.testclient import TestClient

    from semnexus.main import app

    with TestClient(app) as c:
        yield c


def ok(resp, code=200):
    assert resp.status_code == code, resp.text
    return resp.json()


def test_flow(client):
    # 業務域 / 主題域
    for code, name in [("common", "公共"), ("ecommerce", "电商"), ("b2b", "B2B")]:
        ok(client.post("/api/v1/domains", json={"code": code, "name": name}, headers=ADMIN), 201)
    ok(
        client.post(
            "/api/v1/domains/ecommerce/subjects",
            json={"code": "trade", "name": "交易"},
            headers=ADMIN,
        ),
        201,
    )
    ok(
        client.post(
            "/api/v1/domains/ecommerce/subjects",
            json={"code": "order", "name": "订单", "parent_code": "trade"},
            headers=ADMIN,
        ),
        201,
    )
    tree = ok(client.get("/api/v1/domains/ecommerce/subjects", headers=READER))
    assert tree[0]["children"][0]["path"] == "ecommerce.trade.order"

    # 讀者不能寫
    assert (
        client.post("/api/v1/domains", json={"code": "x", "name": "x"}, headers=READER).status_code
        == 403
    )

    # 數據集
    ok(
        client.post(
            "/api/v1/datasets",
            headers=ADMIN,
            json={
                "schema_name": "dw",
                "table_name": "dws_trade_d",
                "fields": [{"name": "gmv_amt"}, {"name": "order_status"}],
            },
        ),
        201,
    )
    ok(
        client.post(
            "/api/v1/datasets",
            headers=ADMIN,
            json={
                "schema_name": "dw",
                "table_name": "dim_customer",
                "fields": [{"name": "customer_level"}],
            },
        ),
        201,
    )

    # 術語
    gmv = ok(
        client.post(
            "/api/v1/terms",
            headers=ADMIN,
            json={
                "domain": "ecommerce",
                "subject": "trade",
                "code": "gmv",
                "name": "成交总额",
                "term_type": "metric",
                "definition": "统计周期内已支付订单的总金额",
                "aliases": [
                    {"text": "GMV", "alias_type": "abbr"},
                    {"text": "流水", "scope_domain": "ecommerce"},
                ],
            },
        ),
        201,
    )
    hvc = ok(
        client.post(
            "/api/v1/terms",
            headers=ADMIN,
            json={
                "domain": "ecommerce",
                "code": "high_value_customer",
                "name": "高价值客户",
                "term_type": "dim_value",
                "aliases": [{"text": "大客", "scope_domain": "ecommerce"}],
            },
        ),
        201,
    )
    ka = ok(
        client.post(
            "/api/v1/terms",
            headers=ADMIN,
            json={
                "domain": "b2b",
                "code": "key_account",
                "name": "大客户",
                "term_type": "dim_value",
                "aliases": [{"text": "大客", "scope_domain": "b2b"}, {"text": "KA"}],
            },
        ),
        201,
    )
    ok(
        client.post(
            f"/api/v1/terms/{gmv['id']}/field-bindings",
            headers=ADMIN,
            json={
                "dataset": "dw.dws_trade_d",
                "field": "gmv_amt",
                "role": "metric",
                "expression": "SUM(gmv_amt)",
                "filter": "order_status <> 'CANCEL'",
                "is_primary": True,
            },
        ),
        201,
    )
    ok(
        client.post(
            f"/api/v1/terms/{hvc['id']}/value-mappings",
            headers=ADMIN,
            json={
                "dataset": "dim_customer",
                "field": "customer_level",
                "operator": "in",
                "values": ["VIP3", "VIP4"],
            },
        ),
        201,
    )

    # 未發布前檢索不到
    assert ok(client.post("/api/v1/search", headers=READER, json={"query": "GMV"}))["hits"] == []
    for t in (gmv, hvc, ka):
        ok(client.post(f"/api/v1/terms/{t['id']}:submit", headers=ADMIN))
        assert (
            ok(client.post(f"/api/v1/terms/{t['id']}:approve", headers=ADMIN))["status"]
            == "published"
        )

    # 檢索
    res = ok(
        client.post(
            "/api/v1/search",
            headers=READER,
            json={"query": "gmv", "include": ["bindings", "explain"]},
        )
    )
    assert res["hits"][0]["term"]["code"] == "gmv"
    assert res["hits"][0]["field_bindings"][0]["expression"] == "SUM(gmv_amt)"
    assert {m["channel"] for m in res["hits"][0]["matched"]} >= {"dict", "bm25"}

    res = ok(
        client.post("/api/v1/search", headers=READER, json={"query": "大客", "domains": ["b2b"]})
    )
    assert [h["term"]["code"] for h in res["hits"]] == ["key_account"]

    res = ok(
        client.post(
            "/api/v1/search", headers=READER, json={"query": "成交", "subject": "ecommerce.trade"}
        )
    )
    assert res["hits"][0]["term"]["code"] == "gmv"

    # 歸一化
    res = ok(
        client.post(
            "/api/v1/normalize",
            headers=READER,
            json={"text": "上個月大客的GMV掉了多少", "domain": "ecommerce", "today": "2026-12-01"},
        )
    )
    ents = {e["text"]: e for e in res["entities"]}
    assert ents["上個月"]["resolved"]["start"] == "2026-11-01"
    assert ents["大客"]["term"]["code"] == "high_value_customer"
    assert ents["大客"]["status"] == "accepted"
    assert ents["大客"]["value_mappings"][0]["values"] == ["VIP3", "VIP4"]
    assert ents["GMV"]["field_bindings"][0]["dataset"] == "dw.dws_trade_d"
    assert res["normalized_text"].startswith("上月高价值客户的成交总额")

    # 反饋糾正 → 自動生成建議 → 審核通過 → 生效
    idx = ents["大客"]["index"]
    fb = ok(
        client.post(
            "/api/v1/feedback",
            headers=READER,
            json={
                "query_id": res["query_id"],
                "entity_index": idx,
                "accepted": False,
                "correct_term_id": ka["id"],
            },
        ),
        201,
    )
    assert fb["suggestion_id"]

    sug = ok(
        client.post(
            "/api/v1/suggestions",
            headers=READER,
            json={"alias": "大金主", "term_id": hvc["id"], "domain": "ecommerce"},
        ),
        201,
    )
    ok(client.post(f"/api/v1/suggestions/{sug['id']}:accept", headers=ADMIN))
    res = ok(
        client.post(
            "/api/v1/normalize",
            headers=READER,
            json={"text": "大金主有多少", "domain": "ecommerce"},
        )
    )
    assert res["entities"][0]["term"]["code"] == "high_value_customer"

    # 解析 + 綁定查詢
    res = ok(
        client.post(
            "/api/v1/resolve",
            headers=READER,
            json={"phrases": ["流水", "KA"], "domain": "ecommerce"},
        )
    )
    assert res["results"][0]["hit"]["term"]["code"] == "gmv"
    res = ok(
        client.post(
            "/api/v1/bindings/lookup",
            headers=READER,
            json={"term_ids": [gmv["id"]], "dataset": "dw.dws_trade_d"},
        )
    )
    assert res[0]["field_bindings"][0]["field"] == "gmv_amt"

    # 主題域移動後路徑更新
    sid = tree[0]["children"][0]["id"]
    moved = ok(client.patch(f"/api/v1/subjects/{sid}", headers=ADMIN, json={"parent_code": ""}))
    assert moved["path"] == "ecommerce.order"
