"""契約：管理類接口（M1 遷移到 Go 的範圍）。

業務域 / 主題域、術語與生命週期、別名、建議審核、反饋。
重點覆蓋：響應結構、校驗（422）、權限（401 / 403）、狀態衝突（409）、不存在（404）。
"""

import uuid

from conftest import ok

V1 = "/api/v1"
MISSING = 999_999_999


def _status(resp) -> int:
    return resp.status_code


def _is_problem(resp, status: int) -> None:
    """錯誤響應統一為 RFC 9457 Problem Details。"""
    assert resp.status_code == status, resp.text
    if status != 422:  # 校驗錯誤的格式允許實現差異，只約束狀態碼
        body = resp.json()
        assert body["status"] == status and body["title"] and body["detail"], body


# ---------------- 業務域 / 主題域 ----------------
def test_domains_and_subjects(api, ids):
    D, E = ids.code("mg"), ids.code("mg_empty")

    created = ok(api.admin.post(f"{V1}/domains", json={"code": D, "name": "管理測試"}), 201)
    assert created["code"] == D and created["status"] == "active" and created["subjects"] is None
    assert {"id", "name", "description", "owner"} <= set(created)
    _is_problem(api.writer.post(f"{V1}/domains", json={"code": E, "name": "x"}), 403)
    assert _status(api.admin.post(f"{V1}/domains", json={"code": "Bad-Code", "name": "x"})) == 422
    assert _status(api.admin.post(f"{V1}/domains", json={"code": E})) == 422

    listed = ok(api.reader.get(f"{V1}/domains"))
    assert next(d for d in listed if d["code"] == D)["subjects"] is None
    listed = ok(api.reader.get(f"{V1}/domains", params={"include_subjects": "true"}))
    assert next(d for d in listed if d["code"] == D)["subjects"] == []

    upd = ok(api.admin.patch(f"{V1}/domains/{D}", json={"description": "新說明", "owner": "alice"}))
    assert (upd["description"], upd["owner"], upd["name"]) == ("新說明", "alice", "管理測試")
    assert _status(api.admin.patch(f"{V1}/domains/{D}", json={"status": "archived"})) == 422
    _is_problem(api.admin.patch(f"{V1}/domains/{ids.code('nope')}", json={"name": "x"}), 404)

    # 主題域：writer 可建；按 sort_order、id 排序
    b = ok(
        api.writer.post(
            f"{V1}/domains/{D}/subjects", json={"code": "b", "name": "B", "sort_order": 2}
        ),
        201,
    )
    a = ok(
        api.writer.post(
            f"{V1}/domains/{D}/subjects", json={"code": "a", "name": "A", "sort_order": 1}
        ),
        201,
    )
    assert a["path"] == f"{D}.a" and a["parent_id"] is None and "children" not in a
    a1 = ok(
        api.writer.post(
            f"{V1}/domains/{D}/subjects", json={"code": "a1", "name": "A1", "parent_code": "a"}
        ),
        201,
    )
    assert (a1["path"], a1["parent_id"]) == (f"{D}.a.a1", a["id"])
    ok(
        api.writer.post(
            f"{V1}/domains/{D}/subjects", json={"code": "b1", "name": "B1", "parent_code": f"{D}.b"}
        ),
        201,
    )
    _is_problem(
        api.writer.post(f"{V1}/domains/{D}/subjects", json={"code": "a", "name": "dup"}), 409
    )
    _is_problem(
        api.writer.post(
            f"{V1}/domains/{D}/subjects", json={"code": "z", "name": "z", "parent_code": "nope"}
        ),
        404,
    )
    _is_problem(api.reader.post(f"{V1}/domains/{D}/subjects", json={"code": "r", "name": "r"}), 403)

    tree = ok(api.reader.get(f"{V1}/domains/{D}/subjects"))
    assert [n["code"] for n in tree] == ["a", "b"]
    assert [c["code"] for c in tree[0]["children"]] == ["a1"] and tree[0]["children"][0][
        "children"
    ] == []
    assert (
        ok(api.reader.get(f"{V1}/domains/{D}"))["subjects"][1]["children"][0]["path"] == f"{D}.b.b1"
    )

    # 更新與移動
    renamed = ok(
        api.writer.patch(f"{V1}/subjects/{a['id']}", json={"name": "A 改", "sort_order": 5})
    )
    assert (renamed["name"], renamed["sort_order"], renamed["path"]) == ("A 改", 5, f"{D}.a")
    assert (
        _status(api.writer.patch(f"{V1}/subjects/{a['id']}", json={"parent_code": "a1"})) == 422
    )  # 移到自己子樹
    moved = ok(api.writer.patch(f"{V1}/subjects/{a1['id']}", json={"parent_code": "b"}))
    assert (moved["path"], moved["parent_id"]) == (f"{D}.b.a1", b["id"])
    moved = ok(api.writer.patch(f"{V1}/subjects/{a1['id']}", json={"parent_code": ""}))
    assert (moved["path"], moved["parent_id"]) == (f"{D}.a1", None)
    _is_problem(api.writer.patch(f"{V1}/subjects/{MISSING}", json={"name": "x"}), 404)

    # 刪除：有術語的子樹不能刪；空子樹連同子節點一起刪
    t = ok(
        api.writer.post(
            f"{V1}/terms",
            json={
                "domain": D,
                "subject": "a",
                "code": "t1",
                "name": "術語一",
                "term_type": "metric",
            },
        ),
        201,
    )
    _is_problem(api.writer.delete(f"{V1}/subjects/{a['id']}"), 409)
    assert _status(api.writer.delete(f"{V1}/subjects/{b['id']}")) == 204
    assert [n["code"] for n in ok(api.reader.get(f"{V1}/domains/{D}/subjects"))] == ["a1", "a"]

    # 業務域：有術語不能刪；空域可刪
    _is_problem(api.admin.delete(f"{V1}/domains/{D}"), 409)
    ok(api.admin.post(f"{V1}/domains", json={"code": E, "name": "空域"}), 201)
    ok(api.writer.post(f"{V1}/domains/{E}/subjects", json={"code": "s", "name": "S"}), 201)
    _is_problem(api.writer.delete(f"{V1}/domains/{E}"), 403)
    assert _status(api.admin.delete(f"{V1}/domains/{E}")) == 204
    _is_problem(api.reader.get(f"{V1}/domains/{E}"), 404)
    assert t["subject"] == f"{D}.a"


