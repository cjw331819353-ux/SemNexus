"""簡化建模的可見性、推導、批次審核、v3 展開與發布級查詢。"""

from conftest import eventually, ok

V = "/api/v1"


def _approve(api, term_id):
    """提交並審批一個術語（草稿或待審修訂皆適用）。"""
    ok(api.writer.post(f"{V}/terms/{term_id}:submit"))
    ok(api.reviewer.post(f"{V}/terms/{term_id}:approve"))


def _search_ids(api, dom, query, **extra):
    """在指定業務域檢索，返回命中的術語 id 列表。"""
    body = {"query": query, "domains": [dom], **extra}
    return [h["term"]["id"] for h in ok(api.reader.post(f"{V}/search", json=body))["hits"]]


def test_visibility_defaults_search_and_release(api, ids):
    """鍵屬性預設 internal：不進檢索與詞典，但仍在實體模型中；改為 public 走修訂並在審批後可檢索。"""
    dom = ids.code("vis")
    ok(api.admin.post(f"{V}/domains", json={"code": dom, "name": dom}), 201)

    def create(code, name, term_type, spec=None, **extra):
        """建立術語並返回回應。"""
        body = {"domain": dom, "code": code, "name": name, "term_type": term_type, **extra}
        if spec:
            body["spec"] = spec
        return ok(api.writer.post(f"{V}/terms", json=body), 201)

    buyer = create("buyer", "ZyloBuyer", "entity")
    assert buyer["visibility"] == "public" and buyer["origin"] == "manual"
    _approve(api, buyer["id"])
    key = create("buyer.id", "ZyloBuyerKey", "attribute",
                 {"entity": "buyer", "kind": "identifier", "data_type": "integer", "is_key": True})
    level = create("buyer.level", "ZyloLevel", "attribute",
                   {"entity": "buyer", "kind": "dimension", "data_type": "string"})
    mobile = create("buyer.mobile", "ZyloMobile", "attribute",
                    {"entity": "buyer", "kind": "descriptive", "data_type": "string"},
                    aliases=[{"text": "ZyloPhone"}])
    hidden = create("buyer.note", "ZyloNote", "attribute",
                    {"entity": "buyer", "kind": "descriptive", "data_type": "string"}, visibility="internal")
    assert [key["visibility"], level["visibility"], mobile["visibility"], hidden["visibility"]] == [
        "internal", "public", "public", "internal"]
    assert api.writer.post(f"{V}/terms", json={"domain": dom, "code": "x", "name": "x", "term_type": "concept",
                           "visibility": "secret"}).status_code == 422
    for t in [key, level, mobile, hidden]:
        _approve(api, t["id"])

    listed = ok(api.reader.get(f"{V}/terms", params={"domain": dom, "visibility": "internal"}))["items"]
    assert {t["code"] for t in listed} == {"buyer.id", "buyer.note"}

    # 公開屬性可檢索；internal 的鍵即使名稱完全相同也不出現。
    eventually(lambda: _assert(level["id"] in _search_ids(api, dom, "ZyloLevel")))
    eventually(lambda: _assert(mobile["id"] in _search_ids(api, dom, "ZyloPhone")))
    assert key["id"] not in _search_ids(api, dom, "ZyloBuyerKey")
    resolved = ok(api.reader.post(f"{V}/resolve", json={"phrases": ["ZyloBuyerKey"], "domain": dom}))["results"][0]
    assert resolved.get("hit") is None or resolved["hit"]["term"]["id"] != key["id"], resolved

    # internal 仍是元模型的一部分：實體模型照常列出主鍵屬性。
    model = ok(api.reader.get(f"{V}/entities/{buyer['id']}/model"))
    attrs = {a["id"]: a["visibility"] for a in model["attributes"]}
    assert attrs[key["id"]] == "internal" and attrs[level["id"]] == "public"

    # 發布凍結可見性；發布內的檢索同樣排除 internal。
    rel = ok(api.reviewer.post(f"{V}/domains/{dom}/releases", json={"tag": "v1"}), 201)["ref"]
    frozen = ok(api.reader.get(f"{V}/terms/{key['id']}", params={"release": rel}))
    assert frozen["visibility"] == "internal"
    assert key["id"] not in _search_ids(api, dom, "ZyloBuyerKey", release=rel)
    assert level["id"] in _search_ids(api, dom, "ZyloLevel", release=rel)

    # 已發布術語改為 public 進入待審修訂，審批後才可檢索。
    patched = ok(api.writer.patch(f"{V}/terms/{key['id']}", json={"visibility": "public"}))
    assert patched["visibility"] == "internal" and patched["revision"]
    _approve(api, key["id"])
    assert ok(api.reader.get(f"{V}/terms/{key['id']}"))["visibility"] == "public"
    eventually(lambda: _assert(key["id"] in _search_ids(api, dom, "ZyloBuyerKey")))
    # 舊發布仍按凍結時的可見性檢索。
    assert key["id"] not in _search_ids(api, dom, "ZyloBuyerKey", release=rel)


