"""M6.6 從來源資料與結構漂移到驗證證據及下游影響。"""

from conftest import ok

V = "/api/v1"


def test_binding_drift(api, ids, warehouse):
    """在隔離數倉驗證映射比例，改變欄位型別後重同步。"""
    d, schema = ids.code("drift"), ids.code("driftwh")
    warehouse.create_orders(schema)
    try:
        _exercise(api, d, schema, warehouse)
    finally:
        warehouse.drop_schema(schema)


def _exercise(api, d, schema, wh):
    """同一個狀態字段有三行，兩行被映射，失效後可沿依賴追溯至指標。"""
    ok(api.admin.post(f"{V}/domains", json={"code": d, "name": d}), 201)
    table = f"{wh.ident(schema)}.{wh.ident('orders')}"
    ref = f"{d}:{table}"
    for i, val in enumerate(["paid", "paid", "other"], 1):
        wh.execute(f"INSERT INTO {table} (id,dt,status) VALUES ({i},CURRENT_DATE,'{val}')")
    ok(api.admin.post(f"{V}/datasources", json={"code": d, "name": d, "kind": "sql",
        "credential_ref": "env:SEMNEXUS_DS_CONTRACT_WH_URL", "config": {"schemas": [schema]}}), 201)
    def sync():
        """取得本次結構差異與穩定的資料集摘要。"""
        return ok(api.admin.post(f"{V}/datasources/{d}:sync"))["stats"]
    assert sync()["schema_changes"]
    assert not sync()["schema_changes"]
    manifest = {"domain": d, "entities": [{"code": "orders", "name": "訂單", "primary_dataset": ref,
                 "attributes": [{"code": "id", "name": "鍵", "kind": "identifier", "data_type": "integer", "is_key": True},
                                {"code": "state", "name": "狀態", "kind": "dimension", "data_type": "string"}]}],
                "metrics": [{"code": "count", "name": "筆數", "kind": "atomic", "aggregation": "count",
                             "measure": "id", "dimensions": ["state"]}]}
    report = ok(api.writer.post(f"{V}/metamodel:import", json=manifest))
    terms = {r["code"]: r["id"] for r in report["items"]}
    url = f"{V}/terms/{terms['state']}"
    b = ok(api.writer.post(url+"/field-bindings", json={"dataset": ref, "field": wh.ident("status"),
        "role": "dimension", "priority": 7}), 201)
    assert b["priority"] == 7
    profile = ok(api.writer.post(f"{V}/field-bindings/{b['id']}:verify"))
    assert profile["state"] == "passed" and profile["result"]["distinct"] == 2, profile["result"]
    # 同一狀態對應兩個訂單 id，嚴格層級必須看得到來源中的反例。
    ok(api.writer.post(f"{V}/terms/{terms['id']}/field-bindings", json={
        "dataset": ref, "field": wh.ident("id"), "role": "key"}), 201)
    hier = ok(api.writer.post(f"{V}/terms", json={"domain": d, "code": "levels", "name": "層級",
        "term_type": "hierarchy", "spec": {"levels": [{"attr": "id"}, {"attr": "state"}]}}), 201)
    hier_url = f"{V}/terms/{hier['id']}"
    ev = ok(api.writer.post(f"{V}/hierarchies/{d}:levels:verify"))
    assert ev["state"] == "failed" and ev["result"]["levels"][0]["max_parents"] == 2, ev["result"]
    assert not ok(api.reader.post(hier_url+":validate"))["valid"]
    ok(api.writer.patch(hier_url, json={"spec": {"levels": [{"attr": "state"}, {"attr": "id"}]}}))
    assert ok(api.reader.post(hier_url+":validate"))["valid"]
    ok(api.writer.post(url+"/value-mappings", json={"dataset": ref, "field": wh.ident("status"),
        "operator": "eq", "values": ["paid"]}), 201)
    e = ok(api.writer.post(url+"/value-mappings:verify", params={"suggest": True}))
    assert e["result"]["coverage"] == 2/3 and e["result"]["unmapped_values"] == {"other": 1}
    assert len(e["result"]["suggestions"]) == 1
    for row in report["items"]:
        ok(api.writer.post(f"{V}/terms/{row['id']}:submit"))
        ok(api.reviewer.post(f"{V}/terms/{row['id']}:approve"))
    wh.drop_column(schema, "orders", "status")
    assert sync()["schema_changes"]
    assert ok(api.reader.get(url+"/field-bindings"))[0]["verification_state"] == "stale"
    health = ok(api.reader.get(f"{V}/datasources/{d}/health"))
    assert health["stale_bindings"] == 2 and "count" in [t["code"] for t in health["affected_terms"]]
    assert ok(api.reader.post(f"{V}/terms/{terms['count']}:validate"))["warnings"]
    release = api.reviewer.post(f"{V}/domains/{d}/releases", params={"strict": True}, json={"tag": "stale"})
    assert release.status_code == 409
