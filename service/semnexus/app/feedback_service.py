from sqlalchemy import func, select
from sqlalchemy.orm import Session

from semnexus.app.common import Principal, audit
from semnexus.app.domain_service import get_domain
from semnexus.app.term_service import add_alias, get_term
from semnexus.domain.errors import Conflict, NotFound
from semnexus.infra.orm import AliasSuggestion, BusinessDomain, Feedback, QueryLog
from semnexus.schemas.search import FeedbackIn, FeedbackOut, SuggestionIn, SuggestionOut
from semnexus.schemas.term import AliasIn


def suggestion_out(db: Session, s: AliasSuggestion) -> SuggestionOut:
    domain = db.get(BusinessDomain, s.scope_domain_id).code if s.scope_domain_id else None
    return SuggestionOut(
        id=s.id,
        alias=s.alias_text,
        term_id=s.term_id,
        domain=domain,
        alias_type=s.alias_type,
        reason=s.reason,
        source=s.source,
        status=s.status,
        created_by=s.created_by,
    )


def create_suggestion(db: Session, data: SuggestionIn, actor: Principal) -> AliasSuggestion:
    get_term(db, data.term_id)
    scope = get_domain(db, data.domain).id if data.domain else None
    dup = db.scalar(
        select(AliasSuggestion.id).where(
            AliasSuggestion.alias_text == data.alias,
            AliasSuggestion.term_id == data.term_id,
            AliasSuggestion.status == "pending",
        )
    )
    if dup:
        raise Conflict(f"已有相同的待審建議：#{dup}")
    s = AliasSuggestion(
        alias_text=data.alias,
        term_id=data.term_id,
        scope_domain_id=scope,
        alias_type=data.alias_type,
        reason=data.reason,
        source=data.source,
        created_by=actor.name,
    )
    db.add(s)
    db.flush()
    return s


def list_suggestions(
    db: Session, status: str | None, offset: int, limit: int
) -> list[AliasSuggestion]:
    stmt = select(AliasSuggestion)
    if status:
        stmt = stmt.where(AliasSuggestion.status == status)
    return list(db.scalars(stmt.order_by(AliasSuggestion.id.desc()).offset(offset).limit(limit)))


def review_suggestion(db: Session, sid: int, accept: bool, actor: Principal) -> AliasSuggestion:
    actor.require("reviewer")
    s = db.get(AliasSuggestion, sid)
    if not s:
        raise NotFound(f"建議不存在：{sid}")
    if s.status != "pending":
        raise Conflict(f"建議已處理：{s.status}")
    if accept:
        term = get_term(db, s.term_id)
        scope = db.get(BusinessDomain, s.scope_domain_id).code if s.scope_domain_id else None
        add_alias(
            db,
            term,
            AliasIn(text=s.alias_text, alias_type=s.alias_type, scope_domain=scope),
            actor,
            source=f"suggest:{s.source}",
            force_status="published" if term.status == "published" else "draft",
        )
    s.status = "accepted" if accept else "rejected"
    s.reviewed_by = actor.name
    s.reviewed_at = func.now()
    audit(db, actor, "accept" if accept else "reject", "alias_suggestion", s.id)
    return s


def submit_feedback(db: Session, data: FeedbackIn, actor: Principal) -> FeedbackOut:
    q = db.get(QueryLog, data.query_id)
    if not q:
        raise NotFound(f"query_id 不存在：{data.query_id}")
    fb = Feedback(
        query_id=q.id,
        entity_index=data.entity_index,
        accepted=data.accepted,
        correct_term_id=data.correct_term_id,
        comment=data.comment,
        principal=actor.name,
    )
    db.add(fb)
    db.flush()
    suggestion_id = None
    # 糾正 normalize 結果 → 自動生成「原話 → 正確術語」的別名建議（仍需審核）
    if (
        not data.accepted
        and data.correct_term_id
        and q.kind == "normalize"
        and data.entity_index is not None
    ):
        ents = q.response.get("entities", [])
        if 0 <= data.entity_index < len(ents):
            domain = (q.request or {}).get("domain")
            try:
                s = create_suggestion(
                    db,
                    SuggestionIn(
                        alias=ents[data.entity_index]["text"],
                        term_id=data.correct_term_id,
                        domain=domain,
                        reason=f"feedback on {q.id}",
                        source="feedback",
                    ),
                    actor,
                )
                suggestion_id = s.id
            except Conflict:
                pass
    return FeedbackOut(id=fb.id, suggestion_id=suggestion_id)
