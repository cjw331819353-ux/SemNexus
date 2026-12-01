"""M6.5 決策表與參數經發布後仍可解釋。"""

import json

from conftest import ok

V = "/api/v1"


def test_decision_rules(api, ids):
    """檢查重疊、缺口、值成員、參數覆寫與模板。"""
    d = ids.code("rules")
    ok(api.admin.post(f"{V}/domains", json={"code": d, "name": d}), 201)
    manifest = {"domain": d, "entities": [{"code": "buyer", "name": "買家", "attributes": [
        {"code": "key", "name": "鍵", "kind": "identifier", "is_key": True, "data_type": "integer"},
        {"code": "spend", "name": "消費", "kind": "measure", "data_type": "integer",
         "value_domain": {"kind": "range", "min": 0, "max": 100}},
        {"code": "tier", "name": "等級", "kind": "dimension", "data_type": "string"}]}],
        "dim_values": [{"code": n, "name": n} for n in ["high", "low"]],
        "term_relations": [{"from": n, "to": "tier", "rel_type": "value_of"} for n in ["high", "low"]]}
    report = ok(api.writer.post(f"{V}/metamodel:import", json=manifest))
    assert report["applied"], report
    for term in report["items"]:
        ok(api.writer.post(f"{V}/terms/{term['id']}:submit"))
        ok(api.reviewer.post(f"{V}/terms/{term['id']}:approve"))
    spec = {"kind": "classification", "entity": "buyer", "target_attr": "tier",
            "decision": {"hit_policy": "unique", "input": {"attr": "spend"},
            "rows": [{"when": {"op": "ge", "values": [50]}, "output": "high"},
                     {"when": {"op": "gt", "values": [40]}, "output": "low"}]}}
    def add(code, spec):
        """建立規則並返回可進行生命週期操作的 URL。"""
        t = ok(api.writer.post(f"{V}/terms", json={"domain": d, "code": code, "name": code, "term_type": "rule", "spec": spec}), 201)
        return f"{V}/terms/{t['id']}"
    rule = add("classify", spec)
    issues = str(ok(api.reader.post(rule+":validate"))["issues"])
    assert "重疊" in issues and "缺口" in issues
    spec["decision"]["rows"][1]["when"] = {"op": "lt", "values": [50]}
    ok(api.writer.patch(rule, json={"spec": spec}))
    ok(api.writer.post(rule+":submit"))
    ok(api.reviewer.post(rule+":approve"))
    expanded = ok(api.reader.get(f"{V}/rules/{d}:classify/explain"))
    assert len(expanded["rows"]) == 2 and expanded["decision"]["rows"][0]["output"]["code"] == "high"
    f = {"kind": "filter", "entity": "buyer", "parameters": [{"code": "threshold", "data_type": "integer", "default": 50}],
         "condition": {"attr": "spend", "op": "ge", "values": [{"param": "threshold"}]}, "explanation": "門檻 {threshold}"}
    filt = add("minimum", f)
    ok(api.writer.post(filt+":submit"))
    ok(api.reviewer.post(filt+":approve"))
    url = f"{V}/rules/{d}:minimum/explain"
    assert ok(api.reader.get(url, params={"parameters": json.dumps({"threshold": 70})}))["explanation"] == "門檻 70"
    assert api.reader.get(url, params={"parameters": '{"threshold":"文字"}'}).status_code == 422
