"""契約：統一語義元模型（M5.1）。

術語的結構化定義 spec（實體 / 屬性 / 指標 / 規則）、語義關係、實體關係、實體模型、
完整性校驗（:validate）以及提交 / 審批時的強制校驗。示例與 docs/11-semantic-metamodel.md 第 8 節一致。
"""

from conftest import ok

V1 = "/api/v1"


def _issues(api, term_id: int) -> list[str]:
    """運行 :validate，返回 "path: message" 列表。"""
    v = ok(api.reader.post(f"{V1}/terms/{term_id}:validate"))
    assert v["term_id"] == term_id and v["valid"] == (not v["issues"])
    return [f"{i['path']}: {i['message']}" for i in v["issues"]]


def _publish(api, *terms: dict) -> None:
    """按順序提交並審批。"""
    for t in terms:
        ok(api.writer.post(f"{V1}/terms/{t['id']}:submit"))
        ok(api.reviewer.post(f"{V1}/terms/{t['id']}:approve"))


def test_metamodel_flow(api, ids):
    D = ids.code("mm")
    ok(api.admin.post(f"{V1}/domains", json={"code": D, "name": "元模型"}), 201)

    def term(code, name, term_type, spec=None, status=201, client=None):
        body = {"domain": D, "code": code, "name": name, "term_type": term_type}
        if spec is not None:
            body["spec"] = spec
        return ok((client or api.writer).post(f"{V1}/terms", json=body), status)

    def bad(code, term_type, spec, *fragments):
        """保存時的結構校驗失敗：422，且錯誤信息包含全部片段。"""
        body = {"domain": D, "code": code, "name": code, "term_type": term_type, "spec": spec}
        resp = api.writer.post(f"{V1}/terms", json=body)
        assert resp.status_code == 422, resp.text
        for f in fragments:
            assert f in resp.json()["detail"], (f, resp.text)

    # ---------- 實體與屬性 ----------
    order = term("order", "訂單", "entity", {"grain": "一行一筆訂單"})
    assert order["spec"] == {"grain": "一行一筆訂單", "primary_dataset": None, "keys": []}
    buyer = term("buyer", "買家", "entity")
    assert "spec" not in buyer  # 未建模時不返回 spec
    shop = term("shop", "店鋪", "entity", {})

    def attr(code, name, entity, kind, data_type, **extra):
        return term(code, name, "attribute", {"entity": entity, "kind": kind, "data_type": data_type, **extra})

    order_id = attr("order.id", "訂單ID", "order", "identifier", "string", is_key=True)
    buyer_fk = attr("order.buyer_id", "買家ID", "order", "identifier", "string")
    status = term("order.status", "訂單狀態", "dimension", {"entity": "order", "data_type": "string"})
    assert status["spec"]["kind"] == "dimension" and status["spec"]["entity"]["code"] == "order"
    pay_amt = attr("order.pay_amt", "支付金額", "order", "measure", "decimal", unit="元")
    attr("order.pay_time", "支付時間", "order", "time", "datetime", time_grains=["day", "month", "day"])
    buyer_id = attr("buyer.id", "買家ID", f"{D}:buyer", "identifier", "string", is_key=True)
    level = term("buyer.level", "會員等級", "dimension", {"entity": buyer["id"], "data_type": "string"})
    region = term("shop.region", "店鋪地區", "dimension", {"entity": {"id": shop["id"]}, "data_type": "string"})
    assert region["spec"]["entity"]["id"] == shop["id"]  # 引用也可以是帶 id 的對象

    got = ok(api.reader.get(f"{V1}/terms/{order['id']}"))
    assert [k["code"] for k in got["spec"]["keys"]] == ["order.id"]
    pay_time = ok(api.reader.get(f"{V1}/terms", params={"domain": D, "code": "order.pay_time"}))["items"][0]
    assert ok(api.reader.get(f"{V1}/terms/{pay_time['id']}"))["spec"]["time_grains"] == ["day", "month"]

    ok(api.writer.patch(f"{V1}/terms/{order['id']}", json={"spec": {**got["spec"], "temporal_mode": "event", "event_time_attr": "order.pay_time"}}))

    # 保存時的結構校驗
    bad("x1", "attribute", {"entity": "order", "kind": "measure", "data_type": "money"}, "spec.data_type")
    bad("x2", "attribute", {"entity": "order.id", "kind": "measure"}, "spec.entity", "這裡需要 entity")
    bad("x3", "attribute", {"entity": "nope", "kind": "measure"}, "術語不存在：nope")
    bad("x4", "attribute", {"kind": "measure", "colour": "red"}, "spec.colour: 不支持的字段")
    bad("x5", "attribute", {"entity": "order"}, "spec.kind: 必填")
    bad("x6", "dimension", {"entity": "order", "kind": "measure"}, "dimension 類型的術語只能是 dimension 或 time 屬性")
    bad("x7", "time_expr", {"grain": "x"}, "time_expr 類型的術語沒有結構化定義")
    bad("x8", "concept", {"grain": "x"}, "spec.grain")

    # ---------- 實體關係 ----------
    rel_body = {"domain": D, "from": "order", "to": "buyer", "name": "placed_by", "cardinality": "many_to_one",
                "join_keys": [{"from": "order.buyer_id", "to": "buyer.id"}], "description": "下單買家"}
    rel = ok(api.writer.post(f"{V1}/entity-relations", json=rel_body), 201)
    assert (rel["from"]["code"], rel["to"]["code"], rel["cardinality"]) == ("order", "buyer", "many_to_one")
    assert rel["join_keys"] == [{"from": {**rel["join_keys"][0]["from"], "id": buyer_fk["id"]},
                                 "to": {**rel["join_keys"][0]["to"], "id": buyer_id["id"]}}]
    assert api.writer.post(f"{V1}/entity-relations", json=rel_body).status_code == 409
    assert api.reader.post(f"{V1}/entity-relations", json=rel_body).status_code == 403
    wrong_side = {**rel_body, "name": "x", "join_keys": [{"from": "buyer.id", "to": "order.buyer_id"}]}
    resp = api.writer.post(f"{V1}/entity-relations", json=wrong_side)
    assert resp.status_code == 422 and "不屬於該側的實體" in resp.json()["detail"]
    no_domain = {**rel_body, "domain": None, "name": "y"}
    assert "domain:code" in api.writer.post(f"{V1}/entity-relations", json=no_domain).json()["detail"]
    upd = ok(api.writer.patch(f"{V1}/entity-relations/{rel['id']}", json={"description": None}))
    assert upd["description"] is None and upd["name"] == "placed_by"
    assert api.writer.patch(f"{V1}/entity-relations/{rel['id']}", json={"to": "shop"}).status_code == 422
    listed = ok(api.reader.get(f"{V1}/entity-relations", params={"entity": f"{D}:buyer"}))
    assert [r["id"] for r in listed] == [rel["id"]]
    assert api.reader.get(f"{V1}/entity-relations", params={"entity": f"{D}:order.id"}).status_code == 404

    # ---------- 規則 ----------
    paid = term("paid_order", "已支付訂單", "rule", {
        "kind": "filter", "entity": "order",
        "condition": {"and": [{"attr": "order.status", "op": "in", "values": ["PAID", "DONE"]},
                              {"attr": "buyer.level", "op": "ne", "values": ["TEST"]}]}})
    cond = paid["spec"]["condition"]["and"]
    assert cond[0]["attr"]["id"] == status["id"] and cond[1]["attr"]["code"] == "buyer.level"
    assert paid["spec"]["severity"] is None
    bad("r1", "rule", {"kind": "filter", "entity": "order", "condition": {"attr": "order.status", "op": "invalid",
                                                                           "values": [1]}}, "spec.condition.op")
    bad("r2", "rule", {"kind": "filter", "entity": "order", "severity": "error",
                       "condition": {"attr": "order.status", "op": "is_null"}}, "只有 constraint 規則使用 severity")
    bad("r3", "rule", {"kind": "filter", "entity": "order",
                       "condition": {"term": "order.status"}}, "這裡需要 dim_value")
    # 條件取值類型不符、屬性不可達：保存可以，校驗報錯
    odd = term("odd_rule", "異常規則", "rule", {
        "kind": "constraint", "entity": "order",
        "condition": {"or": [{"attr": "order.pay_amt", "op": "eq", "values": ["很多"]},
                             {"attr": "shop.region", "op": "eq", "values": ["east"]}]}})
    assert odd["spec"]["severity"] == "error"
    issues = _issues(api, odd["id"])
    assert any("spec.condition.or[0].values[0]" in i and "decimal" in i for i in issues), issues
    assert any("spec.condition.or[1].attr" in i and "不可到達" in i for i in issues), issues

    # ---------- 指標 ----------
    term("last_30_days", "近30天", "time_expr")
    pay_amount = term("pay_amount", "支付金額", "metric", {
        "kind": "atomic", "measure": "order.pay_amt", "aggregation": "sum",
        "dimensions": ["order.status", "buyer.level"], "default_time_grain": "day", "unit": "元"})
    s = pay_amount["spec"]
    assert (s["kind"], s["aggregation"], s["additivity"], s["measure"]["id"]) == ("atomic", "sum", "additive", pay_amt["id"])
    assert [d["code"] for d in s["dimensions"]] == ["order.status", "buyer.level"]
    buyers = term("pay_buyers", "支付買家數", "metric", {
        "kind": "atomic", "measure": "order.buyer_id", "aggregation": "count_distinct", "dimensions": ["buyer.level"]})
    assert buyers["spec"]["additivity"] == "non_additive"
    derived = term("pay_amount_30d", "近30天支付金額", "metric", {
        "kind": "derived", "base": "pay_amount", "time_period": "last_30_days", "modifiers": ["paid_order"]})
    ds = derived["spec"]
    assert ds["base"]["code"] == "pay_amount" and [m["code"] for m in ds["modifiers"]] == ["paid_order"]
    assert ds["additivity"] == "additive" and ds["dimensions"] == []
    aov = term("avg_order_value", "客單價", "metric", {"kind": "composite", "formula": "{pay_amount} / {pay_buyers}", "zero_division": "null"})
    assert [r["code"] for r in aov["spec"]["formula_refs"]] == ["pay_amount", "pay_buyers"]
    assert aov["spec"]["additivity"] == "non_additive"

    bad("m1", "metric", {"kind": "atomic", "measure": "order.pay_amt", "base": "pay_amount"}, "原子指標不使用該字段")
    bad("m2", "metric", {"kind": "composite", "formula": "{pay_amount} +"}, "spec.formula", "不完整")
    bad("m3", "metric", {"kind": "composite", "formula": "{order.status} * 2"}, "這裡需要 metric")
    bad("m4", "metric", {"measure": "order.pay_amt"}, "spec.kind: 必填")
    bad("m5", "metric", {"kind": "derived", "base": "pay_amount", "time_period": "pay_amount"}, "spec.time_period")

    # 公式循環：c1 = {c2}，再把 c2 改成 {c1}
    c2 = term("c2", "C2", "metric", {"kind": "composite", "formula": "{pay_amount} * 2"})
    c1 = term("c1", "C1", "metric", {"kind": "composite", "formula": "{c2} + 1"})
    resp = api.writer.patch(f"{V1}/terms/{c2['id']}", json={"spec": {"kind": "composite", "formula": "{c1} - 1"}})
    assert resp.status_code == 422 and "循環" in resp.json()["detail"]
    assert ok(api.reader.get(f"{V1}/terms/{c2['id']}"))["spec"]["formula"] == "{pay_amount} * 2"  # 失敗不落庫
    assert "不能引用自己" in api.writer.patch(
        f"{V1}/terms/{c1['id']}", json={"spec": {"kind": "composite", "formula": "{c1}"}}).json()["detail"]

    # 一致性校驗：不可達維度、派生基礎不是原子、顯式維度越界、不可加聲明
    wide = term("wide", "越界", "metric", {"kind": "atomic", "measure": "order.pay_amt", "aggregation": "avg",
                                           "additivity": "additive", "dimensions": ["shop.region"]})
    issues = _issues(api, wide["id"])
    assert any("spec.dimensions[0]" in i and "不可到達" in i for i in issues), issues
    assert any("spec.additivity" in i for i in issues), issues
    on_composite = term("bad_derived", "錯誤派生", "metric", {"kind": "derived", "base": "avg_order_value",
                                                             "time_period": "last_30_days"})
    assert any("必須是已建模的原子指標" in i for i in _issues(api, on_composite["id"]))
    narrow = term("narrow", "收窄", "metric", {"kind": "derived", "base": "pay_amount", "time_period": "last_30_days",
                                              "dimensions": ["buyer.level", "order.pay_time"]})
    issues = _issues(api, narrow["id"])
    assert len(issues) == 1 and "spec.dimensions[1]" in issues[0], issues
    assert _issues(api, aov["id"]) == []  # 交集 = buyer.level，未顯式列出不檢查
    assert _issues(api, derived["id"]) == []
    sum_on_id = term("sum_id", "錯誤聚合", "metric", {"kind": "atomic", "measure": "order.id", "aggregation": "sum"})
    assert any("sum 只能用於 kind=measure" in i for i in _issues(api, sum_on_id["id"]))

    # 實體：沒有主鍵時報錯；未建模的舊術語不做元模型校驗
    assert any("主鍵" in i for i in _issues(api, shop["id"]))
    assert _issues(api, order["id"]) == []
    legacy = term("legacy_metric", "舊指標", "metric")
    v = ok(api.reader.post(f"{V1}/terms/{legacy['id']}:validate"))
    assert v == {"term_id": legacy["id"], "valid": True, "issues": [], "modeled": False,
                 "warnings": [{"path": "aliases", "message": "公開術語尚未設定別名"}]}
    empty_rule = term("empty_rule", "空規則", "rule")
    assert any("rule 類型的術語必須有結構化定義" in i for i in _issues(api, empty_rule["id"]))

    # ---------- 生命週期：提交強制校驗，審批要求依賴已發布 ----------
    resp = api.writer.post(f"{V1}/terms/{wide['id']}:submit")
    assert resp.status_code == 422 and "元模型校驗未通過" in resp.json()["detail"]
    ok(api.writer.post(f"{V1}/terms/{pay_amount['id']}:submit"))
    resp = api.reviewer.post(f"{V1}/terms/{pay_amount['id']}:approve")
    assert resp.status_code == 409 and "尚未發布" in resp.json()["detail"], resp.text
    _publish(api, order, buyer, pay_amt, status, level)
    approved = ok(api.reviewer.post(f"{V1}/terms/{pay_amount['id']}:approve"))
    assert approved["status"] == "published" and approved["spec"]["kind"] == "atomic"

    # ---------- 類型變更保護、清除與回寫 ----------
    resp = api.writer.patch(f"{V1}/terms/{pay_amt['id']}", json={"term_type": "concept"})
    assert resp.status_code == 409 and "pay_amount" in resp.json()["detail"]
    resp = api.writer.patch(f"{V1}/terms/{pay_time['id']}", json={"term_type": "dimension"})
    promoted = ok(resp)
    if promoted["term_type"] == "attribute":
        promoted = ok(api.reader.get(f"{V1}/terms/{pay_time['id']}/revision"))["preview"]
    assert promoted["term_type"] == "dimension" and promoted["spec"]["kind"] == "time"
    denied = api.writer.patch(f"{V1}/terms/{pay_amt['id']}", json={"term_type": "dimension"})
    assert denied.status_code == 422 and "measure" in denied.json()["detail"]
    cleared = ok(api.writer.patch(f"{V1}/terms/{c1['id']}", json={"spec": None}))
    assert "spec" not in cleared
    full = ok(api.reader.get(f"{V1}/terms/{derived['id']}"))
    again = ok(api.writer.patch(f"{V1}/terms/{derived['id']}", json={"spec": full["spec"]}))
    assert again["spec"] == full["spec"]  # GET 的輸出可以原樣寫回

    # ---------- 語義關係 ----------
    vip = term("vip", "VIP 等級", "dim_value")
    vo = ok(api.writer.post(f"{V1}/terms/{vip['id']}/relations", json={"to": "buyer.level", "rel_type": "value_of"}), 201)
    assert (vo["from"]["id"], vo["to"]["id"], vo["rel_type"], vo["props"]) == (vip["id"], level["id"], "value_of", {})
    assert api.writer.post(f"{V1}/terms/{vip['id']}/relations",
                           json={"to": "buyer.level", "rel_type": "value_of"}).status_code == 409
    assert api.writer.post(f"{V1}/terms/{vip['id']}/relations",
                           json={"to": "pay_amount", "rel_type": "value_of"}).status_code == 422
    assert api.writer.post(f"{V1}/terms/{vip['id']}/relations",
                           json={"to": "vip", "rel_type": "related"}).status_code == 422
    rule_vip = term("vip_rule", "VIP 規則", "rule", {"kind": "filter", "entity": "buyer", "condition": {"term": "vip"}})
    assert rule_vip["spec"]["condition"]["term"]["code"] == "vip"

    profit = term("profit", "利潤", "concept")
    net = term("net_profit", "淨利潤", "concept")
    isa = ok(api.writer.post(f"{V1}/terms/{net['id']}/relations",
                             json={"to": "profit", "rel_type": "is_a", "props": {"note": "細分口徑"}}), 201)
    assert isa["props"] == {"note": "細分口徑"}
    resp = api.writer.post(f"{V1}/terms/{profit['id']}/relations", json={"to": "net_profit", "rel_type": "is_a"})
    assert resp.status_code == 422 and "循環" in resp.json()["detail"]
    assert api.writer.post(f"{V1}/terms/{net['id']}/relations",
                           json={"to": "pay_amount", "rel_type": "is_a"}).status_code == 422
    assert api.writer.post(f"{V1}/terms/{net['id']}/relations",
                           json={"to": "profit", "rel_type": "replaced_by"}).status_code == 422
    rels = ok(api.reader.get(f"{V1}/terms/{profit['id']}/relations"))
    assert [(r["from"]["code"], r["rel_type"]) for r in rels] == [("net_profit", "is_a")]
    assert api.reader.delete(f"{V1}/term-relations/{isa['id']}").status_code == 403
    assert api.writer.delete(f"{V1}/term-relations/{isa['id']}").status_code == 204
    assert api.writer.delete(f"{V1}/term-relations/{isa['id']}").status_code == 404

    # 廢棄並指定替代術語時自動登記 replaced_by，且不能手工刪除
    _publish(api, profit, net)
    ok(api.reviewer.post(f"{V1}/terms/{profit['id']}:deprecate", json={"replaced_by": net["id"]}))
    rels = ok(api.reader.get(f"{V1}/terms/{net['id']}/relations"))
    replaced = next(r for r in rels if r["rel_type"] == "replaced_by")
    assert replaced["from"]["id"] == profit["id"]
    assert api.writer.delete(f"{V1}/term-relations/{replaced['id']}").status_code == 409

    # ---------- 實體模型 ----------
    model = ok(api.reader.get(f"{V1}/entities/{D}:order/model"))
    assert model["entity"]["id"] == order["id"] and model["entity"]["spec"]["keys"][0]["id"] == order_id["id"]
    assert model["attributes"][0]["code"] == "order.id"  # 主鍵在前
    assert {a["code"] for a in model["attributes"]} == {
        "order.id", "order.buyer_id", "order.status", "order.pay_amt", "order.pay_time"}
    assert [r["id"] for r in model["relations"]] == [rel["id"]]
    metrics = {(m["code"], m["kind"]) for m in model["metrics"]}
    assert {("pay_amount", "atomic"), ("pay_buyers", "atomic"), ("pay_amount_30d", "derived")} <= metrics
    assert {r["code"] for r in model["rules"]} == {"paid_order", "odd_rule"}
    assert ok(api.reader.get(f"{V1}/entities/{order['id']}/model"))["entity"]["id"] == order["id"]
    assert api.reader.get(f"{V1}/entities/{pay_amount['id']}/model").status_code == 404

    # 刪除實體關係後，維度不再可達
    assert api.writer.delete(f"{V1}/entity-relations/{rel['id']}").status_code == 204
    ok(api.writer.post(f"{V1}/terms/{order['id']}:submit"))
    ok(api.reviewer.post(f"{V1}/terms/{order['id']}:approve"))
    issues = _issues(api, buyers["id"])
    assert any("buyer.level" in i and "不可到達" in i for i in issues), issues
