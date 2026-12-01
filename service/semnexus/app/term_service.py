from sqlalchemy import func, select
from sqlalchemy.orm import Session

from semnexus.app.common import Principal, audit, enqueue_term
from semnexus.app.domain_service import get_domain, resolve_subject
from semnexus.domain.errors import Conflict, Invalid, NotFound
from semnexus.domain.lifecycle import next_status, required_role
from semnexus.infra.engine import get_engine
from semnexus.infra.orm import Alias, AliasBinding, BusinessDomain, Term
from semnexus.schemas.term import (
    AliasBindingOut,
    AliasIn,
    TermCreate,
    TermOut,
    TermUpdate,
)


def term_out(t: Term) -> TermOut:
    return TermOut(
        id=t.id,
        domain=t.domain.code,
        subject=t.subject.path if t.subject else None,
        code=t.code,
        name=t.name,
        name_en=t.name_en,
        term_type=t.term_type,
        definition=t.definition,
        formula=t.formula,
        owner=t.owner,
        status=t.status,
        version=t.version,
        replaced_by=t.replaced_by,
        extra=t.extra or {},
    )


def binding_out(b: AliasBinding) -> AliasBindingOut:
    return AliasBindingOut(
        id=b.id,
        term_id=b.term_id,
        text=b.alias.text,
        alias_type=b.alias_type,
        scope_domain=b.scope_domain.code if b.scope_domain else None,
        scope_subject=b.scope_subject.path if b.scope_subject else None,
        weight=b.weight,
        source=b.source,
        status=b.status,
    )


def get_term(db: Session, term_id: int) -> Term:
    t = db.get(Term, term_id)
    if not t:
        raise NotFound(f"術語不存在：{term_id}")
    return t


def list_terms(
    db: Session,
    *,
    domain: str | None = None,
    subject: str | None = None,
    term_type: str | None = None,
    status: str | None = None,
    code: str | None = None,
    q: str | None = None,
    offset: int = 0,
    limit: int = 20,
) -> tuple[list[Term], int]:
    stmt = select(Term)
    if domain:
        d = get_domain(db, domain)
        stmt = stmt.where(Term.domain_id == d.id)
        if subject:
            stmt = stmt.where(Term.subject_id == resolve_subject(db, d, subject).id)
    if term_type:
        stmt = stmt.where(Term.term_type == term_type)
    if status:
        stmt = stmt.where(Term.status == status)
    if code:
        stmt = stmt.where(Term.code == code)
    if q:
        stmt = stmt.where(Term.name.ilike(f"%{q}%"))
    total = db.scalar(select(func.count()).select_from(stmt.subquery())) or 0
    items = db.scalars(stmt.order_by(Term.id).offset(offset).limit(limit)).unique().all()
    return list(items), total


def create_term(db: Session, data: TermCreate, actor: Principal) -> Term:
    d = get_domain(db, data.domain)
    if db.scalar(select(Term.id).where(Term.domain_id == d.id, Term.code == data.code)):
        raise Conflict(f"術語 code 已存在：{data.domain}/{data.code}")
    subject = resolve_subject(db, d, data.subject) if data.subject else None
    t = Term(
        domain_id=d.id,
        subject_id=subject.id if subject else None,
        code=data.code,
        name=data.name,
        name_en=data.name_en,
        term_type=data.term_type,
        definition=data.definition,
        formula=data.formula,
        owner=data.owner,
        extra=data.extra,
        status="draft",
        created_by=actor.name,
        updated_by=actor.name,
    )
    db.add(t)
    db.flush()
    for a in data.aliases:
        add_alias(db, t, a, actor)
    audit(db, actor, "create", "term", t.id, data.model_dump(mode="json"))
    return t


def update_term(db: Session, term_id: int, data: TermUpdate, actor: Principal) -> Term:
    t = get_term(db, term_id)
    if t.status == "deprecated":
        raise Conflict("已廢棄術語不能修改")
    changes = data.model_dump(exclude_unset=True)
    if "subject" in changes:
        ref = changes.pop("subject")
        # 賦值關係對象而不是外鍵 id：只改 subject_id 時已加載的 t.subject 不會刷新，響應會返回舊值
        t.subject = resolve_subject(db, t.domain, ref) if ref else None
    for k, v in changes.items():
        setattr(t, k, v)
    t.updated_by = actor.name
    if t.status == "published":
        # TODO(P1)：已發布術語修改走「新版本 + 重新審核」，當前版本保持在線
        t.version += 1
    enqueue_term(db, t.id)
    audit(db, actor, "update", "term", t.id, data.model_dump(mode="json", exclude_unset=True))
    return t