def _assert(cond):
    """供 eventually 使用的斷言包裝。"""
    assert cond


def _ddl(warehouse, schema):
    """建立推導用的兩張表：有主鍵約束的 customer、沒有約束的 order_line（含外鍵式欄位與業務時間）。"""
    if warehouse.dialect == "oracle":
        warehouse.execute(
            f"CREATE TABLE {schema}.customer (id NUMBER(19) PRIMARY KEY, grade VARCHAR2(8))",
            f"""CREATE TABLE {schema}.order_line (order_line_id NUMBER(19), customer_id NUMBER(19),
                pay_time TIMESTAMP, created_at TIMESTAMP, amount NUMBER(18,2))""",
        )
    elif warehouse.dialect == "starrocks":
        props = "DISTRIBUTED BY HASH({k}) BUCKETS 1 PROPERTIES ('replication_num' = '1')"
        warehouse.execute(
            f"CREATE TABLE {schema}.customer (id BIGINT NOT NULL, grade VARCHAR(8)) PRIMARY KEY (id) "
            + props.format(k="id"),
            f"""CREATE TABLE {schema}.order_line (order_line_id BIGINT, customer_id BIGINT, pay_time DATETIME,
                created_at DATETIME, amount DECIMAL(18,2)) DUPLICATE KEY (order_line_id) """
            + props.format(k="order_line_id"),
        )
    else:
        warehouse.execute(
            f"CREATE TABLE {schema}.customer (id BIGINT PRIMARY KEY, grade VARCHAR(8))",
            f"""CREATE TABLE {schema}.order_line (order_line_id BIGINT, customer_id BIGINT, pay_time DATETIME,
                created_at DATETIME, amount DECIMAL(18,2))""",
        )
    ts = "TIMESTAMP '2026-01-01 10:00:00'" if warehouse.dialect == "oracle" else "'2026-01-01 10:00:00'"
    for row in ["1,'A'", "2,'B'"]:
        warehouse.execute(f"INSERT INTO {schema}.customer (id,grade) VALUES ({row})")
    for line, cust in [(10, 1), (11, 1), (12, 2)]:
        warehouse.execute(f"INSERT INTO {schema}.order_line (order_line_id,customer_id,pay_time,created_at,amount) "
                          f"VALUES ({line},{cust},{ts},{ts},10)")


def test_dataset_inference_and_relation_suggestions(api, ids, warehouse):
    """從同步的目錄推導主鍵、時間與形態；關係建議經抽樣判定為 many_to_one 且不自動建立。"""
    dom, schema = ids.code("infer"), ids.code("inferwh")
    ok(api.admin.post(f"{V}/domains", json={"code": dom, "name": dom}), 201)
    warehouse.create_orders(schema)
    try:
        _ddl(warehouse, schema)
        _infer(api, dom, schema, warehouse)
    finally:
        warehouse.drop_schema(schema)


