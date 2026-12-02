"""M5.3 使用同一份發布驗證匯入、詞典、索引、物理綁定、指標口徑與實體模型。"""

from copy import deepcopy

import yaml
from conftest import eventually, ok

V1 = "/api/v1"


def test_import_and_release_consumers(api, ids):
    """修改名稱、別名與依賴後，首度查詢舊發布仍要使用其凍結內容。"""
    dom, ds = ids.code("model"), ids.code("orders")
    ok(api.admin.post(f"{V1}/domains", json={"code": dom, "name": dom}), 201)
    ok(
        api.admin.post(
            f"{V1}/datasets",
            json={
                "table_name": ds,
                "fields": [{"name": "amount"}, {"name": "amount_new"}],
            },
        ),
        201,
    )
    model = {
        "domain": dom,
        "entities": [
            {
                "code": "order",
                "name": "訂單",
                "grain": "一筆訂單",
                "primary_dataset": ds,
                "attributes": [
                    {
                        "code": "key",
                        "name": "鍵",
                        "kind": "identifier",
                        "data_type": "integer",
                        "is_key": True,
                    },
                    {"code": "amt", "name": "金額欄", "kind": "measure", "data_type": "decimal",
                     # 度量屬性預設 internal（docs/14），明確公開以驗證發布內按數據集檢索。
                     "visibility": "public"},
                    {"code": "state", "name": "狀態", "kind": "dimension", "data_type": "string"},
                ],
            }
        ],
        "rules": [
            {
                "code": "paid",
                "name": "已付",
                "kind": "filter",
                "entity": "order",
                "condition": {"attr": "state", "op": "eq", "values": ["PAID"]},
            }
        ],
        "metrics": [
            {
                "code": "filtered",
                "name": "已付總額",
                "kind": "derived",
                "base": "total",
                "modifiers": ["paid"],
            },
            {
                "code": "total",
                "name": "原始總額",
                "kind": "atomic",
                "aggregation": "sum",
                "measure": "amt",
                "dimensions": ["state"],
            },
        ],
    }

    def ingest(data, dry=False):
        """以 YAML 走公開匯入端點，同時覆蓋前向引用與試跑參數。"""
        return api.writer.post(
            f"{V1}/metamodel:import",
            params={"dry_run": dry},
            content=yaml.safe_dump(data, allow_unicode=True).encode(),
            headers={"content-type": "application/yaml"},
        )

    def approve(term):
        """走正常的送審和核准流程，留下可供發布凍結的版本。"""
        ok(api.writer.post(f"{V1}/terms/{term}:submit"))
        ok(api.reviewer.post(f"{V1}/terms/{term}:approve"))

    assert api.reader.post(f"{V1}/metamodel:import", json=model).status_code == 403
    preview = ok(ingest(model, True))
    assert not preview["applied"] and preview["created"] == 7
    assert all("id" not in row for row in preview["items"])
    broken = deepcopy(model)
    broken["metrics"][-1]["measure"] = "missing"
    result = ok(ingest(broken), 422)
    assert not result["applied"] and result["errors"] and "missing" in result["detail"]
    assert not ok(api.reader.get(f"{V1}/terms", params={"domain": dom}))["items"]
    created = ok(ingest(model))
    terms = {row["code"]: row["id"] for row in created["items"]}
    assert ok(ingest(model))["unchanged"] == 7
    total_spec = ok(api.reader.get(f"{V1}/terms/{terms['total']}"))["spec"]
    assert total_spec["additivity"] == "additive" and total_spec["additivity_inferred"]
    # 管理端或一般客戶端重用讀取的完整 spec、更換聚合時仍應重新推導可加性。
    updated = ok(
        api.writer.patch(
            f"{V1}/terms/{terms['total']}", json={"spec": {**total_spec, "aggregation": "avg"}}
        )
    )
    assert (
        updated["spec"]["additivity"] == "non_additive" and updated["spec"]["additivity_inferred"]
    )
    assert ok(ingest(model))["updated"] == 1
    assert api.reader.get(f"{V1}/entities/{dom}:order/model?published_only=true").status_code == 404
    alias = ok(
        api.writer.post(f"{V1}/terms/{terms['filtered']}/aliases", json={"text": "OldBasket"}), 201
    )
    field = ok(
        api.writer.post(
            f"{V1}/terms/{terms['amt']}/field-bindings",
            json={
                "dataset": ds,
                "field": "amount",
                "role": "metric",
            },
        ),
        201,
    )
    for key in ["order", "key", "amt", "state", "paid", "total", "filtered"]:
        approve(terms[key])
    r1 = ok(api.reviewer.post(f"{V1}/domains/{dom}/releases", json={"tag": "r1"}), 201)["ref"]

    # 一次匯入修改兩個已發布對象，重跑不新建修訂，正常審批後才改變即時口徑。
    newer = deepcopy(model)
    newer["metrics"][0]["name"] = "新版總額"
    newer["rules"][0]["condition"]["values"] = ["SETTLED"]
    assert ok(ingest(newer))["updated"] == 2
    assert ok(ingest(newer))["unchanged"] == 7
    assert ok(api.reader.get(f"{V1}/terms/{terms['filtered']}"))["name"] == "已付總額"
    approve(terms["paid"])
    assert api.writer.delete(f"{V1}/alias-bindings/{alias['id']}").status_code == 204
    assert api.writer.delete(f"{V1}/field-bindings/{field['id']}").status_code == 204
    ok(
        api.writer.post(
            f"{V1}/terms/{terms['amt']}/field-bindings",
            json={
                "dataset": ds,
                "field": "amount_new",
                "role": "metric",
            },
        ),
        201,
    )
    approve(terms["filtered"])
    ok(api.writer.patch(f"{V1}/terms/{terms['amt']}", json={"definition": "新版金額欄"}))
    approve(terms["amt"])
    later = ok(
        api.writer.post(
            f"{V1}/terms",
            json={"domain": dom, "code": "later", "name": "OldBasket", "term_type": "concept"},
        ),
        201,
    )
    approve(later["id"])
    r2 = ok(api.reviewer.post(f"{V1}/domains/{dom}/releases", json={"tag": "r2"}), 201)["ref"]

    def query(path, **body):
        """檢索、解析與歸一化都從同一個網關讀取。"""
        return ok(api.reader.post(f"{V1}/{path}", json=body))

    for rel in [r1, r2, r1]:
        # 即使同一名稱在新發布綁到另一對象，詞典及熱快取也必須隔離。
        hit = query("search", query="OldBasket", release=rel, include=["aliases", "explain"])[
            "hits"
        ][0]
        assert hit["term"]["id"] == (terms["filtered"] if rel == r1 else later["id"])
        assert {m["channel"] for m in hit["matched"]} >= {"dict", "bm25", "vector"}
        if rel == r1:
            assert hit["aliases"] == ["OldBasket"] and hit["term"]["name"] == "已付總額"
            assert [d["code"] for d in hit["term"]["spec"]["dimensions"]] == ["state"]
    found = query("resolve", phrases=["OldBasket"], release=r1)["results"][0]["hit"]
    assert found["term"]["spec"]["kind"] == "derived"
    normalized = query("normalize", text="上個月 OldBasket", today="2026-12-01", release=r1)
    assert normalized["entities"][0]["resolved"]["start"] == "2026-11-01"
    assert normalized["entities"][1]["term"]["id"] == terms["filtered"]
    assert normalized["entities"][1]["term"]["spec"] == found["term"]["spec"]
    lookup = query(
        "bindings/lookup",
        term_ids=[terms["amt"], terms["filtered"], terms["amt"]],
        dataset=ds,
        release=r1,
    )
    assert [r["term_id"] for r in lookup] == [terms["amt"], terms["filtered"]]
    assert (
        lookup[0]["field_bindings"][0]["field"] == "amount"
        and lookup[1]["spec"]["kind"] == "derived"
    )
    assert (
        query("bindings/lookup", term_ids=[terms["amt"]])[0]["field_bindings"][0]["field"]
        == "amount_new"
    )
    assert (
        query("search", query="金額欄", dataset=ds, release=r1)["hits"][0]["term"]["id"]
        == terms["amt"]
    )
    assert (
        query("search", query="原始總額", term_types=["rule"], release=r1)["hits"][0]["term"][
            "type"
        ]
        == "rule"
    )

    for rel, expected in [(r1, "PAID"), (r2, "SETTLED"), (None, "SETTLED")]:
        params = {"release": rel} if rel else {}
        explained = ok(api.reader.get(f"{V1}/metrics/{dom}:filtered/explain", params=params))
        nodes = {n["term"]["code"]: n for n in explained["nodes"]}
        assert set(nodes) == {"filtered", "total", "amt", "paid", "state"}
        assert nodes["paid"]["term"]["spec"]["condition"]["values"] == [expected]
        assert nodes["filtered"]["effective_dimensions"][0]["code"] == "state"
        entity = ok(api.reader.get(f"{V1}/entities/{dom}:order/model", params=params))
        assert {a["code"] for a in entity["attributes"]} == {"key", "state", "amt"}
        assert {m["code"] for m in entity["metrics"]} == {"total", "filtered"}
    pinned = ok(api.reader.get(f"{V1}/terms/{terms['filtered']}/context", params={"release": r1}))
    assert (
        pinned["aliases"][0]["text"] == "OldBasket" and pinned["term"]["spec"]["kind"] == "derived"
    )
    assert (
        api.reader.post(
            f"{V1}/bindings/lookup", json={"term_ids": [later["id"]], "release": r1}
        ).status_code
        == 404
    )
    assert (
        api.reader.post(f"{V1}/search", json={"query": "x", "release": "nope"}).status_code == 422
    )
    assert (
        api.reader.post(f"{V1}/normalize", json={"text": "x", "release": f"{dom}@nope"}).status_code
        == 404
    )

    def live_queries():
        """等待即時索引提交後驗證三個入口均帶回最新摘要。"""
        assert (
            query("search", query="新版總額", domains=[dom])["hits"][0]["term"]["spec"]["kind"]
            == "derived"
        )
        assert (
            query("normalize", text="新版總額", domain=dom)["entities"][0]["term"]["spec"]["kind"]
            == "derived"
        )
        assert (
            query("resolve", phrases=["新版總額"], domain=dom)["results"][0]["hit"]["term"]["spec"][
                "kind"
            ]
            == "derived"
        )

    eventually(live_queries)


