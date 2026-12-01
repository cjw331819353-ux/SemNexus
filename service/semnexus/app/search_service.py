"""混合檢索（核心側編排）。

- 文本歸一化、分詞、向量、詞典匹配由智能語義引擎完成；
- BM25 / 向量 SQL 召回、RRF 融合、域加權、校準、綁定展開在核心完成；
- 術語元數據直接查數據庫，不依賴引擎的詞典緩存。
"""

import time
import uuid
from collections.abc import Callable, Sequence
from typing import Any

from sqlalchemy import select
from sqlalchemy.orm import Session

from semnexus.app.binding_service import load_bindings, resolve_dataset
from semnexus.app.common import Principal
from semnexus.app.domain_service import common_domain_id, domain_ids_for
from semnexus.app.lexicon_service import cached_version
from semnexus.config import get_settings
from semnexus.infra.engine import get_engine
from semnexus.infra.orm import AliasBinding, QueryLog, Term
from semnexus.retrieval.base import DocHit, FusedHit, PreparedQuery, SearchFilter
from semnexus.retrieval.dict_engine import EngineDictRetriever
from semnexus.retrieval.hybrid import HybridSearcher
from semnexus.retrieval.pg import PgBM25Retriever, PgVectorRetriever
from semnexus.schemas.search import (
    MatchInfo,
    ResolveItem,
    ResolveRequest,
    ResolveResponse,
    SearchHit,
    SearchRequest,
    SearchResponse,
    TermBrief,
)


# ---------------- 查詢準備 ----------------
def prepare_queries(texts: Sequence[str], lexicon_version: int) -> list[PreparedQuery]:
    """批量準備查詢：一次 Analyze（歸一化 + 分詞）+ 一次 Embed（帶 LRU 緩存）。"""
    eng = get_engine()
    analyses = eng.analyze([t.strip() for t in texts], lexicon_version)
    norms = [a.normalized.strip() for a in analyses]
    vectors = eng.embed_queries(norms)
    return [
        PreparedQuery(raw=t, norm=n, tokens=list(a.tokens), embedding=tuple(v))
        for t, n, a, v in zip(texts, norms, analyses, vectors, strict=True)
    ]


def _dict_lookup(lexicon_version: int) -> Callable[[str, SearchFilter, int], list[DocHit]]:
    """構造詞典通道的查詢函數：調用引擎 DictSearch 並轉成 DocHit。"""

    def lookup(query: str, f: SearchFilter, k: int) -> list[DocHit]:
        hits = get_engine().dict_search(
            query,
            domain_ids=f.domain_ids,
            subject_path=f.subject_path,
            term_types=f.term_types,
            limit=k,
            lexicon_version=lexicon_version,
        )
        return [DocHit(h.term_id, "dict", h.score, h.doc_kind, h.text) for h in hits]

    return lookup


def build_searcher(lexicon_version: int, use_dict: bool = True) -> HybridSearcher:
    """組裝三路（或兩路）召回。歸一化的兜底片段已排除詞典命中，可關閉詞典通道省一次調用。"""
    s = get_settings()
    retrievers: list = [PgBM25Retriever(), PgVectorRetriever(s.vector_iterative_scan)]
    if use_dict:
        retrievers.insert(0, EngineDictRetriever(_dict_lookup(lexicon_version)))
    return HybridSearcher(
        retrievers=retrievers,
        weights={"dict": s.weight_dict, "bm25": s.weight_bm25, "vector": s.weight_vector},
        rrf_k=s.rrf_k,
        per_channel_k=s.per_channel_k,
    )


def domain_boosts(db: Session, req_domain_ids: set[int]) -> Callable[[set[int]], dict[int, float]]:
    """請求指定了業務域時，公共域術語略降權（公共域本身被請求時不降）。"""
    common = common_domain_id(db)
    boost = get_settings().common_domain_boost

    def fn(term_ids: set[int]) -> dict[int, float]:
        if not req_domain_ids or common is None or common in req_domain_ids:
            return {}
        rows = db.execute(select(Term.id, Term.domain_id).where(Term.id.in_(term_ids))).all()
        return {tid: boost for tid, did in rows if did == common}

    return fn


# ---------------- 術語元數據 ----------------
def load_briefs(db: Session, term_ids: Sequence[int]) -> dict[int, TermBrief]:
    """批量加載術語摘要（id → TermBrief）。"""
    if not term_ids:
        return {}
    terms = db.scalars(select(Term).where(Term.id.in_(set(term_ids)))).unique().all()
    return {
        t.id: TermBrief(
            id=t.id,
            code=t.code,
            name=t.name,
            type=t.term_type,
            domain=t.domain.code,
            subject=t.subject.path if t.subject else None,
            definition=t.definition,
        )
        for t in terms
    }