def _infer(api, dom, schema, warehouse):
    """同步數據源後依序驗證數據集推導、權限、關係建議與已存在關係的標記。"""
    w = warehouse.ident
    ok(api.admin.post(f"{V}/datasources", json={"code": dom, "name": dom, "kind": "sql",
       "credential_ref": "env:SEMNEXUS_DS_CONTRACT_WH_URL", "config": {"schemas": [schema]}}), 201)
    assert ok(api.admin.post(f"{V}/datasources/{dom}:sync"))["status"] == "success"
    lines = f"{dom}:{w(schema)}.{w('order_line')}"
    customers = f"{dom}:{w(schema)}.{w('customer')}"

    url = f"{V}/modeling/datasets/{lines}/inference"
    assert api.reader.get(url).status_code == 403
    inf = ok(api.writer.get(url))
    types = {c["name"]: c["data_type"] for c in inf["columns"]}
    assert types[w("amount")] == "decimal" and types[w("customer_id")] == "integer"
    assert types[w("pay_time")] == "datetime"
    top = inf["keys"][0]
    assert top["columns"] == [w("order_line_id")] and top["source"] == "profile" and top["confidence"] == "high", inf
    assert not inf["questions"] and inf["profiled"]
    assert [t["columns"][0] for t in inf["time_attrs"]] == [w("pay_time"), w("created_at")]
    assert inf["time_attrs"][0]["confidence"] == "high" and inf["time_attrs"][1]["confidence"] == "low"
    assert inf["shape"]["entity_kind"] == "transaction" and inf["shape"]["temporal_mode"] == "event"
    # 不抽樣時命名候選只有中信心，需要使用者確認主鍵。
    raw = ok(api.writer.get(url, params={"profile": "false"}))
    assert raw["keys"][0]["confidence"] == "medium" and raw["questions"][0]["field"] == "key"
    meta = ok(api.writer.get(f"{V}/modeling/datasets/{customers}/inference"))
    assert meta["keys"][0]["source"] == "metadata" and meta["shape"]["entity_kind"] == "master"

    model = {"domain": dom, "entities": [
        {"code": "customer", "name": "顧客", "primary_dataset": customers, "attributes": [
            {"code": "customer.id", "name": "顧客編號", "kind": "identifier", "data_type": "integer", "is_key": True}]},
        {"code": "line", "name": "訂單行", "primary_dataset": lines, "attributes": [
            {"code": "line.id", "name": "訂單行編號", "kind": "identifier", "data_type": "integer", "is_key": True}]}]}
    terms = {x["code"]: x["id"] for x in ok(api.writer.post(f"{V}/metamodel:import", json=model))["items"]}
    for attr, ds, col in [("customer.id", customers, "id"), ("line.id", lines, "order_line_id")]:
        ok(api.writer.post(f"{V}/terms/{terms[attr]}/field-bindings",
                           json={"dataset": ds, "field": w(col), "role": "key"}), 201)

    sugg_url = f"{V}/modeling/entities/{terms['line']}/relation-suggestions"
    assert api.reader.get(sugg_url).status_code == 403
    out = ok(api.writer.get(sugg_url))
    assert out["entity"]["code"] == "line"
    hit = [s for s in out["suggestions"] if s["to"]["code"] == "customer"]
    assert len(hit) == 1, out
    s = hit[0]
    assert s["from"]["code"] == "line" and s["from_column"] == w("customer_id") and s["to_column"] == w("id")
    assert s["name"] == "customer" and s["status"] == "recommended" and s["cardinality"] == "many_to_one", s
    assert s["profile"]["from"]["max_matches"] == 1 and "existing_relation" not in s
    # 反向查詢：從顧客出發也能看到同一條建議。
    back = ok(api.writer.get(f"{V}/modeling/entities/{terms['customer']}/relation-suggestions",
                             params={"profile": "false"}))
    assert [(x["from"]["code"], x["status"]) for x in back["suggestions"]] == [("line", "unverified")]
    assert "profile" not in back["suggestions"][0]
    # 建議不會自動建立關係。
    assert ok(api.reader.get(f"{V}/entity-relations", params={"entity": terms["line"]})) == []

    # 已手動建立同欄位的關係時，建議標出既有關係且不再抽樣。
    attr = ok(api.writer.post(f"{V}/terms", json={"domain": dom, "code": "line.customer", "name": "顧客鍵",
              "term_type": "attribute", "spec": {"entity": "line", "kind": "identifier", "data_type": "integer"}}), 201)
    ok(api.writer.post(f"{V}/terms/{attr['id']}/field-bindings",
                       json={"dataset": lines, "field": w("customer_id"), "role": "key"}), 201)
    rel = ok(api.writer.post(f"{V}/entity-relations", json={"from": "line", "to": "customer", "domain": dom,
             "name": "customer", "cardinality": "many_to_one",
             "join_keys": [{"from": f"{dom}:line.customer", "to": f"{dom}:customer.id"}]}), 201)
    again = ok(api.writer.get(sugg_url))
    s = next(x for x in again["suggestions"] if x["to"]["code"] == "customer")
    assert s["existing_relation"] == rel["id"] and s["status"] == "unverified" and "profile" not in s


