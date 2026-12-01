"""M2 的隔離驗收，各階段由 verify_m2.sh 按真實索引和引擎狀態依序調用。"""

import json
import os
import sys
import time
from collections.abc import Callable
from pathlib import Path

import httpx
from sqlalchemy import create_engine, text

CASES = json.loads(Path(__file__).with_name("search_cases.json").read_text())
BASELINE = Path("/tmp/semnexus-search-baseline.json")
GATEWAY = "http://gateway"
PYTHON = "http://service:8000"
ADMIN = {"Authorization": "Bearer dev-admin-key"}
READER = {"Authorization": "Bearer dev-reader-key"}


def database():
    """連到當次 Compose 驗收資料庫，用來檢查 outbox 確認與索引持久化。"""
    return create_engine(os.environ["SEMNEXUS_DATABASE_URL"])


def result(client, path: str, body: dict, *, code: int = 200, admin: bool = False) -> dict:
    """透過公開 API 發送請求，經網關的語義、管理及重建路徑必須由 Go 處理。"""
    r = client.post("/api/v1" + path, json=body, headers=ADMIN if admin else READER)
    assert r.status_code == code, (path, r.status_code, r.text)
    if str(client.base_url).rstrip("/") == GATEWAY:
        assert r.headers.get("X-SemNexus-Backend") == "go", (path, r.headers)
    return r.json()


def index_rows() -> list:
    """讀取與檢索相關的所有索引欄位，排除兩次重建天然不同的自增文件 id。"""
    with database().connect() as conn:
        rows = conn.execute(
            text("""
            SELECT term_id, doc_kind, ref_id, scope_domain_id, domain_id, subject_path,
                   term_type, content, tsv::text, embedding::text, embedding_model, status
              FROM search_doc ORDER BY term_id, doc_kind, ref_id NULLS FIRST, content
        """)
        )
        return [list(row) for row in rows]


def measure(base: str) -> dict:
    """以同一組人工標註演示查詢測量召回及首選，同時比對兩端的歸一化與解析輸出。"""
    recall = top = 0
    misses = []
    with httpx.Client(base_url=base, timeout=30) as client:
        for domain, query, expected in CASES:
            r = result(client, "/search", {"domains": [domain], "query": query, "top_k": 5})
            assert not r.get("degraded"), r
            codes = [h["term"]["code"] for h in r["hits"]]
            recall += expected in codes
            top += codes[:1] == [expected]
            if codes[:1] != [expected]:
                misses.append([domain, query, expected, codes])
        semantics = []
        for path, body in [
            ("/normalize", {"text": "📊上個月大客的GMV", "domain": "ecommerce"}),
            ("/normalize", {"text": "大客的gmv"}),
            ("/normalize", {"text": "去年同期首次註冊數和𠀀", "domain": "ecommerce"}),
            ("/resolve", {"phrases": ["流水", "大客", "gmv"], "domain": "ecommerce"}),
        ]:
            if path == "/normalize":
                body["today"] = "2026-12-01"
            response = result(client, path, body)
            del response["query_id"], response["took_ms"]
            semantics.append(response)
    n = len(CASES)
    print(f"{base} ({n} queries) Recall@5={recall / n:.2%}, Top-1={top / n:.2%}", flush=True)
    return {"recall": recall / n, "top": top / n, "misses": misses, "semantics": semantics}


def baseline() -> None:
    """保存 Python worker 的索引內容和 Python REST 的評分供 Go 重建後比對。"""
    data = measure(PYTHON)
    data["index"] = index_rows()
    assert data["index"], "Python 基線沒有搜尋文件"
    BASELINE.write_text(json.dumps(data, ensure_ascii=False))


def parity() -> None:
    """兩個指標各允許一個百分點差異，並逐項檢查索引內容和語義輸出。"""
    old = json.loads(BASELINE.read_text())
    new = measure(GATEWAY)
    for key in ("recall", "top"):
        assert abs(new[key] - old[key]) <= 0.01, (key, old["misses"], new["misses"])
    rows = index_rows()
    assert rows == old["index"], "重建後兩個 worker 的索引內容不同"
    assert new["semantics"] == old["semantics"], (new["semantics"], old["semantics"])
    print(f"{len(rows)} index documents and {len(new['semantics'])} semantic responses match")


def search(client, query: str, **filters) -> dict:
    """要求命中解釋，以便從服務響應驗證實際可用的召回通道。"""
    return result(
        client, "/search", {"query": query, "include": ["explain", "bindings"], **filters}
    )