def log_query(
    db: Session,
    kind: str,
    query: str,
    request: dict[str, Any],
    response: dict[str, Any],
    took_ms: int,
    principal: Principal,
) -> uuid.UUID:
    """記錄查詢日誌，返回 query_id（反饋時引用）。"""
    qid = uuid.uuid4()
    db.add(
        QueryLog(
            id=qid,
            kind=kind,
            query=query,
            request=request,
            response=response,
            took_ms=took_ms,
            principal=principal.name,
        )
    )
    return qid


def _hits_to_out(
    db: Session, fused: list[FusedHit], include: set[str], dataset_id: int | None
) -> list[SearchHit]:
    """融合結果 → 對外響應：術語摘要、命中解釋、別名、綁定。"""
    term_ids = [h.term_id for h in fused]
    briefs = load_briefs(db, term_ids)
    bindings = load_bindings(db, term_ids, dataset_id) if "bindings" in include else {}
    aliases: dict[int, list[str]] = {}
    if "aliases" in include and term_ids:
        for b in db.scalars(
            select(AliasBinding).where(
                AliasBinding.term_id.in_(term_ids), AliasBinding.status == "published"
            )
        ):
            aliases.setdefault(b.term_id, []).append(b.alias.text)
    out = []
    for h in fused:
        brief = briefs.get(h.term_id)
        if brief is None:
            continue
        hit = SearchHit(term=brief, score=round(h.score, 4))
        if "explain" in include:
            hit.matched = [
                MatchInfo(
                    channel=c,
                    rank=m.rank,
                    score=round(m.score, 4),
                    doc_kind=m.doc_kind,
                    text=m.text,
                )
                for c, m in h.channels.items()
            ]
        if "aliases" in include:
            hit.aliases = aliases.get(h.term_id, [])
        if "bindings" in include:
            tb = bindings.get(h.term_id)
            hit.field_bindings = tb.field_bindings if tb else []
            hit.value_mappings = tb.value_mappings if tb else []
        out.append(hit)
    return out


def run_search(
    db: Session,
    q: PreparedQuery,
    flt: SearchFilter,
    req_domain_ids: set[int],
    lexicon_version: int,
    rerank: bool = False,
    use_dict: bool = True,
) -> list[FusedHit]:
    """對一個已準備好的查詢執行混合檢索（含數據集後過濾）。"""
    fused = build_searcher(lexicon_version, use_dict).search(
        db, q, flt, domain_boosts(db, req_domain_ids), rerank
    )
    if flt.dataset_id is not None:
        # 詞典通道在引擎中，無法按數據集過濾，這裡統一後過濾
        b = load_bindings(db, [h.term_id for h in fused], flt.dataset_id)
        allowed = {tid for tid, tb in b.items() if tb.field_bindings or tb.value_mappings}
        fused = [h for h in fused if h.term_id in allowed]
    return fused


# ---------------- 對外用例 ----------------
def search(db: Session, req: SearchRequest, principal: Principal) -> SearchResponse:
    t0 = time.perf_counter()
    version = cached_version(db)
    domain_ids, req_ids = domain_ids_for(db, req.domains)
    dataset_id = resolve_dataset(db, req.dataset).id if req.dataset else None
    flt = SearchFilter(
        domain_ids=domain_ids,
        subject_path=req.subject,
        term_types=list(req.term_types) if req.term_types else None,
        dataset_id=dataset_id,
    )
    (q,) = prepare_queries([req.query], version)
    fused = run_search(db, q, flt, req_ids, version, req.rerank)[: req.top_k]
    hits = _hits_to_out(db, fused, set(req.include), dataset_id)
    took = int((time.perf_counter() - t0) * 1000)
    qid = log_query(
        db,
        "search",
        req.query,
        req.model_dump(mode="json"),
        {"hits": [{"term_id": h.term.id, "score": h.score} for h in hits]},
        took,
        principal,
    )
    return SearchResponse(query_id=qid, hits=hits, took_ms=took)


def resolve(db: Session, req: ResolveRequest, principal: Principal) -> ResolveResponse:
    t0 = time.perf_counter()
    version = cached_version(db)
    domain_ids, req_ids = domain_ids_for(db, [req.domain] if req.domain else None)
    dataset_id = resolve_dataset(db, req.dataset).id if req.dataset else None
    flt = SearchFilter(domain_ids=domain_ids, dataset_id=dataset_id)
    results = []
    for phrase, q in zip(req.phrases, prepare_queries(req.phrases, version), strict=True):
        fused = run_search(db, q, flt, req_ids, version)[:1]
        hits = _hits_to_out(db, fused, {"bindings"}, dataset_id)
        results.append(ResolveItem(phrase=phrase, hit=hits[0] if hits else None))
    took = int((time.perf_counter() - t0) * 1000)
    qid = log_query(
        db,
        "resolve",
        " | ".join(req.phrases),
        req.model_dump(mode="json"),
        {
            "results": [
                {"phrase": r.phrase, "term_id": r.hit.term.id if r.hit else None} for r in results
            ]
        },
        took,
        principal,
    )
    return ResolveResponse(query_id=qid, results=results, took_ms=took)