# ---------------- 術語與生命週期 ----------------
def test_terms_lifecycle(api, ids):
    D = ids.code("tl")
    ok(api.admin.post(f"{V1}/domains", json={"code": D, "name": "生命週期"}), 201)
    ok(api.writer.post(f"{V1}/domains/{D}/subjects", json={"code": "s", "name": "S"}), 201)

    base = {"domain": D, "term_type": "metric"}
    assert _status(api.writer.post(f"{V1}/terms", json={**base, "code": "Bad", "name": "x"})) == 422
    assert (
        _status(
            api.writer.post(
                f"{V1}/terms", json={**base, "code": "x1", "name": "x", "term_type": "nope"}
            )
        )
        == 422
    )
    assert _status(api.writer.post(f"{V1}/terms", json={**base, "code": "x2"})) == 422
    _is_problem(
        api.writer.post(
            f"{V1}/terms", json={**base, "domain": ids.code("nope"), "code": "x3", "name": "x"}
        ),
        404,
    )
    _is_problem(api.reader.post(f"{V1}/terms", json={**base, "code": "x4", "name": "x"}), 403)

    t1 = ok(
        api.writer.post(
            f"{V1}/terms",
            json={
                **base,
                "code": "rev",
                "name": "收入",
                "subject": f"{D}.s",
                "definition": "已收款金额",
                "aliases": [{"text": "进项"}],
            },
        ),
        201,
    )
    assert t1 == {
        **t1,
        "status": "draft",
        "version": 1,
        "replaced_by": None,
        "extra": {},
        "domain": D,
        "subject": f"{D}.s",
        "name_en": None,
        "formula": None,
    }
    _is_problem(api.writer.post(f"{V1}/terms", json={**base, "code": "rev", "name": "重複"}), 409)
    t2 = ok(
        api.writer.post(
            f"{V1}/terms", json={**base, "code": "cost", "name": "成本", "term_type": "dimension"}
        ),
        201,
    )
    t3 = ok(
        api.writer.post(f"{V1}/terms", json={**base, "code": "rev_v2", "name": "收入（新口徑）"}),
        201,
    )

    assert ok(api.reader.get(f"{V1}/terms/{t1['id']}")) == t1
    _is_problem(api.reader.get(f"{V1}/terms/{MISSING}"), 404)

    # 列表過濾與分頁
    page = ok(api.reader.get(f"{V1}/terms", params={"domain": D}))
    assert page["total"] == 3 and [x["code"] for x in page["items"]] == ["rev", "cost", "rev_v2"]
    assert (
        ok(api.reader.get(f"{V1}/terms", params={"domain": D, "term_type": "dimension"}))["total"]
        == 1
    )
    assert (
        ok(api.reader.get(f"{V1}/terms", params={"domain": D, "code": "rev"}))["items"][0]["id"]
        == t1["id"]
    )
    assert ok(api.reader.get(f"{V1}/terms", params={"domain": D, "q": "收入"}))["total"] == 2
    assert ok(api.reader.get(f"{V1}/terms", params={"domain": D, "subject": "s"}))["total"] == 1
    p2 = ok(api.reader.get(f"{V1}/terms", params={"domain": D, "limit": 1, "offset": 1}))
    assert p2["total"] == 3 and [x["code"] for x in p2["items"]] == ["cost"]
    assert _status(api.reader.get(f"{V1}/terms", params={"limit": 0})) == 422
    assert _status(api.reader.get(f"{V1}/terms", params={"status": "bogus"})) == 422

    # 草稿修改不升版本
    upd = ok(api.writer.patch(f"{V1}/terms/{t1['id']}", json={"name": "收入额"}))
    assert (upd["name"], upd["version"]) == ("收入额", 1)

    # 生命週期
    _is_problem(api.reviewer.post(f"{V1}/terms/{t1['id']}:approve"), 409)  # 草稿不能直接審批
    assert ok(api.writer.post(f"{V1}/terms/{t1['id']}:submit"))["status"] == "in_review"
    _is_problem(api.writer.post(f"{V1}/terms/{t1['id']}:submit"), 409)
    _is_problem(api.writer.post(f"{V1}/terms/{t1['id']}:approve"), 403)
    assert ok(api.reviewer.post(f"{V1}/terms/{t1['id']}:approve"))["status"] == "published"
    aliases = ok(api.reader.get(f"{V1}/terms/{t1['id']}/aliases"))
    assert [(a["text"], a["status"]) for a in aliases] == [
        ("进项", "published")
    ]  # 審批時草稿別名一併發布

    ok(api.writer.post(f"{V1}/terms/{t2['id']}:submit"))
    assert ok(api.reviewer.post(f"{V1}/terms/{t2['id']}:reject"))["status"] == "draft"
    _is_problem(api.reviewer.post(f"{V1}/terms/{MISSING}:submit"), 404)

    # 已發布術語修改：先存為待審修訂，當前發布版不變；審批後生效、版本 +1（M5.2）
    upd = ok(
        api.writer.patch(f"{V1}/terms/{t1['id']}", json={"definition": "实收金额", "subject": None})
    )
    assert (upd["version"], upd["definition"], upd["subject"]) == (1, "已收款金额", f"{D}.s")
    assert (upd["revision"]["status"], upd["revision"]["base_version"]) == ("draft", 1)
    _is_problem(api.writer.patch(f"{V1}/terms/{t1['id']}", json={"subject": "nope"}), 404)
    ok(api.writer.post(f"{V1}/terms/{t1['id']}:submit"))
    upd = ok(api.reviewer.post(f"{V1}/terms/{t1['id']}:approve"))
    assert (upd["version"], upd["definition"], upd["subject"]) == (2, "实收金额", None)
    assert upd["status"] == "published" and "revision" not in upd

    # 廢棄
    _is_problem(api.writer.post(f"{V1}/terms/{t1['id']}:deprecate"), 403)
    _is_problem(api.reviewer.post(f"{V1}/terms/{t2['id']}:deprecate"), 409)  # 草稿不能廢棄
    assert (
        _status(
            api.reviewer.post(f"{V1}/terms/{t1['id']}:deprecate", json={"replaced_by": t1["id"]})
        )
        == 422
    )
    _is_problem(
        api.reviewer.post(f"{V1}/terms/{t1['id']}:deprecate", json={"replaced_by": MISSING}), 404
    )
    dep = ok(api.reviewer.post(f"{V1}/terms/{t1['id']}:deprecate", json={"replaced_by": t3["id"]}))
    assert (dep["status"], dep["replaced_by"]) == ("deprecated", t3["id"])
    _is_problem(api.writer.patch(f"{V1}/terms/{t1['id']}", json={"name": "x"}), 409)

    ok(api.writer.post(f"{V1}/terms/{t3['id']}:submit"))
    ok(api.reviewer.post(f"{V1}/terms/{t3['id']}:approve"))
    assert (
        ok(api.reviewer.post(f"{V1}/terms/{t3['id']}:deprecate"))["replaced_by"] is None
    )  # 無請求體


