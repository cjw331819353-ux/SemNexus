"""契約：數據綁定層——SQL / OpenAPI 數據源同步、映射清單導入、字段消失與恢復、憑據脫敏。"""

from pathlib import Path

import yaml
from conftest import eventually, ok

V1 = "/api/v1"
DEMO = Path(__file__).resolve().parents[2] / "scripts" / "demo"


def _manifest(dom: str, wh: str, api_src: str, orders: str, amount: str, level: str) -> str:
    return f"""
version: 1
bindings:
  - {{term: {dom}/revenue, source: {wh}, dataset: {orders}, field: {amount}, role: metric,
     expression: SUM(amount), filter: "status = 'PAID'", is_primary: true}}
  - {{term: {dom}/vip, source: {wh}, dataset: {orders}, field: {level}, operator: in,
     values: [VIP3, VIP4]}}
  - {{term: {dom}/revenue, source: {api_src}, dataset: getTradeStats, field: response.data.gmv,
     role: metric}}
  - {{term: {dom}/vip, source: {api_src}, dataset: getTradeStats, field: query.customer_level,
     operator: in, values: [VIP3, VIP4]}}
"""


def _post_yaml(api, text: str, **params):
    return api.admin.post(
        f"{V1}/bindings:import",
        params=params,
        content=text.encode(),
        headers={"Content-Type": "application/yaml"},
    )


def test_data_binding_flow(api, ids, warehouse):
    dom, wh, src, schema = ids.code("dbt"), ids.code("wh"), ids.code("api"), ids.code("wh")

    # ---- 術語 ----
    ok(api.admin.post(f"{V1}/domains", json={"code": dom, "name": "綁定測試"}), 201)
    terms = {}
    for code, name, ttype, alias in [
        ("revenue", "营收额", "metric", "进账"),
        ("vip", "贵宾客户", "dim_value", "大金主客"),
    ]:
        t = ok(
            api.admin.post(
                f"{V1}/terms",
                json={
                    "domain": dom,
                    "code": code,
                    "name": name,
                    "term_type": ttype,
                    "aliases": [{"text": alias}],
                },
            ),
            201,
        )
        ok(api.admin.post(f"{V1}/terms/{t['id']}:submit"))
        ok(api.admin.post(f"{V1}/terms/{t['id']}:approve"))
        terms[code] = t

    # ---- 物理數倉 ----
    warehouse.create_orders(schema)
    try:
        _run_flow(api, warehouse, dom, wh, src, schema, terms)
    finally:
        warehouse.drop_schema(schema)


