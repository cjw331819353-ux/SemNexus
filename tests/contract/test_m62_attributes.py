"""M6.2 的時間角色、值域、衍生依賴與受限屬性遮蔽。"""

from conftest import ok

V = "/api/v1"


def test_temporal_domain_and_access(api, ids):
    """經由完整清單建立正例，再逐一測錯配、扇出、不合法字面值與角色權限。"""
    dom, dataset = ids.code("temporal"), ids.code("contact")
    ok(api.admin.post(f"{V}/domains", json={"code": dom, "name": dom}), 201)
    ok(api.writer.post(f"{V}/datasets", json={"table_name": dataset, "fields": [{"name": "phone"}]}), 201)
    model = {"domain": dom, "entities": [
        {"code": "orders", "name": "訂單", "entity_kind": "transaction", "temporal_mode": "event",
         "event_time_attr": "paid", "timezone": "Asia/Taipei", "alternate_keys": [{"key_name": "crm_phone", "attrs": ["phone"]}],
         "attributes": [
             {"code": "key", "name": "編號", "kind": "identifier", "data_type": "integer", "is_key": True},
             {"code": "paid", "name": "支付時間", "kind": "time", "data_type": "timestamp"},
             {"code": "phone", "name": "電話", "kind": "descriptive", "data_type": "string",
              "sensitivity": "restricted", "capabilities": [], "value_domain": {"kind": "pattern", "pattern": "^[0-9]+$"}},
             {"code": "amount", "name": "金額", "kind": "measure", "data_type": "currency",
              "value_domain": {"kind": "range", "min": 0, "max": 100}},
             {"code": "derived", "name": "雙倍", "kind": "derived", "data_type": "decimal", "expression": "{amount} * 2"},
             {"code": "state", "name": "狀態", "kind": "dimension", "data_type": "string",
              "value_domain": {"kind": "enumeration"}}]},
        {"code": "other", "name": "其他", "attributes": [
            {"code": "okey", "name": "編號二", "kind": "identifier", "data_type": "integer", "is_key": True}]}],
        "dim_values": [{"code": "complete", "name": "已完成"}],
        "term_relations": [{"from": "complete", "to": "state", "rel_type": "value_of"}],
        "metrics": [{"code": "total", "name": "總額", "kind": "atomic", "measure": "amount", "aggregation": "sum"}],
        "rules": [{"code": "valid", "name": "已完成訂單", "kind": "filter", "entity": "orders",
                   "condition": {"attr": "state", "op": "eq", "values": ["complete"]}}]}
    inp = ok(api.writer.post(f"{V}/metamodel:import", json=model))
    assert inp["applied"], inp
    terms = {i["code"]: f"{V}/terms/{i['id']}" for i in inp["items"]}

    def spec(code):
        """讀取完整 spec 供後續原樣寫回。"""
        return ok(api.reader.get(terms[code]))["spec"]

    def edit(code, value):
        """透過草稿保存結構，再讀完整性校驗。"""
        ok(api.writer.patch(terms[code], json={"spec": value}))
        return ok(api.reader.post(terms[code]+":validate"))

    entity, metric, attr, rule = spec("orders"), spec("total"), spec("derived"), spec("valid")
    assert entity["alternate_keys"][0]["attrs"][0]["code"] == "phone"
    assert not edit("orders", {**entity, "event_time_attr": "okey"})["valid"]
    assert not edit("orders", {**entity, "temporal_mode": None})["valid"]
    assert edit("orders", {**entity, "abstract": True})["valid"]
    assert not ok(api.reader.post(terms["total"]+":validate"))["valid"]
    assert edit("orders", entity)["valid"]
    assert not edit("total", {**metric, "dimensions": ["phone"]})["valid"]
    assert edit("total", metric)["valid"]
    for field, val in [("state", "missing"), ("phone", "abc"), ("amount", 101)]:
        assert not edit("valid", {**rule, "condition": {"attr": field, "op": "eq", "values": [val]}})["valid"]
    assert edit("valid", rule)["valid"]
    assert not edit("derived", {**attr, "expression": None})["valid"]
    assert not edit("derived", {**attr, "expression": "{okey} + 1"})["valid"]
    assert api.writer.patch(terms["derived"], json={"spec": {**attr, "expression": "{derived}"}}).status_code == 422
    assert edit("derived", attr)["valid"]
    ok(api.writer.post(terms["phone"]+"/field-bindings", json={"dataset": dataset, "field": "phone", "role": "dimension"}), 201)
    for code in ["orders", "key", "paid", "phone", "amount", "derived", "state", "complete", "valid", "total"]:
        ok(api.writer.post(terms[code]+":submit"))
        ok(api.reviewer.post(terms[code]+":approve"))
    release = ok(api.reviewer.post(f"{V}/domains/{dom}/releases", json={"tag": "v1"}), 201)
    phone = int(terms["phone"].rsplit("/", 1)[1])
    for params in [{}, {"release": release["ref"]}]:
        for client, visible in [(api.reader, False), (api.writer, False), (api.reviewer, True)]:
            ctx = ok(client.get(terms["phone"]+"/context", params=params))
            assert ctx["term"]["spec"]["sensitivity"] == "restricted"
            assert bool(ctx["field_bindings"]) == visible
            assert bool(ok(client.get(terms["phone"]+"/field-bindings"))) == visible
            lookup = ok(client.post(f"{V}/bindings/lookup", json={"term_ids": [phone], **params}))
            assert bool(lookup[0]["field_bindings"]) == visible
