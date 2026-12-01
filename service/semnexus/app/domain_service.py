from sqlalchemy import func, or_, select
from sqlalchemy.orm import Session

from semnexus.app.common import Principal, audit, enqueue_term
from semnexus.config import get_settings
from semnexus.domain.errors import Conflict, Invalid, NotFound
from semnexus.infra.orm import BusinessDomain, SubjectArea, Term
from semnexus.schemas.domain import (
    DomainCreate,
    DomainOut,
    DomainUpdate,
    SubjectCreate,
    SubjectNode,
    SubjectUpdate,
)


# ---------------- 業務域 ----------------
def get_domain(db: Session, code: str) -> BusinessDomain:
    d = db.scalar(select(BusinessDomain).where(BusinessDomain.code == code))
    if not d:
        raise NotFound(f"業務域不存在：{code}")
    return d


def list_domains(db: Session, include_subjects: bool = False) -> list[DomainOut]:
    domains = db.scalars(select(BusinessDomain).order_by(BusinessDomain.id)).all()
    out = []
    for d in domains:
        o = DomainOut.model_validate(d)
        if include_subjects:
            o.subjects = subject_tree(db, d)
        out.append(o)
    return out


def create_domain(db: Session, data: DomainCreate, actor: Principal) -> BusinessDomain:
    if db.scalar(select(BusinessDomain.id).where(BusinessDomain.code == data.code)):
        raise Conflict(f"業務域已存在：{data.code}")
    d = BusinessDomain(**data.model_dump())
    db.add(d)
    db.flush()
    audit(db, actor, "create", "business_domain", d.id, data.model_dump())
    return d


def update_domain(db: Session, code: str, data: DomainUpdate, actor: Principal) -> BusinessDomain:
    d = get_domain(db, code)
    for k, v in data.model_dump(exclude_unset=True).items():
        setattr(d, k, v)
    audit(db, actor, "update", "business_domain", d.id, data.model_dump(exclude_unset=True))
    return d


def delete_domain(db: Session, code: str, actor: Principal) -> None:
    d = get_domain(db, code)
    if db.scalar(select(func.count()).select_from(Term).where(Term.domain_id == d.id)):
        raise Conflict("業務域下仍有術語，不能刪除（可改為 inactive）")
    for s in db.scalars(
        select(SubjectArea).where(SubjectArea.domain_id == d.id).order_by(SubjectArea.path.desc())
    ):
        db.delete(s)
        db.flush()  # 無 ORM 父子關係，逐條 flush 保證子節點先刪
    db.delete(d)
    audit(db, actor, "delete", "business_domain", d.id)


def domain_ids_for(db: Session, codes: list[str] | None) -> tuple[list[int] | None, set[int]]:
    """返回 (過濾用域 id 列表〔含公共域〕, 請求域 id 集合)。codes 為空表示不過濾。"""
    if not codes:
        return None, set()
    req = {get_domain(db, c).id for c in codes}
    common = common_domain_id(db)
    ids = set(req) | ({common} if common else set())
    return sorted(ids), req


def common_domain_id(db: Session) -> int | None:
    return db.scalar(
        select(BusinessDomain.id).where(BusinessDomain.code == get_settings().common_domain_code)
    )


# ---------------- 主題域 ----------------
def subject_tree(db: Session, domain: BusinessDomain) -> list[SubjectNode]:
    rows = db.scalars(
        select(SubjectArea)
        .where(SubjectArea.domain_id == domain.id)
        .order_by(SubjectArea.sort_order, SubjectArea.id)
    ).all()
    nodes = {s.id: SubjectNode.model_validate(s) for s in rows}
    roots: list[SubjectNode] = []
    for s in rows:
        node = nodes[s.id]
        if s.parent_id and s.parent_id in nodes:
            nodes[s.parent_id].children.append(node)
        else:
            roots.append(node)
    return roots


def resolve_subject(db: Session, domain: BusinessDomain, ref: str) -> SubjectArea:
    """ref 可以是主題域 code，也可以是完整 path（如 ecommerce.trade.order）。"""
    s = db.scalar(
        select(SubjectArea).where(
            SubjectArea.domain_id == domain.id,
            or_(SubjectArea.code == ref, SubjectArea.path == ref),
        )
    )
    if not s:
        raise NotFound(f"主題域不存在：{domain.code}/{ref}")
    return s


def get_subject(db: Session, sid: int) -> SubjectArea:
    s = db.get(SubjectArea, sid)
    if not s:
        raise NotFound(f"主題域不存在：{sid}")
    return s


def create_subject(
    db: Session, domain_code: str, data: SubjectCreate, actor: Principal
) -> SubjectArea:
    d = get_domain(db, domain_code)
    if db.scalar(
        select(SubjectArea.id).where(SubjectArea.domain_id == d.id, SubjectArea.code == data.code)
    ):
        raise Conflict(f"主題域 code 已存在：{data.code}")
    parent = resolve_subject(db, d, data.parent_code) if data.parent_code else None
    path = f"{parent.path if parent else d.code}.{data.code}"
    s = SubjectArea(
        domain_id=d.id,
        parent_id=parent.id if parent else None,
        code=data.code,
        name=data.name,
        path=path,
        description=data.description,
        sort_order=data.sort_order,
    )
    db.add(s)
    db.flush()
    audit(db, actor, "create", "subject_area", s.id, data.model_dump())
    return s


def _subtree(db: Session, s: SubjectArea) -> list[SubjectArea]:
    return list(
        db.scalars(
            select(SubjectArea).where(
                SubjectArea.domain_id == s.domain_id,
                or_(
                    SubjectArea.path == s.path,
                    SubjectArea.path.startswith(s.path + ".", autoescape=True),
                ),
            )
        )
    )


def update_subject(db: Session, sid: int, data: SubjectUpdate, actor: Principal) -> SubjectArea:
    s = get_subject(db, sid)
    changes = data.model_dump(exclude_unset=True)
    parent_code = changes.pop("parent_code", None)
    for k, v in changes.items():
        setattr(s, k, v)
    if "parent_code" in data.model_fields_set:
        subtree = _subtree(db, s)
        if parent_code:
            parent = resolve_subject(db, s.domain, parent_code)
            if parent.id in {x.id for x in subtree}:
                raise Invalid("不能把主題域移動到自己的子樹下")
            new_path = f"{parent.path}.{s.code}"
            s.parent_id = parent.id
        else:
            new_path = f"{s.domain.code}.{s.code}"
            s.parent_id = None
        old_path = s.path
        if new_path != old_path:
            ids = [x.id for x in subtree]
            for x in subtree:
                x.path = new_path + x.path[len(old_path) :]
            # 主題路徑冗餘在檢索文檔中，需要重建
            for tid in db.scalars(select(Term.id).where(Term.subject_id.in_(ids))):
                enqueue_term(db, tid)
    audit(db, actor, "update", "subject_area", s.id, data.model_dump(exclude_unset=True))
    return s


def delete_subject(db: Session, sid: int, actor: Principal) -> None:
    s = get_subject(db, sid)
    ids = [x.id for x in _subtree(db, s)]
    if db.scalar(select(func.count()).select_from(Term).where(Term.subject_id.in_(ids))):
        raise Conflict("主題域（含子主題）下仍有術語，不能刪除")
    for x in sorted(_subtree(db, s), key=lambda x: -len(x.path)):
        db.delete(x)
        db.flush()
    audit(db, actor, "delete", "subject_area", sid)
