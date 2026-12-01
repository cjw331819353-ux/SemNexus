"""語義歸一化（核心側編排）。

流程（每次請求最多 4 次引擎調用）：
1. 引擎 Extract：規則 + 詞典 + 拼音，得到實體候選與兜底片段；
2. 核心對兜底片段批量 Analyze + Embed，再做 BM25 / 向量召回與融合；
3. 引擎 Rank：合併召回結果、消歧打分；
4. 核心展開綁定、記錄日誌、組裝響應。
"""

import time
from datetime import date, datetime
from zoneinfo import ZoneInfo

from sqlalchemy.orm import Session

from semnexus.app.binding_service import load_bindings, resolve_dataset
from semnexus.app.common import Principal
from semnexus.app.domain_service import domain_ids_for
from semnexus.app.lexicon_service import cached_version
from semnexus.app.search_service import load_briefs, log_query, prepare_queries, run_search
from semnexus.config import get_settings
from semnexus.infra.engine import get_engine
from semnexus.retrieval.base import SearchFilter
from semnexus.schemas.search import (
    Alternative,
    NormalizeEntity,
    NormalizeRequest,
    NormalizeResponse,
    TermBrief,
    UnmatchedSpan,
)
from semnexus_proto.engine.v1 import engine_pb2 as pb


def _today() -> date:
    return datetime.now(ZoneInfo(get_settings().timezone)).date()


def _fallback_hits(
    db: Session, spans: list[pb.Span], flt: SearchFilter, req_ids: set[int], version: int
) -> list[pb.FallbackResult]:
    """對兜底片段做混合召回（不走詞典通道：這些片段已確認不在詞典中）。"""
    if not spans:
        return []
    out = []
    for span, q in zip(spans, prepare_queries([s.normalized for s in spans], version), strict=True):
        fused = run_search(db, q, flt, req_ids, version, use_dict=False)[:5]
        out.append(
            pb.FallbackResult(
                span=span,
                hits=[
                    pb.HybridHit(
                        term_id=h.term_id,
                        score=h.score,
                        lexical=h.lexical,
                        has_vector_sim=h.vector_sim is not None,
                        vector_sim=h.vector_sim or 0.0,
                    )
                    for h in fused
                ],
            )
        )
    return out


def normalize(db: Session, req: NormalizeRequest, principal: Principal) -> NormalizeResponse:
    t0 = time.perf_counter()
    eng = get_engine()
    version = cached_version(db)
    domain_ids, req_ids = domain_ids_for(db, [req.domain] if req.domain else None)
    dataset_id = resolve_dataset(db, req.dataset).id if req.dataset else None
    flt = SearchFilter(domain_ids=domain_ids)

    ex = eng.extract(req.text, (req.today or _today()).isoformat(), version)
    rk = eng.rank(
        ex.entities, _fallback_hits(db, list(ex.fallback), flt, req_ids, version), req_ids, version
    )
    unmatched = sorted([*ex.unmatched, *rk.unmatched], key=lambda s: s.start)

    # 術語摘要：每個實體的首選 + 至多 3 個備選
    cand_ids = [c.term_id for e in rk.entities for c in e.candidates[:4]]
    briefs = load_briefs(db, cand_ids)
    top_ids = [e.candidates[0].term_id for e in rk.entities if e.candidates]
    bindings = load_bindings(db, top_ids, dataset_id)

    entities: list[NormalizeEntity] = []
    pieces: list[str] = []
    cursor = 0
    for e in rk.entities:
        if e.HasField("rule"):
            ent = NormalizeEntity(
                index=len(entities),
                span=(e.start, e.end),
                text=e.text,
                method="rule",
                status="accepted",
                confidence=round(e.confidence, 4),
                term=TermBrief(id=None, code=e.rule.code, name=e.rule.name, type="time_expr"),
                resolved={"start": e.rule.start, "end": e.rule.end, "grain": e.rule.grain},
            )
        else:
            top = e.candidates[0]
            term = briefs.get(top.term_id)
            if term is None:  # 術語在詞典快照之後被廢棄等
                continue
            tb = bindings.get(top.term_id)
            ent = NormalizeEntity(
                index=len(entities),
                span=(e.start, e.end),
                text=e.text,
                method=e.method,
                status="accepted" if e.status == "accepted" else "needs_confirmation",
                confidence=round(e.confidence, 4),
                term=term,
                field_bindings=tb.field_bindings if tb else [],
                value_mappings=tb.value_mappings if tb else [],
                alternatives=[
                    Alternative(term=b, score=round(c.score, 4))
                    for c in e.candidates[1:4]
                    if (b := briefs.get(c.term_id))
                ],
            )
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
        "unmatched": [u.text for u in unmatched],
    }
    qid = log_query(
        db, "normalize", req.text, req.model_dump(mode="json"), resp_log, took, principal
    )
    return NormalizeResponse(
        query_id=qid,
        normalized_text="".join(pieces),
        entities=entities,
        needs_confirmation=[x.index for x in entities if x.status == "needs_confirmation"],
        unmatched=[UnmatchedSpan(span=(u.start, u.end), text=u.text) for u in unmatched],
        took_ms=took,
    )
