"""契約：業務域 / 主題域、術語生命週期、綁定、混合檢索、歸一化、反饋與建議審核。"""

from conftest import eventually, ok

V1 = "/api/v1"


def _publish(api, term_id: int) -> None:
    ok(api.admin.post(f"{V1}/terms/{term_id}:submit"))
    assert ok(api.admin.post(f"{V1}/terms/{term_id}:approve"))["status"] == "published"


def test_semantic_flow(api, ids):
    D, B = ids.code("ecom"), ids.code("b2b")
    S = ids.code("dw")  # 手工登記數據集的 schema

    # ---- 業務域 / 主題域 ----
    ok(api.admin.post(f"{V1}/domains", json={"code": D, "name": "电商"}), 201)
    ok(api.admin.post(f"{V1}/domains", json={"code": B, "name": "B2B"}), 201)
    assert api.admin.post(f"{V1}/domains", json={"code": D, "name": "x"}).status_code == 409
    ok(api.admin.post(f"{V1}/domains/{D}/subjects", json={"code": "trade", "name": "交易"}), 201)
    ok(
        api.admin.post(
            f"{V1}/domains/{D}/subjects",
            json={"code": "order", "name": "订单", "parent_code": "trade"},
        ),
        201,
    )
    tree = ok(api.reader.get(f"{V1}/domains/{D}/subjects"))
    assert tree[0]["children"][0]["path"] == f"{D}.trade.order"

    # ---- 鑑權 ----
    assert api.anon.get(f"{V1}/domains").status_code == 401
    assert (
        api.reader.post(f"{V1}/domains", json={"code": ids.code("x"), "name": "x"}).status_code
        == 403
    )

    # ---- 手工登記數據集 ----
    ok(
        api.admin.post(
            f"{V1}/datasets",
            json={
                "schema_name": S,
                "table_name": "dws_trade_d",
                "fields": [{"name": "gmv_amt"}, {"name": "order_status"}],
            },
        ),
        201,
    )
    ok(
        api.admin.post(
            f"{V1}/datasets",
            json={
                "schema_name": S,
                "table_name": "dim_customer",
                "fields": [{"name": "customer_level"}],
            },
        ),
        201,
    )

    # ---- 術語（草稿）----
    gmv = ok(
        api.admin.post(
            f"{V1}/terms",
            json={
                "domain": D,
                "subject": "trade",
                "code": "gmv",
                "name": "成交总额",
                "term_type": "metric",
                "definition": "统计周期内已支付订单的总金额",
                "aliases": [
                    {"text": "GMV", "alias_type": "abbr"},
                    {"text": "流水", "scope_domain": D},
                ],
            },
        ),
        201,
    )
    assert gmv["status"] == "draft" and gmv["subject"] == f"{D}.trade"
    hvc = ok(
        api.admin.post(
            f"{V1}/terms",
            json={
                "domain": D,
                "code": "high_value_customer",
                "name": "高价值客户",
                "term_type": "dim_value",
                "aliases": [{"text": "大客", "scope_domain": D}],
            },
        ),
        201,
    )
    ka = ok(
        api.admin.post(
            f"{V1}/terms",
            json={
                "domain": B,
                "code": "key_account",
                "name": "大客户",
                "term_type": "dim_value",
                "aliases": [{"text": "大客", "scope_domain": B}, {"text": "KA"}],
            },
        ),
        201,
    )
    assert api.admin.post(f"{V1}/terms/{gmv['id']}:approve").status_code == 409  # 草稿不能直接審批

    ok(
        api.admin.post(
            f"{V1}/terms/{gmv['id']}/field-bindings",
            json={
                "dataset": f"{S}.dws_trade_d",
                "field": "gmv_amt",
                "role": "metric",
                "expression": "SUM(gmv_amt)",
                "filter": "order_status <> 'CANCEL'",
                "is_primary": True,
            },
        ),
        201,
    )
    ok(
        api.admin.post(
            f"{V1}/terms/{hvc['id']}/value-mappings",
            json={
                "dataset": f"{S}.dim_customer",
                "field": "customer_level",
                "operator": "in",
                "values": ["VIP3", "VIP4"],
            },
        ),
        201,
    )

    # 未發布的術語不可檢索
    hits = ok(api.reader.post(f"{V1}/search", json={"query": "GMV", "domains": [D]}))["hits"]
    assert all(h["term"]["domain"] != D for h in hits)

    for t in (gmv, hvc, ka):
        _publish(api, t["id"])

    # ---- 混合檢索 ----
    def search_gmv():
        r = ok(
            api.reader.post(
                f"{V1}/search",
                json={
                    "query": "gmv",
                    "domains": [D],
                    "include": ["bindings", "explain", "aliases"],
                },
            )
        )
        top = r["hits"][0]
        assert (top["term"]["code"], top["term"]["domain"]) == ("gmv", D)
        # 索引是最終一致的：詞典版本先於檢索文檔生效，等到字面通道全部命中
        assert {m["channel"] for m in top["matched"]} >= {"dict", "bm25"}
        return r

    r = eventually(search_gmv)
    top = r["hits"][0]
    assert top["field_bindings"][0]["expression"] == "SUM(gmv_amt)"
    assert set(top["aliases"]) == {"GMV", "流水"}
    assert 0 < top["score"] <= 1 and r["query_id"]

    def search_key_account():
        """等待 B2B 術語自己的索引完成，再核對業務域內的別名排序。"""
        result = ok(api.reader.post(f"{V1}/search", json={"query": "大客", "domains": [B]}))
        assert result["hits"] and result["hits"][0]["term"]["code"] == "key_account"
        return result

    r = eventually(search_key_account)
    assert all(h["term"]["domain"] != D for h in r["hits"])

    r = ok(api.reader.post(f"{V1}/search", json={"query": "成交", "subject": f"{D}.trade"}))
    assert r["hits"][0]["term"]["code"] == "gmv"

    # ---- 歸一化 ----
    res = ok(
        api.reader.post(
            f"{V1}/normalize",
            json={"text": "上個月大客的GMV掉了多少", "domain": D, "today": "2026-12-01"},
        )
    )
    ents = {e["text"]: e for e in res["entities"]}
    assert ents["上個月"]["resolved"] == {
        "start": "2026-11-01",
        "end": "2026-11-30",
        "grain": "month",
    }
    assert ents["上個月"]["term"]["id"] is None and ents["上個月"]["method"] == "rule"
    assert (
        ents["大客"]["term"]["code"] == "high_value_customer"
        and ents["大客"]["status"] == "accepted"
    )
    assert ents["大客"]["value_mappings"][0]["values"] == ["VIP3", "VIP4"]
    assert ents["GMV"]["field_bindings"][0]["dataset"] == f"{S}.dws_trade_d"
    assert ents["大客"]["span"] == [3, 5]
    assert res["normalized_text"].startswith("上月高价值客户的成交总额")
    assert [e["index"] for e in res["entities"]] == list(range(len(res["entities"])))

    # 未指定業務域時，同句的 GMV 把「大客」拉向電商含義，但與 B2B 含義差距不足 → 需要確認
    res2 = ok(api.reader.post(f"{V1}/normalize", json={"text": "大客的gmv"}))
    e2 = next(e for e in res2["entities"] if e["text"] == "大客")
    assert e2["status"] == "needs_confirmation" and e2["index"] in res2["needs_confirmation"]
    assert e2["alternatives"]

    # ---- 反饋糾正 → 自動生成建議 → 審核 → 生效 ----
    idx = ents["大客"]["index"]
    fb = ok(
        api.reader.post(
            f"{V1}/feedback",
            json={
                "query_id": res["query_id"],
                "entity_index": idx,
                "accepted": False,
                "correct_term_id": ka["id"],
            },
        ),
        201,
    )
    assert fb["suggestion_id"]
    pending = ok(api.admin.get(f"{V1}/suggestions", params={"status": "pending"}))
    assert fb["suggestion_id"] in {s["id"] for s in pending}

    sug = ok(
        api.reader.post(
            f"{V1}/suggestions", json={"alias": "大金主", "term_id": hvc["id"], "domain": D}
        ),
        201,
    )
    assert api.reader.post(f"{V1}/suggestions/{sug['id']}:accept").status_code == 403
    assert ok(api.admin.post(f"{V1}/suggestions/{sug['id']}:accept"))["status"] == "accepted"

    def new_alias_effective():
        r = ok(api.reader.post(f"{V1}/normalize", json={"text": "大金主有多少", "domain": D}))
        assert r["entities"][0]["term"]["code"] == "high_value_customer", r

    eventually(new_alias_effective)

    # ---- 批量解析 / 綁定查詢 ----
    res = ok(api.reader.post(f"{V1}/resolve", json={"phrases": ["流水", "KA"], "domain": D}))
    assert res["results"][0]["hit"]["term"]["code"] == "gmv"
    res = ok(
        api.reader.post(
            f"{V1}/bindings/lookup", json={"term_ids": [gmv["id"]], "dataset": f"{S}.dws_trade_d"}
        )
    )
    assert res[0]["field_bindings"][0]["field"] == "gmv_amt"
    assert res[0]["field_bindings"][0]["dataset_kind"] == "table"

    # ---- 術語上下文 / 主題域移動 ----
    ctx = ok(api.reader.get(f"{V1}/terms/{gmv['id']}/context"))
    assert {a["text"] for a in ctx["aliases"]} == {"GMV", "流水"}
    sid = tree[0]["children"][0]["id"]
    moved = ok(api.admin.patch(f"{V1}/subjects/{sid}", json={"parent_code": ""}))
    assert moved["path"] == f"{D}.order"


