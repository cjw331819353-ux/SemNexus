"""契約：元模型的版本與發布（M5.2）。

已發布術語的待審修訂、版本快照與差異、依賴追溯、廢棄保護、語義模型發布（凍結、差異、清單、按發布讀取）。
"""

import yaml
from conftest import ok

V1 = "/api/v1"


def test_versions_and_releases(api, ids):
    V, C, E = ids.code("ver"), ids.code("ver_common"), ids.code("ver_empty")
    for code in (V, C, E):
        ok(api.admin.post(f"{V1}/domains", json={"code": code, "name": code}), 201)

    def term(code, name, term_type, spec=None, domain=V):
        body = {"domain": domain, "code": code, "name": name, "term_type": term_type, "definition": f"{name}的定義"}
        if spec is not None:
            body["spec"] = spec
        return ok(api.writer.post(f"{V1}/terms", json=body), 201)

    def publish(*terms):
        for t in terms:
            ok(api.writer.post(f"{V1}/terms/{t['id']}:submit"))
            ok(api.reviewer.post(f"{V1}/terms/{t['id']}:approve"))

    order = term("order", "訂單", "entity", {})
    order_id = term("order.id", "訂單ID", "attribute",
                    {"entity": "order", "kind": "identifier", "data_type": "string", "is_key": True})
    anchor = term("order.time", "下單時間", "attribute", {"entity": "order", "kind": "time", "data_type": "date"})
    ok(api.writer.patch(f"{V1}/terms/{order['id']}", json={"spec": {"temporal_mode":"event", "event_time_attr":"order.time"}}))
    amt = term("order.amt", "訂單金額字段", "attribute", {"entity": "order", "kind": "measure", "data_type": "decimal"})
    amount = term("amount", "金額", "metric", {"kind": "atomic", "measure": "order.amt", "aggregation": "sum"})
    last7 = term("last_7d", "近7天", "time_expr", domain=C)
    amount_7d = term("amount_7d", "近7天金額", "metric",
                     {"kind": "derived", "base": "amount", "time_period": f"{C}:last_7d"})
    publish(order, order_id, anchor, amt, amount, last7, amount_7d)

    # ---------- 版本快照 ----------
    versions = ok(api.reader.get(f"{V1}/terms/{amount['id']}/versions"))
    assert [v["version"] for v in versions] == [1] and versions[0]["approved_by"]
    v1 = ok(api.reader.get(f"{V1}/terms/{amount['id']}/versions/1"))
    snap = v1["snapshot"]
    assert snap["term"]["status"] == "published" and snap["term"]["spec"]["kind"] == "atomic"
    assert set(snap) == {"term", "aliases", "field_bindings", "value_mappings", "relations"}
    assert api.reader.get(f"{V1}/terms/{amount['id']}/versions/9").status_code == 404

    # ---------- 待審修訂：當前發布版繼續對外 ----------
    upd = ok(api.writer.patch(f"{V1}/terms/{amount['id']}", json={"name": "訂單金額", "change_note": "改名"}))
    assert upd["name"] == "金額" and upd["version"] == 1 and upd["status"] == "published"
    assert (upd["revision"]["status"], upd["revision"]["change_note"]) == ("draft", "改名")
    ok(api.writer.patch(f"{V1}/terms/{amount['id']}", json={"definition": "訂單支付金額之和"}))
    bad = api.writer.patch(f"{V1}/terms/{amount['id']}", json={"spec": {"kind": "atomic", "measure": "nope"}})
    assert bad.status_code == 422 and "術語不存在" in bad.json()["detail"]
    rev = ok(api.reader.get(f"{V1}/terms/{amount['id']}/revision"))
    assert [c["path"] for c in rev["changes"]] == ["definition", "name"]  # 失敗的修改不進入修訂
    assert rev["preview"]["name"] == "訂單金額" and rev["change_note"] == "改名" and rev["base_version"] == 1
    assert ok(api.reader.get(f"{V1}/terms/{amount['id']}"))["name"] == "金額"
    assert api.reader.delete(f"{V1}/terms/{amount['id']}/revision").status_code == 403

    ok(api.writer.post(f"{V1}/terms/{amount['id']}:submit"))
    assert api.writer.patch(f"{V1}/terms/{amount['id']}", json={"name": "x"}).status_code == 409
    assert api.writer.post(f"{V1}/terms/{amount['id']}:submit").status_code == 409
    rejected = ok(api.reviewer.post(f"{V1}/terms/{amount['id']}:reject"))
    assert rejected["status"] == "published" and rejected["revision"]["status"] == "draft"
    ok(api.writer.post(f"{V1}/terms/{amount['id']}:submit"))
    approved = ok(api.reviewer.post(f"{V1}/terms/{amount['id']}:approve"))
    assert (approved["name"], approved["version"], approved["status"]) == ("訂單金額", 2, "published")
    assert "revision" not in approved
    assert api.reader.get(f"{V1}/terms/{amount['id']}/revision").status_code == 404

    versions = ok(api.reader.get(f"{V1}/terms/{amount['id']}/versions"))
    assert [(v["version"], v["change_note"]) for v in versions] == [(2, "改名"), (1, None)]
    diff = ok(api.reader.get(f"{V1}/terms/{amount['id']}/versions/1/diff"))
    assert (diff["from"], diff["to"]) == (1, 2)
    assert {c["path"] for c in diff["changes"]} == {"term.name", "term.definition"}

    # 提交時強制完整性校驗；丟棄修訂
    ok(api.writer.patch(f"{V1}/terms/{amount['id']}", json={"spec": {
        "kind": "atomic", "measure": "order.amt", "aggregation": "avg", "additivity": "additive"}}))
    resp = api.writer.post(f"{V1}/terms/{amount['id']}:submit")
    assert resp.status_code == 422 and "元模型校驗未通過" in resp.json()["detail"]
    assert ok(api.reader.get(f"{V1}/terms/{amount['id']}"))["spec"]["aggregation"] == "sum"
    assert api.writer.delete(f"{V1}/terms/{amount['id']}/revision").status_code == 204
    assert api.writer.delete(f"{V1}/terms/{amount['id']}/revision").status_code == 404

    # ---------- 依賴追溯 ----------
    up = ok(api.reader.get(f"{V1}/terms/{amount_7d['id']}/lineage", params={"direction": "up"}))
    assert {n["code"] for n in up["nodes"]} == {"amount", "last_7d", "order.amt", "order"}
    assert {"from": amount["id"], "to": amt["id"], "kind": "measure"} in up["edges"]
    down = ok(api.reader.get(f"{V1}/terms/{order['id']}/lineage", params={"direction": "down"}))
    assert {n["code"] for n in down["nodes"]} == {"order.id", "order.time", "order.amt", "amount", "amount_7d"}
    shallow = ok(api.reader.get(f"{V1}/terms/{order['id']}/lineage", params={"direction": "down", "depth": 1}))
    assert {n["code"] for n in shallow["nodes"]} == {"order.id", "order.time", "order.amt"}
    assert api.reader.get(f"{V1}/terms/{order['id']}/lineage", params={"direction": "left"}).status_code == 422

    # ---------- 語義模型發布 ----------
    assert api.writer.post(f"{V1}/domains/{V}/releases", json={"tag": "2026.12.1"}).status_code == 403
    assert api.reviewer.post(f"{V1}/domains/{V}/releases", json={"tag": "bad tag"}).status_code == 422
    assert api.reviewer.post(f"{V1}/domains/{E}/releases", json={"tag": "r1"}).status_code == 409
    r1 = ok(api.reviewer.post(f"{V1}/domains/{V}/releases", json={"tag": "2026.12.1", "notes": "首發"}), 201)
    assert (r1["ref"], r1["status"], r1["notes"], r1["item_count"]) == (f"{V}@2026.12.1", "active", "首發", 7)
    items = {(i["term"]["domain"], i["term"]["code"]): i["version"] for i in r1["items"]}
    assert items[(C, "last_7d")] == 1 and items[(V, "amount")] == 2  # 跨域依賴按閉包凍結
    assert api.reviewer.post(f"{V1}/domains/{V}/releases", json={"tag": "2026.12.1"}).status_code == 409

    # 發布後繼續修改，再發布一次
    ok(api.writer.patch(f"{V1}/terms/{amount['id']}", json={"name": "成交金額"}))
    publish(amount)
    draft = term("draft_only", "草稿", "concept")
    r2 = ok(api.reviewer.post(f"{V1}/domains/{V}/releases", json={"tag": "2026.12.2"}), 201)
    assert r2["item_count"] == 7

    pinned = ok(api.reader.get(f"{V1}/terms/{amount['id']}", params={"release": f"{V}@2026.12.1"}))
    assert (pinned["name"], pinned["version"], pinned["release"]) == ("訂單金額", 2, f"{V}@2026.12.1")
    assert ok(api.reader.get(f"{V1}/terms/{amount['id']}", params={"release": f"{V}@2026.12.2"}))["name"] == "成交金額"
    assert api.reader.get(f"{V1}/terms/{draft['id']}", params={"release": f"{V}@2026.12.2"}).status_code == 404
    assert api.reader.get(f"{V1}/terms/{amount['id']}", params={"release": "nope"}).status_code == 422
    assert api.reader.get(f"{V1}/terms/{amount['id']}", params={"release": f"{V}@9.9"}).status_code == 404

    d = ok(api.reader.get(f"{V1}/domains/{V}/releases/2026.12.2/diff"))
    assert d["from"] == "2026.12.1" and d["added"] == [] and d["removed"] == []
    assert [(c["term"]["code"], c["from_version"], c["to_version"]) for c in d["changed"]] == [("amount", 2, 3)]
    back = ok(api.reader.get(f"{V1}/domains/{V}/releases/2026.12.1/diff", params={"from": "2026.12.2"}))
    assert [(c["from_version"], c["to_version"]) for c in back["changed"]] == [(3, 2)]
    first = ok(api.reader.get(f"{V1}/domains/{V}/releases/2026.12.1/diff"))
    assert first["from"] is None and len(first["added"]) == 7

    listed = ok(api.reader.get(f"{V1}/domains/{V}/releases"))
    assert [r["tag"] for r in listed] == ["2026.12.2", "2026.12.1"]
    assert ok(api.reader.get(f"{V1}/domains/{V}/releases/2026.12.1"))["item_count"] == 7

    resp = api.reader.get(f"{V1}/domains/{V}/releases/2026.12.1/manifest")
    assert resp.status_code == 200 and resp.headers["content-type"].startswith("application/yaml")
    manifest = yaml.safe_load(resp.text)
    assert (manifest["domain"], manifest["release"], len(manifest["terms"])) == (V, "2026.12.1", 7)
    names = {t["term"]["code"]: (t["term"]["name"], t["version"]) for t in manifest["terms"]}
    assert names["amount"] == ("訂單金額", 2)
    as_json = ok(api.reader.get(f"{V1}/domains/{V}/releases/2026.12.1/manifest", params={"format": "json"}))
    assert as_json["release"] == "2026.12.1" and len(as_json["terms"]) == 7

    assert api.writer.post(f"{V1}/domains/{V}/releases/2026.12.1:retire").status_code == 403
    assert ok(api.reviewer.post(f"{V1}/domains/{V}/releases/2026.12.1:retire"))["status"] == "retired"
    assert api.reviewer.post(f"{V1}/domains/{V}/releases/2026.12.1:retire").status_code == 409
    assert api.reviewer.post(f"{V1}/domains/{V}/releases/2026.12.1:freeze").status_code == 404
    assert api.reader.get(f"{V1}/domains/{V}/releases/nope").status_code == 404

    # ---------- 廢棄保護 ----------
    resp = api.reviewer.post(f"{V1}/terms/{amt['id']}:deprecate")
    assert resp.status_code == 409 and f"{V}:amount" in resp.json()["detail"]
    amt2 = term("order.amt2", "訂單實付金額", "attribute",
                {"entity": "order", "kind": "measure", "data_type": "decimal"})
    publish(amt2)
    ok(api.reviewer.post(f"{V1}/terms/{amt['id']}:deprecate", json={"replaced_by": amt2["id"]}))
    issues = ok(api.reader.post(f"{V1}/terms/{amount['id']}:validate"))["issues"]
    assert any("已廢棄" in i["message"] for i in issues), issues
    # 廢棄時丟棄待審修訂
    ok(api.writer.patch(f"{V1}/terms/{amount_7d['id']}", json={"name": "七日金額"}))
    ok(api.reviewer.post(f"{V1}/terms/{amount_7d['id']}:deprecate", json={"replaced_by": amount["id"]}))
    assert api.reader.get(f"{V1}/terms/{amount_7d['id']}/revision").status_code == 404
