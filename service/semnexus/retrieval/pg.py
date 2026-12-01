"""PostgreSQL 召回通道：BM25 近似（tsvector + ts_rank_cd）與向量（pgvector HNSW）。"""

import re
from typing import Any

from sqlalchemy import text
from sqlalchemy.orm import Session

from semnexus.retrieval.base import DocHit, PreparedQuery, SearchFilter

_TOKEN_OK = re.compile(r"^\w+$", re.UNICODE)


def _like_escape(s: str) -> str:
    return s.replace("\\", "\\\\").replace("%", "\\%").replace("_", "\\_")


def filter_sql(f: SearchFilter) -> tuple[str, dict[str, Any]]:
    clauses = ["sd.status = 'published'"]
    params: dict[str, Any] = {}
    if f.domain_ids is not None:
        clauses.append("sd.domain_id = ANY(:domain_ids)")
        params["domain_ids"] = list(f.domain_ids)
    if f.subject_path:
        clauses.append("(sd.subject_path = :sp OR sd.subject_path LIKE :sp_like)")
        params["sp"] = f.subject_path
        params["sp_like"] = _like_escape(f.subject_path) + ".%"
    if f.term_types:
        clauses.append("sd.term_type = ANY(:term_types)")
        params["term_types"] = list(f.term_types)
    if f.dataset_id is not None:
        clauses.append(
            "sd.term_id IN ("
            " SELECT fb.term_id FROM field_binding fb JOIN dataset_field df ON df.id = fb.field_id"
            " WHERE df.dataset_id = :dataset_id AND df.sync_state = 'active'"
            " UNION SELECT vm.term_id FROM value_mapping vm JOIN dataset_field df2"
            " ON df2.id = vm.field_id WHERE df2.dataset_id = :dataset_id AND df2.sync_state = 'active')"
        )
        params["dataset_id"] = f.dataset_id
    return " AND ".join(clauses), params


def build_tsquery(tokens: list[str]) -> str | None:
    toks = sorted({t for t in tokens if _TOKEN_OK.match(t)})
    return " | ".join(toks) if toks else None


class PgBM25Retriever:
    name = "bm25"

    def retrieve(self, session: Session, q: PreparedQuery, f: SearchFilter, k: int) -> list[DocHit]:
        tsq = build_tsquery(q.tokens)
        if not tsq:
            return []
        where, params = filter_sql(f)
        sql = text(f"""
            SELECT sd.term_id, sd.doc_kind, sd.content, ts_rank_cd(sd.tsv, qq) AS s
            FROM search_doc sd, to_tsquery('simple'::regconfig, CAST(:tsq AS text)) qq
            WHERE sd.tsv @@ qq AND {where}
            ORDER BY s DESC, sd.id
            LIMIT :k
        """)
        rows = session.execute(sql, {**params, "tsq": tsq, "k": k}).all()
        return [DocHit(r.term_id, self.name, float(r.s), r.doc_kind, r.content) for r in rows]


class PgVectorRetriever:
    name = "vector"

    def __init__(self, iterative_scan: bool = True):
        self.iterative_scan = iterative_scan

    def retrieve(self, session: Session, q: PreparedQuery, f: SearchFilter, k: int) -> list[DocHit]:
        if q.embedding is None:
            return []
        where, params = filter_sql(f)
        if self.iterative_scan:
            # pgvector ≥ 0.8：帶過濾條件時持續掃描，避免過濾後結果不足
            session.execute(text("SET LOCAL hnsw.iterative_scan = 'relaxed_order'"))
        qv = "[" + ",".join(f"{x:.6f}" for x in q.embedding) + "]"
        sql = text(f"""
            SELECT sd.term_id, sd.doc_kind, sd.content,
                   1 - (sd.embedding <=> CAST(:qv AS vector)) AS sim
            FROM search_doc sd
            WHERE sd.embedding IS NOT NULL AND {where}
            ORDER BY sd.embedding <=> CAST(:qv AS vector)
            LIMIT :k
        """)
        rows = session.execute(sql, {**params, "qv": qv, "k": k}).all()
        return [DocHit(r.term_id, self.name, float(r.sim), r.doc_kind, r.content) for r in rows]