def test_errors_are_problem_details(api, ids):
    r = api.reader.get(f"{V1}/domains/{ids.code('nope')}")
    assert r.status_code == 404
    body = r.json()
    assert body["status"] == 404 and body["title"] == "Not Found" and body["detail"]
    assert r.headers["content-type"].startswith("application/problem+json")
    assert api.reader.post(f"{V1}/search", json={"query": ""}).status_code == 422


def test_semantic_options_and_errors(api, ids):
    """核對語義入口的過濾、空集合、同步重建權限及校驗狀態碼。"""
    dom = ids.code("options")
    ok(api.admin.post(f"{V1}/domains", json={"code": dom, "name": "查詢選項"}), 201)
    t = ok(
        api.admin.post(
            f"{V1}/terms",
            json={
                "code": "opt",
                "domain": dom,
                "name": "選項指標",
                "term_type": "metric",
            },
        ),
        201,
    )
    _publish(api, t["id"])

    def lookup(**options):
        """每次使用相同名稱及域，只改變要驗證的查詢選項。"""
        return ok(
            api.reader.post(f"{V1}/search", json={"query": "選項指標", "domains": [dom], **options})
        )["hits"]

    def indexed():
        """等候三個通道都看見新的術語，並驗證已請求的空集合仍出現在響應內。"""
        h = lookup(include=["bindings", "aliases", "explain"], rerank=True)[0]
        assert {m["channel"] for m in h["matched"]} == {"dict", "bm25", "vector"}
        assert h["aliases"] == h["field_bindings"] == h["value_mappings"] == []

    eventually(indexed)
    basic = lookup(include=[], top_k=1)[0]
    assert set(basic) == {"term", "score"} and "subject" not in basic["term"]
    assert all(h["term"]["type"] == "entity" for h in lookup(term_types=["entity"]))
    for options in [
        {"query": "x" * 513},
        {"top_k": 0},
        {"term_types": ["bad"]},
        {"include": [None]},
        {"rerank": None},
    ]:
        assert api.reader.post(f"{V1}/search", json={"query": "q", **options}).status_code == 422
    assert api.reader.post(f"{V1}/resolve", json={"phrases": []}).status_code == 422
    assert (
        api.reader.post(f"{V1}/normalize", json={"text": "x", "today": "2026-02-30"}).status_code
        == 422
    )
    assert api.reader.post(f"{V1}/admin/reindex").status_code == 403
    for route, payload in [
        ("search", {"query": "x"}),
        ("normalize", {"text": "x"}),
        ("resolve", {"phrases": ["x"]}),
    ]:
        assert (
            api.reader.post(
                f"{V1}/{route}", json={**payload, "dataset": ids.code("unknown")}
            ).status_code
            == 404
        )
