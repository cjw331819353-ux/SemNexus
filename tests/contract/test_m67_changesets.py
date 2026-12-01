"""M6.7 變更集凍結、原子審批、發布預覽與回復。"""

from conftest import ok

V = "/api/v1"


def test_release_workflow(api, ids):
    """從互相依賴的草稿到切換發布，核對讀寫邊界。"""
    d, code = ids.code("govern"), ids.code("batch")
    ok(api.admin.post(f"{V}/domains", json={"code": d, "name": d}), 201)
    model = {"domain": d, "entities": [{"code": "orders", "name": "訂單", "attributes": [
        {"code": "key", "name": "訂單編號", "kind": "identifier", "is_key": True, "data_type": "integer"}]}],
        "rules": [{"code": "valid", "name": "有效", "kind": "filter", "entity": "orders",
                   "condition": {"attr": "key", "op": "not_null"}}],
        "metrics": [{"code": "orders_count", "name": "訂單數", "kind": "atomic", "aggregation": "count", "measure": "key"},
                    {"code": "valid_count", "name": "有效訂單", "kind": "derived", "base": "orders_count", "modifiers": ["valid"]}]}
    r = ok(api.writer.post(f"{V}/metamodel:import", json=model, params={"change_set": code}))
    assert len(r["change_set"]["items"]) == 5
    count = next(row["id"] for row in r["items"] if row["code"] == "orders_count")
    t, group = f"{V}/terms/{count}", f"{V}/change-sets/{code}"
    assert ok(api.writer.post(group+":submit"))["state"] == "in_review"
    assert api.reviewer.post(t+":approve").status_code == 409
    ok(api.writer.patch(t, json={"name": "訂單筆數"}))
    assert ok(api.reader.get(group))["state"] == "open"
    assert api.reviewer.post(group+":approve").status_code == 409
    assert len(ok(api.writer.post(group+":submit"))["manifest_hash"]) == 64
    assert ok(api.reviewer.post(group+":approve", json={"comment": "批次核對"}))["state"] == "approved"
    for row in r["items"]:
        assert ok(api.reader.get(f"{V}/terms/{row['id']}"))["status"] == "published"
    assert ok(api.reader.get(t+"/reviews"))[0]["comment"] == "批次核對"
    rel = f"{V}/domains/{d}/releases"
    ok(api.reviewer.post(rel, json={"tag": "v1"}), 201)
    ok(api.reviewer.post(rel+"/v1:activate"))
    ok(api.writer.patch(t, json={"name": "新筆數"}))
    ok(api.writer.post(t+":submit"))
    ok(api.reviewer.post(t+":approve", json={"comment": "獨立校對"}))
    diff = ok(api.reviewer.post(rel, params={"dry_run": True}, json={"tag": "v2"}))
    assert diff["diff"]["from"] == "v1" and {i["code"] for i in diff["affected_terms"]} >= {"orders_count", "valid_count"}
    assert api.reader.get(rel+"/v2").status_code == 404
    ok(api.reviewer.post(rel, json={"tag": "v2"}), 201)
    other = ids.code("second")
    ok(api.admin.post(f"{V}/domains", json={"code": other, "name": other}), 201)
    term = ok(api.writer.post(f"{V}/terms", json={
        "domain": other, "code": "other", "name": "另一業務域", "term_type": "concept"}), 201)
    ok(api.writer.post(f"{V}/terms/{term['id']}:submit"))
    ok(api.reviewer.post(f"{V}/terms/{term['id']}:approve"))
    other_releases = f"{V}/domains/{other}/releases"
    ok(api.reviewer.post(other_releases, json={"tag": "v1"}), 201)
    ok(api.reviewer.post(other_releases+"/v1:activate"))
    for tag, name in [("v1", "訂單筆數"), ("v2", "新筆數"), ("v1", "訂單筆數")]:
        ok(api.reviewer.post(rel+f"/{tag}:activate"))
        actual = ok(api.reader.get(f"{V}/metrics/{count}/explain", params={"release": f"{d}@current"}))
        assert actual["metric"]["name"] == name
        assert ok(api.reader.get(t, params={"release": "current"}))["name"] == name
        assert ok(api.reader.get(t+"/context", params={"release": "current"}))["term"]["name"] == name
        assert ok(api.reader.get(f"{V}/metrics/{d}:orders_count/explain", params={
            "release": "current"}))["metric"]["name"] == name
        assert ok(api.reader.post(f"{V}/resolve", json={"release": "current", "domain": d,
            "phrases": [name]}))["results"][0]["hit"]["term"]["id"] == count
    ok(api.reviewer.post(rel+"/v2:retire"))
    assert api.reviewer.post(rel+"/v2:activate").status_code == 409