def test_release_preserves_entity_joins(api, ids):
    """關係只有在兩端與鍵都發布後才進入快照，後續刪除仍可讀出當時的關聯鍵。"""
    dom = ids.code("join")
    ok(api.admin.post(f"{V1}/domains", json={"code": dom, "name": dom}), 201)
    model = {
        "domain": dom,
        "entities": [
            {
                "code": code,
                "name": name,
                "grain": name,
                "attributes": [
                    {
                        "code": f"{code}.id",
                        "name": name + "編號",
                        "kind": "identifier",
                        "data_type": "integer",
                        "is_key": True,
                    }
                ],
            }
            for code, name in [("invoice", "發票"), ("receipt", "收據")]
        ],
        "entity_relations": [
            {
                "from": "receipt",
                "to": "invoice",
                "name": "invoice_for",
                "cardinality": "one_to_one",
                "join_keys": [{"from": "receipt.id", "to": "invoice.id"}],
            }
        ],
    }
    result = ok(api.writer.post(f"{V1}/metamodel:import", json=model))
    items = {r["code"]: r["id"] for r in result["items"]}

    def approve(code):
        """以正常審批建立指定對象的第一版。"""
        ok(api.writer.post(f"{V1}/terms/{items[code]}:submit"))
        ok(api.reviewer.post(f"{V1}/terms/{items[code]}:approve"))

    def freeze(tag):
        """建立獨立發布以比較同一實體的不同時間點。"""
        return ok(api.reviewer.post(f"{V1}/domains/{dom}/releases", json={"tag": tag}), 201)["ref"]

    for code in ["invoice", "receipt", "invoice.id"]:
        approve(code)
    partial = freeze("partial")
    approve("receipt.id")
    joined = freeze("joined")
    assert api.writer.delete(f"{V1}/entity-relations/{items['invoice_for']}").status_code == 204
    pending = freeze("pending")
    assert len(ok(api.reader.get(f"{V1}/entities/{dom}:receipt/model", params={"release": pending}))["relations"]) == 1
    approve("receipt")
    removed = freeze("removed")

    for ref, key_count, join_count in [(partial, 0, 0), (joined, 1, 1), (removed, 1, 0)]:
        entity = ok(api.reader.get(f"{V1}/entities/{dom}:receipt/model", params={"release": ref}))
        assert entity["relations_recorded"] and len(entity["entity"]["spec"]["keys"]) == key_count
        tag = ref.split("@")[1]
        manifest = ok(api.reader.get(f"{V1}/domains/{dom}/releases/{tag}/manifest?format=json"))
        assert entity["relations"] == manifest["entity_relations"]
        assert len(entity["relations"]) == join_count
        if join_count:
            rel = entity["relations"][0]
            pair = rel["join_keys"][0]
            assert (rel["name"], pair["from"]["code"], pair["to"]["code"]) == (
                "invoice_for",
                "receipt.id",
                "invoice.id",
            )

    diff = ok(
        api.reader.get(f"{V1}/domains/{dom}/releases/removed/diff", params={"from": "joined"})
    )
    assert [r["term"]["code"] for r in diff["changed"]] == ["receipt"] and len(diff["relation_changes"]) == 1
    assert diff["relation_changes"][0]["from"]["name"] == "invoice_for"
    assert diff["relation_changes"][0]["to"] is None
