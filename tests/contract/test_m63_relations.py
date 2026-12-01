"""M6.3 驗證雙路徑、抽樣基數、證據歷史與來源實體修訂。"""

from conftest import ok

V = "/api/v1"


def test_routes_and_cardinality(api, ids, warehouse):
    """讓同一物理鍵出現兩次，觀察資料反例如何改變可選維度路徑。"""
    dom, schema = ids.code("route"), ids.code("routewh")
    ok(api.admin.post(f"{V}/domains", json={"code": dom, "name": dom}), 201)
    warehouse.create_orders(schema)
    try:
        _verify(api, dom, schema, warehouse)
    finally:
        warehouse.drop_schema(schema)


def _verify(api, dom, schema, warehouse):
    """從目錄同步、鍵綁定一路測到發布後的關係審批。"""
    table = f"{warehouse.ident(schema)}.{warehouse.ident('orders')}"
    ref = f"{dom}:{table}"
    for i in [1, 2]:
        warehouse.execute(f"INSERT INTO {table} (id,dt,status) VALUES ({i},CURRENT_DATE,'A')")
    ok(api.admin.post(f"{V}/datasources", json={"code": dom, "name": dom, "kind": "sql",
       "credential_ref": "env:SEMNEXUS_DS_CONTRACT_WH_URL", "config": {"schemas": [schema]}}), 201)
    assert ok(api.admin.post(f"{V}/datasources/{dom}:sync"))["status"] == "success"
    model = {"domain": dom, "entities": [
        {"code": entity, "name": entity, "primary_dataset": ref, "attributes": [
            {"code": f"{entity}.key", "name": "鍵", "kind": "identifier", "data_type": "string", "is_key": True},
            {"code": f"{entity}.state", "name": "狀態", "kind": "dimension", "data_type": "string"}]}
        for entity in ["orders", "region"]], "entity_relations": [
        {"from": "orders", "to": "region", "cardinality": "many_to_one", "name": name,
         "to_role": name, "join_keys": [{"from": "orders.key", "to": "region.key"}]}
        for name in ["delivery", "store"]]}
    report = ok(api.writer.post(f"{V}/metamodel:import", json=model))
    ids = {x["code"]: x["id"] for x in report["items"]}
    for entity in ["orders", "region"]:
        ok(api.writer.post(f"{V}/terms/{ids[entity+'.key']}/field-bindings", json={
            "dataset": ref, "field": warehouse.ident("status"), "role": "key"}), 201)
    metric = {"kind": "atomic", "aggregation": "count", "measure": "orders.key", "dimensions": ["region.state"]}
    t = ok(api.writer.post(f"{V}/terms", json={"domain": dom, "code": "count", "name": "數量",
           "term_type": "metric", "spec": metric}), 201)
    url = f"{V}/terms/{t['id']}"
    assert "via" in str(ok(api.reader.post(url+":validate"))["issues"])
    metric["dimensions"] = [{"attr": "region.state", "via": ["delivery"]}]
    ok(api.writer.patch(url, json={"spec": metric}))
    assert ok(api.reader.post(url+":validate"))["valid"]
    rel = f"{V}/entity-relations/{ids['delivery']}"
    assert api.reader.post(rel+":verify").status_code == 403
    evidence = ok(api.writer.post(rel+":verify"))
    assert evidence["state"] == "failed" and evidence["result"]["from"]["max_matches"] == 2, evidence["result"]
    assert not ok(api.reader.post(url+":validate"))["valid"]
    history = ok(api.reader.get(f"{V}/evidence", params={"subject_kind": "entity_relation", "subject_id": ids["delivery"]}))
    assert history[0]["id"] == evidence["id"]
    owner = f"{V}/terms/{ids['orders']}"
    for phase, client in [("submit", api.writer), ("approve", api.reviewer)]:
        ok(client.post(owner+":"+phase))
    assert ok(api.writer.patch(rel, json={"label": "收貨區域"}))["pending"]
    rows = ok(api.reader.get(f"{V}/entity-relations", params={"entity": ids["orders"]}))
    assert not any(r.get("label") == "收貨區域" for r in rows)
    pending = ok(api.reader.get(owner+"/revision"))
    assert any(r.get("label") == "收貨區域" for r in pending["entity_relations"])
    ok(api.writer.post(owner+":submit"))
    ok(api.reviewer.post(owner+":approve"))
    rows = ok(api.reader.get(f"{V}/entity-relations", params={"entity": ids["orders"]}))
    assert any(r.get("label") == "收貨區域" and r["verification_state"] == "rejected" for r in rows)