def test_short_forms_query_and_manifest(api, ids, warehouse):
    """在同步好的空業務域驗證預演、四次建模、值抽樣、參數限定條件、一次審核與發布查詢。"""
    dom, schema = ids.code("forms"), ids.code("formswh")
    ok(api.admin.post(f"{V}/domains", json={"code": dom, "name": dom}), 201)
    warehouse.create_orders(schema)
    try:
        _ddl(warehouse, schema)
        _check_short_forms(api, dom, schema, warehouse.ident)
    finally:
        warehouse.drop_schema(schema)


def _check_short_forms(api, dom, schema, ident):
    """每個寫入入口均走公開的 HTTP API，讀回實際 SQL 聚合結果及由服務端生成的關係證據。"""
    ok(api.admin.post(f"{V}/datasources", json={"code": dom, "name": dom, "kind": "sql",
       "credential_ref": "env:SEMNEXUS_DS_CONTRACT_WH_URL", "config": {"schemas": [schema]}}), 201)
    ok(api.admin.post(f"{V}/datasources/{dom}:sync"))
    line = f"{dom}:{ident(schema)}.{ident('order_line')}"
    customer = f"{dom}:{ident(schema)}.{ident('customer')}"

    def post(group, data, dry=False):
        """預演與正式建立共用同一請求體，檢查 HTTP 成功且未回報校驗失敗。"""
        return ok(api.writer.post(f"{V}/modeling/{group}", json={"domain": dom, **data}, params={"dry_run": dry}))

    metric = {"name": "支付金額", "code": "amount", "sum": line + "." + ident("amount")}
    first = {"name": "訂單", "code": "line", "table": line}
    assert api.reader.post(f"{V}/modeling/entities", json={"domain": dom, **first}).status_code == 403
    preview = post("entities", first, True)
    assert not preview["applied"] and any(o["visibility"] == "internal" for o in preview["objects"])
    assert not ok(api.reader.get(f"{V}/terms", params={"domain": dom}))["total"]
    batch = post("entities", first)["change_set"]
    second = post("entities", {"name": "會員", "code": "customer", "table": customer})
    suggestion = next(s for s in second["suggestions"] if s["from"]["code"] == "line")
    assert suggestion["status"] == "recommended"
    question = post("metrics", metric)
    assert not question["applied"] and question["questions"][0]["field"] == "time_attr"
    metric["time_attr"] = ident("pay_time")
    assert post("metrics", metric)["change_set"] == batch
    dim = {"name": "等級", "code": "grade", "column": customer + "." + ident("grade"),
           "suggestions": [{"from": "line", "to": "customer", "from_column": ident("customer_id")}]}
    assert post("dimensions", dim)["change_set"] == batch
    edges = ok(api.reader.get(f"{V}/entity-relations", params={"entity": f"{dom}:line"}))
    assert len(edges) == 1 and edges[0]["verification_state"] == "data_verified" and edges[0]["evidence_id"]
    sampled = post("dimension-values", {"dimension": "grade", "from_column": True}, True)
    assert sampled["samples"] == [{"value": "A", "count": 1}, {"value": "B", "count": 1}]
    assert post("dimension-values", {"dimension": "grade", "values": [{"code": "tier_a", "name": "金卡", "values": ["A"]}]})["applied"]
    qualifier = {"name": "有效訂單", "code": "valid_order", "conditions": [
        {"column": line + "." + ident("order_line_id"), "op": "ge", "value": {"param": "min_order"}},
        {"dimension": "grade", "values": ["金卡"]}], "parameters": [{"code": "min_order", "default": 10}]}
    rule = post("qualifiers", qualifier)
    spec = next(o["spec"] for o in rule["objects"] if o["code"] == "valid_order")
    assert spec["entity"] == "line" and spec["execution_mode"] == "compile_to_filter"
    group = ok(api.writer.post(f"{V}/change-sets/{batch}:submit"))
    assert any(i.get("parent_term_id") for i in group["items"])
    ok(api.reviewer.post(f"{V}/change-sets/{batch}:approve"))
    release = ok(api.reviewer.post(f"{V}/domains/{dom}/releases", json={"tag": "forms"}), 201)["ref"]
    query = {"metric": f"{dom}:amount", "release": release, "dimensions": [{"attr": "grade"}]}

    def totals(**extra):
        """按業務分組讀取 SQL 結果，免受各方言預設排序差異影響。"""
        return {r["dimensions"][0]: r["value"] for r in ok(api.reader.post(f"{V}/metrics:query", json={**query, **extra}))["rows"]}

    assert totals(dimension_values=["tier_a"]) == {"A": 20}
    assert totals() == {"A": 20, "B": 10}
    assert totals(qualifiers=["valid_order"], parameters={"valid_order": {"min_order": 11}}) == {"A": 10}
    assert post("metrics", metric)["applied"]
    manifest = {"version": 3, "domain": dom, "metrics": [
        {"name": "雙倍金額", "code": "twice", "formula": "{支付金額} + {amount}"}]}
    dry = ok(api.writer.post(f"{V}/metamodel:import", json=manifest, params={"dry_run": True}))
    assert not dry["errors"] and dry["expanded"]["version"] == 2
    assert dry["expanded"]["metrics"][0]["formula"] == "{amount} + {amount}"

    # 展開稿自己也是可匯入的 v2。整份 v3 在另一個空域完成推導、採證、核准與執行。
    target = dom + "_v3"
    ok(api.admin.post(f"{V}/domains", json={"code": target, "name": target}), 201)
    document = {"version": 3, "domain": target, "objects": [
        {"name": "訂單", "code": "line", "table": line},
        {"name": "會員", "code": "customer", "table": customer}], "relations": "auto",
        "dimensions": [{"name": "等級", "code": "grade", "column": customer + "." + ident("grade"), "values": "auto"}],
        "qualifiers": [{"name": "有效訂單", "code": "valid", "conditions": [
            {"column": line + "." + ident("order_line_id"), "op": "ge", "value": {"param": "min_order"}}],
            "parameters": [{"code": "min_order", "default": 11}]}],
        "metrics": [{"name": "總和", "code": "gross", "formula": "{付款} + {付款}"},
                    {**metric, "name": "付款", "code": "paid"}]}
    incomplete = {**document, "metrics": [{k: v for k, v in document["metrics"][1].items() if k != "time_attr"}]}
    blocked = api.writer.post(f"{V}/metamodel:import", json=incomplete)
    assert blocked.status_code == 422 and blocked.json()["questions"][0]["field"] == "time_attr"
    assert ok(api.reader.get(f"{V}/terms", params={"domain": target}))["total"] == 0
    plan = ok(api.writer.post(f"{V}/metamodel:import", json=document, params={"dry_run": True}))
    assert plan["errors"] == 0 and plan["expanded"]["bindings"]
    replay = ok(api.writer.post(f"{V}/metamodel:import", json=plan["expanded"], params={"dry_run": True}))
    assert replay["errors"] == 0, replay
    applied = ok(api.writer.post(f"{V}/metamodel:import", json=document))
    code = applied["change_set"]["code"]
    assert applied["created"] and not applied["errors"]
    ok(api.writer.post(f"{V}/change-sets/{code}:submit"))
    ok(api.reviewer.post(f"{V}/change-sets/{code}:approve"))
    frozen = ok(api.reviewer.post(f"{V}/domains/{target}/releases", json={"tag": "published"}), 201)["ref"]
    assert ok(api.reader.post(f"{V}/metrics:query", json={"metric": f"{target}:gross", "release": frozen,
              "dimension_values": ["grade.a"], "qualifiers": ["valid"], "time_range": {
                  "start": "2025-12-03", "end": "2026-01-01"}}))["rows"][0]["value"] == 20
    again = ok(api.writer.post(f"{V}/metamodel:import", json=document))
    assert again["created"] == again["updated"] == again["errors"] == 0, again
    repeated_plan = ok(api.writer.post(f"{V}/metamodel:import", json=again["expanded"], params={"dry_run": True}))
    assert repeated_plan["errors"] == repeated_plan["created"] == repeated_plan["updated"] == 0, repeated_plan
    _check_reviewed_edits(api, dom, customer, ident, post)
    _check_route_choices(api, dom, line, customer, ident)