def transition(
    db: Session, term_id: int, action: str, actor: Principal, replaced_by: int | None = None
) -> Term:
    t = get_term(db, term_id)
    actor.require(required_role(action))
    t.status = next_status(t.status, action)
    t.updated_by = actor.name
    if action == "approve":
        # 術語發布時一併發布其草稿別名
        for b in db.scalars(
            select(AliasBinding).where(AliasBinding.term_id == t.id, AliasBinding.status == "draft")
        ):
            b.status = "published"
    if action == "deprecate" and replaced_by:
        if replaced_by == t.id:
            raise Invalid("replaced_by 不能指向自己")
        get_term(db, replaced_by)
        t.replaced_by = replaced_by
    enqueue_term(db, t.id)
    audit(db, actor, action, "term", t.id, {"replaced_by": replaced_by} if replaced_by else None)
    return t


# ---------------- 別名 ----------------
def get_or_create_alias(db: Session, text: str) -> Alias:
    """按歸一化文本去重：已存在則複用，否則新建（同時保存拼音，供同音容錯）。"""
    # 歸一化與拼音由引擎計算；不需要詞典（lexicon_version=-1），寫路徑不依賴詞典可用
    (analysis,) = get_engine().analyze([text.strip()], -1, with_pinyin=True)
    norm = analysis.normalized
    existing = db.scalar(select(Alias).where(Alias.text_norm == norm))
    if existing:
        return existing
    alias = Alias(text=text.strip(), text_norm=norm, pinyin=analysis.pinyin or None)
    db.add(alias)
    db.flush()
    return alias


def add_alias(
    db: Session,
    term: Term,
    data: AliasIn,
    actor: Principal,
    source: str = "manual",
    force_status: str | None = None,
) -> AliasBinding:
    scope_domain: BusinessDomain | None = (
        get_domain(db, data.scope_domain) if data.scope_domain else None
    )
    scope_subject = None
    if data.scope_subject:
        scope_subject = resolve_subject(db, scope_domain or term.domain, data.scope_subject)
    alias = get_or_create_alias(db, data.text)
    exists = db.scalar(
        select(AliasBinding.id).where(
            AliasBinding.alias_id == alias.id,
            AliasBinding.term_id == term.id,
            AliasBinding.scope_domain_id.is_(None)
            if scope_domain is None
            else AliasBinding.scope_domain_id == scope_domain.id,
            AliasBinding.scope_subject_id.is_(None)
            if scope_subject is None
            else AliasBinding.scope_subject_id == scope_subject.id,
        )
    )
    if exists:
        raise Conflict(f"別名綁定已存在：{data.text} → {term.code}")
    # 已發布術語：審核員直接生效，其他人進草稿待審
    status = force_status or (
        "published" if term.status == "published" and actor.has("reviewer") else "draft"
    )
    b = AliasBinding(
        alias_id=alias.id,
        term_id=term.id,
        alias_type=data.alias_type,
        scope_domain_id=scope_domain.id if scope_domain else None,
        scope_subject_id=scope_subject.id if scope_subject else None,
        weight=data.weight,
        source=source,
        status=status,
    )
    db.add(b)
    db.flush()
    enqueue_term(db, term.id)
    audit(db, actor, "add_alias", "term", term.id, data.model_dump())
    return b


def list_aliases(db: Session, term_id: int) -> list[AliasBinding]:
    get_term(db, term_id)
    return list(
        db.scalars(
            select(AliasBinding).where(AliasBinding.term_id == term_id).order_by(AliasBinding.id)
        )
    )


def get_binding(db: Session, binding_id: int) -> AliasBinding:
    b = db.get(AliasBinding, binding_id)
    if not b:
        raise NotFound(f"別名綁定不存在：{binding_id}")
    return b


def approve_binding(db: Session, binding_id: int, actor: Principal) -> AliasBinding:
    actor.require("reviewer")
    b = get_binding(db, binding_id)
    b.status = "published"
    enqueue_term(db, b.term_id)
    audit(db, actor, "approve_alias", "alias_binding", b.id)
    return b


def delete_binding(db: Session, binding_id: int, actor: Principal) -> None:
    b = get_binding(db, binding_id)
    enqueue_term(db, b.term_id)
    db.delete(b)
    audit(db, actor, "delete_alias", "alias_binding", binding_id)
