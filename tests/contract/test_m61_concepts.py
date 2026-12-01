"""M6.1 從 API 驗證概念、治理資料、凍結摘要與歧義詞典。"""

from conftest import eventually, ok

V = "/api/v1"


def test_concept_release_and_clarification(api, ids):
    """回寫 spec 並重發相同內容，舊快照、即時詞典與歷史詞典必須一致。"""
    dom = ids.code("concept")
    ok(api.admin.post(f"{V}/domains", json={"code": dom, "name": dom}), 201)
    question = "您指的是成交金額還是資金收付？"
    alias = ids.code("flow")
    spec = {"concept_kind": "event", "inclusion": "已支付", "exclusion": "全額退款",
            "positive_examples": ["已付款且簽收"], "negative_examples": ["已取消"],
            "definition_source": "交易規範"}
    body = {"domain": dom, "code": "sale", "name": "成交", "term_type": "concept",
            "spec": spec, "valid_from": "2099-01-01", "steward": "財務", "tags": ["交易"],
            "scope": {"applicable": "已支付"}, "external_iri": "urn:trade:sale",
            "aliases": [{"text": alias, "locale": "zh-TW", "ambiguous": True,
                         "clarification": question}]}
    term = ok(api.writer.post(f"{V}/terms", json=body), 201)
    url = f"{V}/terms/{term['id']}"
    assert term["spec"] == spec
    assert ok(api.writer.patch(url, json={"spec": term["spec"]}))["spec"] == spec
    assert api.writer.patch(url, json={"valid_to": "2020-01-01"}).status_code == 422
    ent = ok(api.writer.post(f"{V}/terms", json={"domain": dom, "code": "order",
             "name": "訂單", "term_type": "entity"}), 201)
    other = ok(api.writer.post(f"{V}/terms", json={"domain": dom, "code": "other",
               "name": "其他概念", "term_type": "concept"}), 201)
    assert api.writer.post(url+"/relations", json={"rel_type": "denotes", "to": other["id"]}).status_code == 422
    assert api.writer.post(f"{V}/terms/{ent['id']}/relations",
                           json={"rel_type": "denotes", "to": term["id"]}).status_code == 422
    ok(api.writer.post(url+"/relations", json={"rel_type": "denotes", "to": ent["id"]}), 201)
    assert api.writer.post(url+"/relations", json={"rel_type": "equivalent_in_scope",
                           "to": other["id"]}).status_code == 422
    ok(api.writer.post(url+"/relations", json={"rel_type": "equivalent_in_scope",
       "to": other["id"], "props": {"scope": dom}}), 201)

    def approve(endpoint):
        """透過送審及審批建立可凍結的版本。"""
        ok(api.writer.post(endpoint+":submit"))
        ok(api.reviewer.post(endpoint+":approve"))

    approve(f"{V}/terms/{ent['id']}")
    approve(url)
    releases = f"{V}/domains/{dom}/releases"
    first = ok(api.reviewer.post(releases, json={"tag": "v1"}), 201)
    ok(api.writer.patch(url, json={"spec": spec, "change_note": "核對現行口徑"}))
    approve(url)
    second = ok(api.reviewer.post(releases, json={"tag": "v2"}), 201)
    versions = ok(api.reader.get(url+"/versions"))
    assert len(versions) == 2 and len(versions[0]["content_hash"]) == 64
    assert versions[0]["content_hash"] == versions[1]["content_hash"]
    assert len(first["content_hash"]) == 64 and first["content_hash"] == second["content_hash"]

    def resolve(release):
        """等待非同步索引後，核對固定發布與即時解析的澄清提示及業務生效日。"""
        payload = {"domain": dom, "phrases": [alias]}
        if release:
            payload["release"] = release
        item = ok(api.reader.post(f"{V}/resolve", json=payload))["results"][0]
        assert item["need_confirm"] and item["clarification"] == question
        assert "2099-01-01" in item["hit"]["term"]["validity"]

    eventually(lambda: resolve(None))
    resolve(first["ref"])
    ok(api.writer.patch(url, json={"steward": "營運", "valid_from": None}))
    assert ok(api.reader.get(url))["steward"] == "財務"
    approve(url)
    assert ok(api.reader.get(url))["valid_from"] is None
    assert ok(api.reader.get(url+"/versions"))[0]["content_hash"] != versions[0]["content_hash"]

    entry = {"code": "sale", "name": "成交", **spec, "aliases": [
        {"text": alias, "locale": "zh-TW", "ambiguous": True, "clarification": "更新後的澄清問題"}]}
    manifest = {"version": 2, "domain": dom, "concepts": [entry]}
    update = ok(api.writer.post(f"{V}/metamodel:import", json=manifest))
    assert update["updated"] == 1
    assert ok(api.reader.get(url+"/aliases"))[0]["clarification"] == question
    assert ok(api.writer.post(f"{V}/metamodel:import", json=manifest))["unchanged"] == 1
    approve(url)
    assert ok(api.reader.get(url+"/aliases"))[0]["clarification"] == "更新後的澄清問題"
    assert ok(api.writer.post(f"{V}/metamodel:import", json=manifest))["unchanged"] == 1