def _check_reviewed_edits(api, dom, customer, ident, post):
    """已發布的關係與內部欄位都必須走修訂，驗證舊發布、證據與主項的重新送審。"""
    # 同一物理會員表可有具名角色。新邊在來源對象的修訂核准後才出現在實體模型中。
    group = post("entities", {"name": "會員角色", "code": "member_role", "table": customer})["change_set"]
    accept = {"suggestions": [{"from": "line", "to": "member_role", "from_column": ident("customer_id")}]}
    assert post("relation-suggestions:accept", accept)["applied"]
    url = f"{V}/entity-relations"
    old = ok(api.reader.get(url, params={"entity": f"{dom}:line"}))
    assert all(edge["to"]["code"] != "member_role" for edge in old)
    ok(api.writer.post(f"{V}/change-sets/{group}:submit"))
    ok(api.reviewer.post(f"{V}/change-sets/{group}:approve"))
    edge = next(e for e in ok(api.reader.get(url, params={"entity": f"{dom}:line"}))
                if e["to"]["code"] == "member_role")
    assert edge["verification_state"] == "data_verified" and edge["evidence_id"]
    frozen = ok(api.reader.get(f"{V}/entities/{dom}:line/model", params={"release": f"{dom}@forms"}))
    assert all(e["to"]["code"] != "member_role" for e in frozen["relations"])

    child = ok(api.reader.get(f"{V}/terms", params={"domain": dom, "code": "line.amount"}))["items"][0]
    child_url = f"{V}/terms/{child['id']}"
    edited = ok(api.writer.patch(child_url, json={"name": "經核對的金額欄位"}))
    assert api.writer.post(child_url + ":submit").status_code == 409
    assert ok(api.reader.get(child_url))["review_batch"] == edited["review_batch"]
    change = f"{V}/change-sets/{edited['review_batch']}"
    batch = ok(api.reader.get(change))
    assert {i["term_id"] for i in batch["items"]} == {child["id"], child["generated_by"]}
    ok(api.writer.post(change + ":submit"))
    ok(api.writer.patch(child_url, json={"definition": "覆核後修正的定義"}))
    assert ok(api.reader.get(change))["state"] == "open"
    ok(api.writer.post(change + ":submit"))
    ok(api.reviewer.post(change + ":approve"))
    published = ok(api.reader.get(child_url))
    assert published["name"] == "經核對的金額欄位" and "review_batch" not in published

    # 主項先送審後才修改生成欄位，也要撤銷舊摘要並將子項加入同一批次。
    parent_url = f"{V}/terms/{child['generated_by']}"
    ok(api.writer.patch(parent_url, json={"definition": "主項先送審"}))
    batch = ok(api.writer.post(f"{V}/change-sets", json={"code": dom + "_owner", "summary": "主項覆核",
               "items": [{"term_id": child["generated_by"]}]}), 201)
    change = f"{V}/change-sets/{batch['code']}"
    ok(api.writer.post(change + ":submit"))
    assert ok(api.writer.patch(child_url, json={"definition": "主項送審後修正"}))["review_batch"] == batch["code"]
    reopened = ok(api.reader.get(change))
    assert reopened["state"] == "open" and {i["term_id"] for i in reopened["items"]} == {child["id"], child["generated_by"]}
    ok(api.writer.post(change + ":submit"))
    ok(api.reviewer.post(change + ":approve"))


