import time
import uuid
from typing import Any

from sqlalchemy import select
from sqlalchemy.orm import Session

from semnexus.app.binding_service import load_bindings, resolve_dataset
from semnexus.app.common import Principal
from semnexus.app.domain_service import domain_ids_for
from semnexus.config import get_settings
from semnexus.infra.orm import AliasBinding, QueryLog, Term
from semnexus.nlp.embedding import embed_query
from semnexus.nlp.lexicon import Lexicon
from semnexus.nlp.text import normalize_text
from semnexus.nlp.tokenizer import get_tokenizer
from semnexus.retrieval.base import FusedHit, PreparedQuery, SearchFilter
from semnexus.retrieval.dict_retriever import DictRetriever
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


def prepare_query(text: str) -> PreparedQuery:
    norm = normalize_text(text.strip())
    return PreparedQuery(
        raw=text, norm=norm, tokens=get_tokenizer().search_tokens(norm), embedding=embed_query(norm)
    )


def build_searcher(lex: Lexicon) -> HybridSearcher:
    s = get_settings()
    return HybridSearcher(
        retrievers=[
            DictRetriever(lex),
            PgBM25Retriever(),
            PgVectorRetriever(s.vector_iterative_scan),
        ],
        weights={"dict": s.weight_dict, "bm25": s.weight_bm25, "vector": s.weight_vector},
        rrf_k=s.rrf_k,
        per_channel_k=s.per_channel_k,
    )


def domain_boost_fn(lex: Lexicon, req_domain_ids: set[int]):
    common = lex.domains.get(get_settings().common_domain_code)
    boost = get_settings().common_domain_boost

    def fn(term_id: int) -> float:
        meta = lex.terms.get(term_id)
        if not req_domain_ids or meta is None:
            return 1.0
        return boost if meta.domain_id == common and common not in req_domain_ids else 1.0

    return fn


def term_brief(lex: Lexicon, term_id: int) -> TermBrief | None:
    m = lex.terms.get(term_id)
    if not m:
        return None
    return TermBrief(
        id=m.id,
        code=m.code,
        name=m.name,
        type=m.term_type,
        domain=m.domain_code,
        subject=m.subject_path,
        definition=m.definition,
    )


def term_brief_db(db: Session, term_id: int) -> TermBrief | None:
    t = db.get(Term, term_id)
    if not t:
        return None
    return TermBrief(
        id=t.id,
        code=t.code,
        name=t.name,
        type=t.term_type,
        domain=t.domain.code,
        subject=t.subject.path if t.subject else None,
        definition=t.definition,
    )


def log_query(
    db: Session,
    kind: str,
    query: str,
    request: dict[str, Any],
    response: dict[str, Any],
    took_ms: int,
    principal: Principal,
) -> uuid.UUID:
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
    db: Session, lex: Lexicon, fused: list[FusedHit], include: set[str], dataset_id: int | None
) -> list[SearchHit]:
    term_ids = [h.term_id for h in fused]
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
        brief = term_brief(lex, h.term_id) or term_brief_db(db, h.term_id)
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
    lex: Lexicon,
    query: str,
    flt: SearchFilter,
    req_domain_ids: set[int],
    rerank: bool = False,
) -> list[FusedHit]:
    fused = build_searcher(lex).search(
        db, prepare_query(query), flt, domain_boost_fn(lex, req_domain_ids), rerank
    )
    if flt.dataset_id is not None:
        # 詞典通道在內存中，無法按數據集過濾，這裡統一後過濾
        allowed = set(load_bindings_term_ids(db, [h.term_id for h in fused], flt.dataset_id))
        fused = [h for h in fused if h.term_id in allowed]
    return fused


def load_bindings_term_ids(db: Session, term_ids: list[int], dataset_id: int) -> list[int]:
    b = load_bindings(db, term_ids, dataset_id)
    return [tid for tid, tb in b.items() if tb.field_bindings or tb.value_mappings]


def search(db: Session, lex: Lexicon, req: SearchRequest, principal: Principal) -> SearchResponse:
    t0 = time.perf_counter()
    domain_ids, req_ids = domain_ids_for(db, req.domains)
    dataset_id = resolve_dataset(db, req.dataset).id if req.dataset else None
    flt = SearchFilter(
        domain_ids=domain_ids,
        subject_path=req.subject,
        term_types=list(req.term_types) if req.term_types else None,
        dataset_id=dataset_id,
    )
    fused = run_search(db, lex, req.query, flt, req_ids, req.rerank)[: req.top_k]
    hits = _hits_to_out(db, lex, fused, set(req.include), dataset_id)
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


def resolve(
    db: Session, lex: Lexicon, req: ResolveRequest, principal: Principal
) -> ResolveResponse:
    t0 = time.perf_counter()
    domain_ids, req_ids = domain_ids_for(db, [req.domain] if req.domain else None)
    dataset_id = resolve_dataset(db, req.dataset).id if req.dataset else None
    flt = SearchFilter(domain_ids=domain_ids, dataset_id=dataset_id)
    results = []
    for phrase in req.phrases:
        fused = run_search(db, lex, phrase, flt, req_ids)[:1]
        hits = _hits_to_out(db, lex, fused, {"bindings"}, dataset_id)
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