# ---------------- 別名 ----------------
def test_aliases(api, ids):
    D, OTHER = ids.code("al"), ids.code("al_other")
    for code in (D, OTHER):
        ok(api.admin.post(f"{V1}/domains", json={"code": code, "name": code}), 201)
    ok(api.writer.post(f"{V1}/domains/{D}/subjects", json={"code": "s", "name": "S"}), 201)
    pub = ok(
        api.writer.post(
            f"{V1}/terms", json={"domain": D, "code": "p", "name": "已發布", "term_type": "metric"}
        ),
        201,
    )
    draft = ok(
        api.writer.post(
            f"{V1}/terms", json={"domain": D, "code": "d", "name": "草稿", "term_type": "metric"}
        ),
        201,
    )
    ok(api.writer.post(f"{V1}/terms/{pub['id']}:submit"))
    ok(api.reviewer.post(f"{V1}/terms/{pub['id']}:approve"))

    url = f"{V1}/terms/{pub['id']}/aliases"
    by_reviewer = ok(api.reviewer.post(url, json={"text": "盘子", "alias_type": "slang"}), 201)
    assert by_reviewer == {
        **by_reviewer,
        "term_id": pub["id"],
        "text": "盘子",
        "alias_type": "slang",
        "scope_domain": None,
        "scope_subject": None,
        "weight": 1.0,
        "source": "manual",
        "status": "published",
    }
    by_writer = ok(
        api.writer.post(
            url, json={"text": "大盘", "scope_domain": D, "scope_subject": "s", "weight": 1.5}
        ),
        201,
    )
    assert (by_writer["status"], by_writer["scope_domain"], by_writer["scope_subject"]) == (
        "draft",
        D,
        f"{D}.s",
    )
    on_draft = ok(
        api.reviewer.post(f"{V1}/terms/{draft['id']}/aliases", json={"text": "盘子"}), 201
    )
    assert on_draft["status"] == "draft"  # 術語未發布，審核員添加也是草稿

    _is_problem(api.reviewer.post(url, json={"text": "盘子"}), 409)  # 同文本同作用域重複
    ok(api.reviewer.post(url, json={"text": "盘子", "scope_domain": OTHER}), 201)  # 不同作用域可以
    _is_problem(api.reviewer.post(url, json={"text": "x", "scope_domain": ids.code("nope")}), 404)
    _is_problem(api.reader.post(url, json={"text": "x"}), 403)
    assert _status(api.writer.post(url, json={"text": "x", "weight": 5})) == 422
    assert _status(api.writer.post(url, json={"text": ""})) == 422
    _is_problem(api.reader.get(f"{V1}/terms/{MISSING}/aliases"), 404)

    _is_problem(api.writer.post(f"{V1}/alias-bindings/{by_writer['id']}:approve"), 403)
    assert (
        ok(api.reviewer.post(f"{V1}/alias-bindings/{by_writer['id']}:approve"))["status"]
        == "published"
    )
    _is_problem(api.reviewer.post(f"{V1}/alias-bindings/{MISSING}:approve"), 404)
    assert _status(api.writer.delete(f"{V1}/alias-bindings/{by_reviewer['id']}")) == 204
    _is_problem(api.writer.delete(f"{V1}/alias-bindings/{by_reviewer['id']}"), 404)

    texts = [(a["text"], a["scope_domain"]) for a in ok(api.reader.get(url))]
    assert texts == [("大盘", D), ("盘子", OTHER)]


