import time
from datetime import date, datetime
from zoneinfo import ZoneInfo

from sqlalchemy.orm import Session

from semnexus.app.binding_service import load_bindings, resolve_dataset
from semnexus.app.common import Principal
from semnexus.app.domain_service import domain_ids_for
from semnexus.app.search_service import log_query, run_search, term_brief
from semnexus.config import get_settings
from semnexus.nlp.lexicon import Lexicon
from semnexus.nlp.tokenizer import get_tokenizer
from semnexus.normalize.pipeline import HybridCandidate, NormalizePipeline
from semnexus.retrieval.base import SearchFilter
from semnexus.schemas.search import (
    Alternative,
    NormalizeEntity,
    NormalizeRequest,
    NormalizeResponse,
    TermBrief,
    UnmatchedSpan,
)


def _today() -> date:
    return datetime.now(ZoneInfo(get_settings().timezone)).date()


def normalize(
    db: Session, lex: Lexicon, req: NormalizeRequest, principal: Principal
) -> NormalizeResponse:
    t0 = time.perf_counter()
    s = get_settings()
    domain_ids, req_ids = domain_ids_for(db, [req.domain] if req.domain else None)
    dataset_id = resolve_dataset(db, req.dataset).id if req.dataset else None
    flt = SearchFilter(domain_ids=domain_ids)

    def search_fn(phrase: str) -> list[HybridCandidate]:
        return [
            HybridCandidate(h.term_id, h.score, h.lexical, h.vector_sim)
            for h in run_search(db, lex, phrase, flt, req_ids)[:5]
        ]

    pipeline = NormalizePipeline(
        lex,
        get_tokenizer(),
        search_fn,
        auto_threshold=s.auto_accept_threshold,
        margin=s.auto_accept_margin,
        hybrid_min_score=s.hybrid_min_score,
        vector_min_sim=s.vector_min_sim,
        max_hybrid_spans=s.max_hybrid_spans,
        common_domain_id=lex.domains.get(s.common_domain_code),
    )
    result = pipeline.run(req.text, req_ids, req.today or _today())

    top_ids = [e.candidates[0].term_id for e in result.entities if e.candidates]
    bindings = load_bindings(db, top_ids, dataset_id)

    entities: list[NormalizeEntity] = []
    pieces: list[str] = []
    cursor = 0
    for idx, e in enumerate(result.entities):
        if e.rule is not None:
            term = TermBrief(id=None, code=e.rule.code, name=e.rule.name, type="time_expr")
            ent = NormalizeEntity(
                index=idx,
                span=(e.start, e.end),
                text=e.text,
                method="rule",
                status="accepted",
                confidence=e.confidence,
                term=term,
                resolved=e.rule.resolved,
            )
        else:
            top = e.candidates[0]
            term = term_brief(lex, top.term_id)
            if term is None:
                continue
            tb = bindings.get(top.term_id)
            ent = NormalizeEntity(
                index=idx,
                span=(e.start, e.end),
                text=e.text,
                method=e.method,
                status="accepted" if e.status == "accepted" else "needs_confirmation",
                confidence=e.confidence,
                term=term,
                field_bindings=tb.field_bindings if tb else [],
                value_mappings=tb.value_mappings if tb else [],
                alternatives=[
                    Alternative(term=b, score=c.score)
                    for c in e.candidates[1:4]
                    if (b := term_brief(lex, c.term_id))
                ],
            )
        ent.index = len(entities)
        entities.append(ent)
        pieces.append(req.text[cursor : e.start])
        pieces.append(ent.term.name)
        cursor = e.end
    pieces.append(req.text[cursor:])

    took = int((time.perf_counter() - t0) * 1000)
    resp_log = {
        "entities": [
            {
                "text": x.text,
                "term_id": x.term.id,
                "code": x.term.code,
                "status": x.status,
                "confidence": x.confidence,
            }
            for x in entities
        ],
        "unmatched": [u[2] for u in result.unmatched],
    }
    qid = log_query(
        db, "normalize", req.text, req.model_dump(mode="json"), resp_log, took, principal
    )
    return NormalizeResponse(
        query_id=qid,
        normalized_text="".join(pieces),
        entities=entities,
        needs_confirmation=[x.index for x in entities if x.status == "needs_confirmation"],
        unmatched=[UnmatchedSpan(span=(s_, e_), text=t) for s_, e_, t in result.unmatched],
        took_ms=took,
    )
