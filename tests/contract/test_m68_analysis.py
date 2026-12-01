"""M6.8 驗證同一實體的兩個角色與指標、維度、操作矩陣。"""

from conftest import eventually, ok

V = "/api/v1"


def test_model_contract(api, ids):
    """建立雙區域模型，確認角色查詢、未授權拒絕、標籤與解析結果一致。"""
    d, group = ids.code("matrix"), ids.code("mxgroup")
    ok(api.admin.post(f"{V}/domains", json={"code": d, "name": d}), 201)
    metric_name = "獨有銷售額" + d
    manifest = {"domain": d, "entities": [{"code": e, "name": e, "attributes": [
        {"code": e+".id", "name": e+"鍵", "kind": "identifier", "data_type": "integer", "is_key": True},
        {"code": e+".city", "name": "城市", "kind": "dimension", "data_type": "string"}]} for e in ["sale", "region"]],
        "entity_relations": [{"name": n, "from": "sale", "to": "region", "cardinality": "many_to_one",
                              "join_keys": [{"from": "sale.id", "to": "region.id"}]} for n in ["ship", "store"]],
        "metrics": [{"code": "sales", "name": metric_name, "kind": "atomic", "aggregation": "count", "measure": "sale.id",
                     "dimensions": [{"attr": "region.city", "via": ["ship"]}]}],
        "models": [{"code": "sales_model", "name": "銷售分析", "model_kind": "analytical", "fact_entity": "sale",
                    "metrics": ["sales"], "roles": [{"role_code": n, "role_kind": "dimension",
                    "entity": "region", "via": [n]} for n in ["ship", "store"]],
                    "dimensions": [{"role_code": n, "attr": "region.city", "operations": ops}
                                   for n, ops in [("ship", ["group", "filter"]), ("store", ["group"])]]}]}
    report = ok(api.writer.post(f"{V}/metamodel:import", params={"change_set": group}, json=manifest))
    assert report["applied"], report
    url = f"{V}/change-sets/{group}"
    ok(api.writer.post(url+":submit"))
    ok(api.reviewer.post(url+":approve"))
    model = f"{V}/models/{d}:sales_model"
    for release in ["", f"{d}@v1"]:
        if release:
            ok(api.reviewer.post(f"{V}/domains/{d}/releases", json={"tag": "v1"}), 201)
        params = {"release": release} if release else {}
        r = ok(api.reader.get(model, params=params))
        assert {x["role_code"]: x["via"] for x in r["roles"]} == {"ship": ["ship"], "store": ["store"]}
        assert [row["metrics"][0]["code"] for row in r["matrix"]] == ["sales", "sales"]
        permitted = {**params, "metric": "sales", "dimension": "region.city", "role": "ship", "operation": "filter"}
        ok(api.reader.get(model, params=permitted))
        assert api.reader.get(model, params={**permitted, "role": "store"}).status_code == 422
        def probe(params=params):
            """等待詞典索引，連同固定發布核對模型成員的解析結果。"""
            hit = ok(api.reader.post(f"{V}/resolve", json={**params, "domain": d, "phrases": [metric_name]}))["results"][0]
            assert f"{d}:sales_model" in hit.get("models", [])
        eventually(probe)
