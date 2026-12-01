"""契約：健康檢查、OpenAPI、引擎依賴的內部詞典接口。"""

import pytest
from conftest import BASE_URL, INTERNAL_TOKEN, INTERNAL_URL, eventually, ok

V1 = "/api/v1"


def test_health_reports_engine(api):
    body = ok(api.anon.get("/healthz"))
    assert body["status"] == "ok"
    assert body["engine"]["status"] == "ok", body


def test_openapi_published(api):
    spec = ok(api.anon.get("/openapi.json"))
    for path in (
        "/api/v1/normalize",
        "/api/v1/search",
        "/api/v1/datasources",
        "/api/v1/bindings:import",
    ):
        assert path in spec["paths"], path
    assert not any(p.startswith("/internal") for p in spec["paths"])  # 內部接口不對外公開


def test_internal_not_exposed_publicly(api):
    """對外入口與內部接口分離時（經網關），對外入口不得暴露 /internal。"""
    if INTERNAL_URL == BASE_URL:
        pytest.skip("內部接口與對外入口是同一地址")
    assert api.anon.get("/internal/v1/lexicon").status_code == 404


def test_internal_lexicon_snapshot(api, ids):
    assert api.internal.get("/internal/v1/lexicon").status_code in (401, 403)
    assert api.internal.get(
        "/internal/v1/lexicon", headers={"X-Internal-Token": "wrong"}
    ).status_code in (401, 403)
    if not INTERNAL_TOKEN:
        pytest.skip("SEMNEXUS_CONTRACT_INTERNAL_TOKEN 未設置")

    dom = ids.code("lex")
    ok(api.admin.post(f"{V1}/domains", json={"code": dom, "name": "詞典快照"}), 201)
    t = ok(
        api.admin.post(
            f"{V1}/terms",
            json={
                "domain": dom,
                "code": "churn",
                "name": "流失率",
                "term_type": "metric",
                "aliases": [{"text": "掉粉率"}],
            },
        ),
        201,
    )
    headers = {"X-Internal-Token": INTERNAL_TOKEN}

    def snapshot():
        return ok(api.internal.get("/internal/v1/lexicon", headers=headers))

    before = snapshot()
    assert {"version", "domains", "terms", "aliases"} <= set(before)
    assert t["id"] not in {x["id"] for x in before["terms"]}  # 草稿不進詞典

    ok(api.admin.post(f"{V1}/terms/{t['id']}:submit"))
    ok(api.admin.post(f"{V1}/terms/{t['id']}:approve"))

    def published():
        snap = snapshot()
        term = next(x for x in snap["terms"] if x["id"] == t["id"])
        assert term["domain_code"] == dom and snap["domains"][dom] == term["domain_id"]
        alias = next(a for a in snap["aliases"] if a["term_id"] == t["id"])
        assert alias["text_norm"] == "掉粉率"
        assert snap["version"] > before["version"]

    eventually(published)