def outage() -> None:
    """引擎已停止時驗證字面、全文、過濾、權限，並製造一筆等待補建的已發布術語。"""
    with httpx.Client(base_url=GATEWAY, timeout=30) as c:
        assert c.get("/healthz").json()["engine"]["status"] == "unavailable"
        r = search(
            c,
            "ＧＭＶ",
            domains=["ecommerce"],
            subject="ecommerce.trade",
            term_types=["metric"],
            dataset="demo_dw:dw.dws_trade_d",
        )
        assert r["degraded"] and r["hits"][0]["term"]["code"] == "gmv", r
        assert {m["channel"] for m in r["hits"][0]["matched"]} == {"literal", "bm25"}
        assert all(
            b["dataset_ref"] == "demo_dw:dw.dws_trade_d"
            for h in r["hits"]
            for b in h["field_bindings"]
        )
        assert result(c, "/feedback", {"query_id": r["query_id"], "accepted": True}, code=201)["id"]
        assert search(c, "大客", domains=["b2b"])["hits"][0]["term"]["code"] == "key_account"
        assert search(c, "GMV", term_types=["time_expr"])["hits"] == []
        assert search(c, "%_")["hits"] == []
        result(c, "/search", {"query": "GMV", "domains": ["unknown_domain"]}, code=404)
        result(c, "/search", {"query": ""}, code=422)
        assert c.post("/api/v1/search", json={"query": "GMV"}).status_code == 401
        for path, body in [("/normalize", {"text": "大客"}), ("/resolve", {"phrases": ["大客"]})]:
            assert result(c, path, body, code=503)["status"] == 503
        t = result(
            c,
            "/terms",
            {
                "code": "recovery_test",
                "domain": "ecommerce",
                "name": "待補建指標",
                "term_type": "metric",
            },
            code=201,
            admin=True,
        )
        assert search(c, "待補建指標")["hits"] == []
        result(c, f"/terms/{t['id']}:submit", {}, admin=True)
        result(c, f"/terms/{t['id']}:approve", {}, admin=True)
        live = search(c, "待補建指標")["hits"][0]
        assert live["term"]["id"] == t["id"] and [m["channel"] for m in live["matched"]] == [
            "literal"
        ]
        # 同步重建會回報 503，提交過的事件和先前有效的文件仍然保留。
        result(c, "/admin/reindex", {}, admin=True, code=503)
    assert index_rows() == json.loads(BASELINE.read_text())["index"]
    print("Engine stopped: filtered literal/BM25 search, query logging and rollback verified")


def eventually(check: Callable[[], bool]) -> None:
    """等待可觀察條件成立，允許 gRPC 重連以及 worker 在退避後重試。"""
    deadline = time.monotonic() + 60
    while time.monotonic() < deadline:
        if check():
            return
        time.sleep(0.5)
    raise AssertionError("超時仍未達到預期的索引或引擎狀態")


def pending() -> None:
    """確認停機期間確實仍有已編號的未完成事件，且未產生半套新索引。"""
    with database().connect() as conn:
        count = conn.scalar(
            text(
                "SELECT count(*) FROM outbox WHERE processed_at IS NULL AND lexicon_version IS NOT NULL"
            )
        )
        assert count > 0, count
        assert not conn.scalar(
            text(
                "SELECT count(*) FROM search_doc s JOIN term t ON s.term_id=t.id WHERE t.code='recovery_test'"
            )
        )


def recovery() -> None:
    """等待常駐 Go worker 自動排空，驗證正常通道、詞典版本與停機時寫入的術語。"""
    db = database()
    with httpx.Client(base_url=GATEWAY, timeout=30) as c:

        def restored() -> bool:
            """讀取真實健康、outbox 與查詢結果，等候所有恢復條件同時成立。"""
            if c.get("/healthz").json()["engine"]["status"] != "ok":
                return False
            with db.connect() as conn:
                if conn.scalar(text("SELECT count(*) FROM outbox WHERE processed_at IS NULL")):
                    return False
            r = search(c, "待補建指標", domains=["ecommerce"])
            return (
                not r.get("degraded")
                and bool(r["hits"])
                and r["hits"][0]["term"]["code"] == "recovery_test"
                and {m["channel"] for m in r["hits"][0]["matched"]} == {"dict", "bm25", "vector"}
            )

        eventually(restored)
        assert (
            result(c, "/normalize", {"text": "待補建指標"})["entities"][0]["term"]["code"]
            == "recovery_test"
        )
    print("Engine restored: worker drained the outbox and normal semantic queries recovered")


if __name__ == "__main__":
    {
        "baseline": baseline,
        "parity": parity,
        "outage": outage,
        "pending": pending,
        "recovery": recovery,
    }[sys.argv[1]]()