# ---------------- 建議與反饋 ----------------
def test_suggestions_and_feedback(api, ids):
    D = ids.code("sg")
    ok(api.admin.post(f"{V1}/domains", json={"code": D, "name": "建議"}), 201)
    t = ok(
        api.writer.post(
            f"{V1}/terms",
            json={"domain": D, "code": "t", "name": "建议术语", "term_type": "metric"},
        ),
        201,
    )
    ok(api.writer.post(f"{V1}/terms/{t['id']}:submit"))
    ok(api.reviewer.post(f"{V1}/terms/{t['id']}:approve"))

    s1 = ok(
        api.reader.post(
            f"{V1}/suggestions",
            json={"alias": "黑话一", "term_id": t["id"], "domain": D, "reason": "用户说的"},
        ),
        201,
    )
    assert s1 == {
        **s1,
        "alias": "黑话一",
        "term_id": t["id"],
        "domain": D,
        "alias_type": "slang",
        "reason": "用户说的",
        "source": "api",
        "status": "pending",
    }
    assert s1["created_by"]
    _is_problem(
        api.reader.post(f"{V1}/suggestions", json={"alias": "黑话一", "term_id": t["id"]}), 409
    )
    _is_problem(api.reader.post(f"{V1}/suggestions", json={"alias": "x", "term_id": MISSING}), 404)
    _is_problem(
        api.reader.post(
            f"{V1}/suggestions", json={"alias": "x", "term_id": t["id"], "domain": ids.code("nope")}
        ),
        404,
    )
    s2 = ok(
        api.reader.post(
            f"{V1}/suggestions", json={"alias": "黑话二", "term_id": t["id"], "source": "mcp"}
        ),
        201,
    )

    _is_problem(api.reader.get(f"{V1}/suggestions"), 403)
    pending = {s["id"]: s["term_name"] for s in ok(api.writer.get(f"{V1}/suggestions"))}
    assert pending[s1["id"]] == pending[s2["id"]] == t["name"]

    _is_problem(api.writer.post(f"{V1}/suggestions/{s1['id']}:accept"), 403)
    assert ok(api.reviewer.post(f"{V1}/suggestions/{s2['id']}:reject"))["status"] == "rejected"
    _is_problem(api.reviewer.post(f"{V1}/suggestions/{s2['id']}:accept"), 409)
    assert s2["id"] in {
        s["id"] for s in ok(api.writer.get(f"{V1}/suggestions", params={"status": "rejected"}))
    }
    assert ok(api.reviewer.post(f"{V1}/suggestions/{s1['id']}:accept"))["status"] == "accepted"
    _is_problem(api.reviewer.post(f"{V1}/suggestions/{MISSING}:accept"), 404)

    alias = next(
        a for a in ok(api.reader.get(f"{V1}/terms/{t['id']}/aliases")) if a["text"] == "黑话一"
    )
    assert (alias["source"], alias["status"], alias["scope_domain"]) == (
        "suggest:api",
        "published",
        D,
    )

    # 反饋
    assert (
        _status(
            api.reader.post(f"{V1}/feedback", json={"query_id": "not-a-uuid", "accepted": True})
        )
        == 422
    )
    _is_problem(
        api.reader.post(f"{V1}/feedback", json={"query_id": str(uuid.uuid4()), "accepted": True}),
        404,
    )
    q = ok(api.reader.post(f"{V1}/search", json={"query": "建议术语", "domains": [D]}))
    fb = ok(
        api.reader.post(f"{V1}/feedback", json={"query_id": q["query_id"], "accepted": True}), 201
    )
    assert fb["id"] and fb["suggestion_id"] is None