def _run_flow(api, warehouse, dom, wh, src, schema, terms):
    # 平台同步後看到的名字（Oracle 為大寫）
    n = warehouse.ident
    orders = f"{n(schema)}.{n('orders')}"
    # ---- 數據源校驗 ----
    bad = api.admin.post(
        f"{V1}/datasources",
        json={
            "code": f"{wh}_leak",
            "name": "x",
            "kind": "sql",
            "credential_ref": "env:X",
            "config": {"password": "p"},
        },
    )
    assert bad.status_code == 422 and "credential_ref" in bad.json()["detail"]
    assert (
        api.admin.post(
            f"{V1}/datasources", json={"code": f"{wh}_nocred", "name": "x", "kind": "sql"}
        ).status_code
        == 422
    )

    # ---- SQL 數據源 ----
    ok(
        api.admin.post(
            f"{V1}/datasources",
            json={
                "code": wh,
                "name": "測試數倉",
                "kind": "sql",
                "domain": dom,
                "credential_ref": "env:SEMNEXUS_DS_CONTRACT_WH_URL",
                "config": {"schemas": [schema], "exclude": ["tmp_*"]},
            },
        ),
        201,
    )
    assert ok(api.admin.post(f"{V1}/datasources/{wh}:test"))["ok"] is True

    dry = ok(api.admin.post(f"{V1}/datasources/{wh}:sync", params={"dry_run": True}))
    assert dry["status"] == "success" and dry["stats"]["datasets_added"] == 1
    assert ok(api.reader.get(f"{V1}/datasets", params={"source": wh})) == []

    run = ok(api.admin.post(f"{V1}/datasources/{wh}:sync"))
    assert run["status"] == "success", run
    assert (run["stats"]["datasets_added"], run["stats"]["fields_added"]) == (1, 5)
    ds = ok(api.reader.get(f"{V1}/datasets/{wh}:{orders}"))
    assert ds["description"] == "订单明细" and ds["kind"] == "table" and ds["ref"] == f"{wh}:{orders}"
    cols = {f["name"]: f for f in ds["fields"]}
    assert cols[n("id")]["props"]["primary_key"] and cols[n("dt")]["required"]
    assert cols[n("amount")]["description"] == "订单金额"

    # ---- OpenAPI 數據源 ----
    spec = yaml.safe_load((DEMO / "trade_api.yaml").read_text(encoding="utf-8"))
    ok(
        api.admin.post(
            f"{V1}/datasources",
            json={"code": src, "name": "交易 API", "kind": "openapi", "config": {"spec": spec}},
        ),
        201,
    )
    assert ok(api.admin.post(f"{V1}/datasources/{src}:sync"))["status"] == "success"
    info = ok(api.reader.get(f"{V1}/datasources/{src}"))
    assert info["dataset_count"] == 2 and info["config"]["spec"]["inline"] is True
    op = ok(api.reader.get(f"{V1}/datasets/{src}:getTradeStats"))
    assert op["kind"] == "api" and op["props"]["method"] == "GET"
    assert {"query.customer_level", "response.data.gmv"} <= {f["name"] for f in op["fields"]}

    # ---- 映射清單 ----
    manifest = _manifest(dom, wh, src, orders, n("amount"), n("level"))
    plan = ok(_post_yaml(api, manifest, dry_run=True))
    assert (plan["applied"], plan["created"]) == (False, 4)
    looked = ok(
        api.reader.post(f"{V1}/bindings/lookup", json={"term_ids": [terms["revenue"]["id"]]})
    )
    assert looked[0]["field_bindings"] == []

    wrong = manifest.replace(
        "field: response.data.gmv,\n     role: metric",
        "field: query.start_date,\n     role: metric",
    )
    resp = _post_yaml(api, wrong)
    assert resp.status_code == 422
    errs = [i for i in resp.json()["items"] if i["action"] == "error"]
    assert len(errs) == 1 and "響應字段" in errs[0]["error"]

    assert ok(_post_yaml(api, manifest))["created"] == 4
    again = ok(_post_yaml(api, manifest))
    assert (again["created"], again["unchanged"]) == (0, 4)

    # ---- 歸一化返回表 + API 兩種綁定 ----
    def both_kinds():
        res = ok(api.reader.post(f"{V1}/normalize", json={"text": "大金主客的进账", "domain": dom}))
        ents = {e["term"]["code"]: e for e in res["entities"]}
        assert {"revenue", "vip"} <= set(ents), res
        return ents

    ents = eventually(both_kinds)
    kinds = {b["dataset_kind"]: b for b in ents["revenue"]["field_bindings"]}
    assert set(kinds) == {"table", "api"}
    assert kinds["table"]["dataset_ref"] == f"{wh}:{orders}"
    assert kinds["api"]["api"]["method"] == "GET" and kinds["api"]["json_path"] == "$.data.gmv"
    vm_api = next(v for v in ents["vip"]["value_mappings"] if v["dataset_kind"] == "api")
    assert vm_api["location"] == "query" and vm_api["values"] == ["VIP3", "VIP4"]
    field_rows = ok(api.reader.get(f"{V1}/terms/{terms['revenue']['id']}/field-bindings"))
    remote = next(row for row in field_rows if row["dataset_kind"] == "api")
    evidence = ok(api.writer.post(f"{V1}/field-bindings/{remote['id']}:verify"))
    assert evidence["state"] == "unsupported" and "rows" not in evidence["result"]

    # ---- 字段消失 → missing、綁定下線、健康檢查報告 ----
    warehouse.drop_column(schema, "orders", "amount")
    run = ok(api.admin.post(f"{V1}/datasources/{wh}:sync"))
    assert run["stats"]["fields_missing"] == 1
    assert run["stats"]["broken_bindings"][0]["term"] == f"{dom}/revenue"
    health = ok(api.reader.get(f"{V1}/datasources/{wh}/health"))
    assert health["fields_missing"] == 1 and len(health["broken_bindings"]) == 1
    served = ok(
        api.reader.post(f"{V1}/bindings/lookup", json={"term_ids": [terms["revenue"]["id"]]})
    )
    assert [b["dataset_kind"] for b in served[0]["field_bindings"]] == ["api"]
    managed = ok(api.reader.get(f"{V1}/terms/{terms['revenue']['id']}/field-bindings"))
    assert len(managed) == 2
    assert (
        api.admin.post(
            f"{V1}/terms/{terms['revenue']['id']}/field-bindings",
            json={"dataset": f"{wh}:{orders}", "field": n("amount"), "role": "metric"},
        ).status_code
        == 422
    )

    warehouse.add_decimal_column(schema, "orders", "amount")
    run = ok(api.admin.post(f"{V1}/datasources/{wh}:sync"))
    assert run["stats"]["fields_restored"] == 1 and run["stats"]["broken_bindings"] == []

    # ---- 有綁定時不能刪數據源；運行記錄可查 ----
    assert api.admin.delete(f"{V1}/datasources/{wh}").status_code == 409
    runs = ok(api.reader.get(f"{V1}/datasources/{wh}/sync-runs"))
    assert len(runs) == 4 and runs[-1]["dry_run"] is True


def test_credentials_never_leak(api, ids):
    code = ids.code("badsrc")
    ok(
        api.admin.post(
            f"{V1}/datasources",
            json={
                "code": code,
                "name": "x",
                "kind": "sql",
                "credential_ref": "env:SEMNEXUS_DS_CONTRACT_BAD_URL",
            },
        ),
        201,
    )
    t = ok(api.admin.post(f"{V1}/datasources/{code}:test"))
    assert t["ok"] is False and "topsecret" not in t["error"]
    run = ok(api.admin.post(f"{V1}/datasources/{code}:sync"))
    assert run["status"] == "failed" and "topsecret" not in run["error"]
    assert "topsecret" not in api.reader.get(f"{V1}/datasources").text
    assert (
        api.reader.post(
            f"{V1}/datasources",
            json={"code": ids.code("x"), "name": "x", "kind": "sql", "credential_ref": "env:A"},
        ).status_code
        == 403
    )