def _check_route_choices(api, dom, line, customer, ident):
    """同一目的表的兩個角色先提出具體問題，具名路徑可在同一次維度請求中展開成兩個業務維度。"""
    target = dom + "_roles"
    ok(api.admin.post(f"{V}/domains", json={"code": target, "name": target}), 201)
    manifest = {"version": 3, "domain": target, "objects": [
        {"name": "訂單", "code": "line", "table": line, "fields": [
            {"column": ident("customer_id"), "code": "cid", "kind": "identifier", "name": "會員鍵"}]},
        {"name": "會員", "code": "customer", "table": customer}],
        "metrics": [{"name": "金額", "code": "amount", "sum": line + "." + ident("amount"), "time_attr": ident("pay_time")}],
        "entity_relations": [{"from": "line", "to": "customer", "name": role, "cardinality": "many_to_one",
                              "join_keys": [{"from": "line.cid", "to": "customer.id"}]} for role in ("ship", "bill")]}
    batch = ok(api.writer.post(f"{V}/metamodel:import", json=manifest))["change_set"]["code"]
    dim = {"domain": target, "name": "等級", "column": customer + "." + ident("grade")}
    url = f"{V}/modeling/dimensions"
    question = ok(api.writer.post(url, json=dim))["questions"][0]
    assert question["field"] == "via" and {v["value"] for v in question["options"]} == {"ship", "bill"}
    invalid = api.writer.post(url, json={**dim, "via": ["missing"]})
    assert invalid.status_code == 422
    dim["routes"] = [{"code": role + "_grade", "name": name, "via": [role]}
                     for role, name in [("ship", "收貨人等級"), ("bill", "付款人等級")]]
    output = ok(api.writer.post(url, json=dim))
    assert output["applied"] and output["change_set"] == batch, output
    assert {o["code"] for o in output["objects"] if o["term_type"] == "dimension"} == {"ship_grade", "bill_grade"}
    ok(api.writer.post(f"{V}/change-sets/{batch}:submit"))
    ok(api.reviewer.post(f"{V}/change-sets/{batch}:approve"))
    release = ok(api.reviewer.post(f"{V}/domains/{target}/releases", json={"tag": "roles"}), 201)["ref"]
    result = ok(api.reader.post(f"{V}/metrics:query", json={"metric": target + ":amount", "release": release,
                "dimensions": [{"attr": "ship_grade"}, {"attr": "bill_grade"}]}))
    assert {tuple(r["dimensions"]): r["value"] for r in result["rows"]} == {("A", "A"): 20, ("B", "B"): 10}