def test_generated_codes_survive_renames(api):
    """建立時省略編碼即可串接四種資源，更名後既有引用仍可讀取。"""
    domain = ok(api.admin.post(f"{V1}/domains", json={"name": "目錄驗證"}), 201)["code"]
    root = f"{V1}/domains/{domain}"
    subject = ok(api.writer.post(root + "/subjects", json={"name": "子分類"}), 201)
    terms = [
        ok(api.writer.post(f"{V1}/terms", json={
            "name": "同名術語", "term_type": "concept", "domain": domain, "subject": subject["path"]
        }), 201) for _ in range(2)
    ]
    assert terms[0]["code"] != terms[1]["code"]
    ref = f"{V1}/terms/{terms[0]['id']}"
    assert ok(api.writer.patch(ref, json={"name": "新名稱"}))["code"] == terms[0]["code"]
    assert ok(api.reader.get(ref))["subject"] == subject["path"]
    src = ok(api.admin.post(f"{V1}/datasources", json={
        "name": "接口驗證", "kind": "openapi",
        "config": {"spec": {"openapi": "3.0.3", "info": {"title": "測試", "version": "1"},
                            "paths": {"/health": {"get": {"operationId": "health",
                                "responses": {"200": {"description": "ok"}}}}}}}
    }), 201)
    assert ok(api.writer.post(f"{V1}/datasources/{src['code']}:sync"))["status"] == "success"
    assert ok(api.reader.get(f"{V1}/datasets", params={"source": src["code"]}))[0]["name"] == "health"
    for bad in ("", None, "Bad-Code"):
        assert api.admin.post(f"{V1}/domains", json={"name": "格式校驗", "code": bad}).status_code == 422
