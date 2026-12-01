"""映射清單導入：把「術語 → 表字段 / API 字段」的映射以聲明式 YAML / JSON 批量加載。

- 冪等：字段綁定按 (術語, 字段, role)、值映射按 (術語, 字段) 匹配，已存在則更新，內容相同則跳過；
- 原子：任何一條出錯，整批不落庫；dry_run 只返回執行計劃；
- 清單可放在 Git 中做評審，配合 CI 調用 dry_run 校驗。
"""

from sqlalchemy import select
from sqlalchemy.orm import Session

from semnexus.app.binding_service import check_binding_target, resolve_field
from semnexus.app.common import Principal, audit, enqueue_term
from semnexus.app.domain_service import get_domain
from semnexus.domain.errors import AppError, Invalid, NotFound
from semnexus.infra.orm import FieldBinding, Term, ValueMapping
from semnexus.schemas.datasource import (
    BindingManifest,
    ManifestBinding,
    ManifestImportOut,
    ManifestItemResult,
)


def resolve_term_ref(db: Session, ref: str) -> Term:
    if ref.isdigit():
        t = db.get(Term, int(ref))
    else:
        domain, _, code = ref.partition("/")
        if not code:
            raise Invalid(f"術語引用格式應為 domain/code：{ref}")
        d = get_domain(db, domain)
        t = db.scalar(select(Term).where(Term.domain_id == d.id, Term.code == code))
    if not t:
        raise NotFound(f"術語不存在：{ref}")
    return t


def _apply_one(db: Session, item: ManifestBinding) -> tuple[str, int]:
    """返回 (action, term_id)。"""
    term = resolve_term_ref(db, item.term)
    f = resolve_field(db, item.dataset_ref, item.field)
    check_binding_target(f, item.role)
    if item.role is not None:
        b = db.scalar(
            select(FieldBinding).where(
                FieldBinding.term_id == term.id,
                FieldBinding.field_id == f.id,
                FieldBinding.role == item.role,
            )
        )
        new = {
            "expression": item.expression,
            "filter_expr": item.filter,
            "is_primary": item.is_primary,
        }
        if b is None:
            db.add(FieldBinding(term_id=term.id, field_id=f.id, role=item.role, **new))
            return "create", term.id
        model = b
    else:
        v = db.scalar(
            select(ValueMapping).where(
                ValueMapping.term_id == term.id, ValueMapping.field_id == f.id
            )
        )
        new = {"operator": item.operator, "match_values": item.values, "display": item.display}
        if v is None:
            db.add(ValueMapping(term_id=term.id, field_id=f.id, **new))
            return "create", term.id
        model = v
    if all(getattr(model, k) == val for k, val in new.items()):
        return "unchanged", term.id
    for k, val in new.items():
        setattr(model, k, val)
    return "update", term.id


def import_manifest(
    db: Session, manifest: BindingManifest, actor: Principal, dry_run: bool = False
) -> ManifestImportOut:
    items: list[ManifestItemResult] = []
    touched: set[int] = set()
    nested = db.begin_nested()
    for i, it in enumerate(manifest.bindings):
        kind = "field_binding" if it.role is not None else "value_mapping"
        base = {"index": i, "term": it.term, "target": f"{it.dataset_ref}.{it.field}", "kind": kind}
        sp = db.begin_nested()  # 單條失敗不影響後續條目的校驗
        try:
            action, tid = _apply_one(db, it)
            db.flush()
            sp.commit()
            items.append(ManifestItemResult(**base, action=action))
            if action != "unchanged":
                touched.add(tid)
        except AppError as e:
            sp.rollback()
            items.append(ManifestItemResult(**base, action="error", error=e.detail))
    errors = sum(1 for x in items if x.action == "error")
    applied = not dry_run and errors == 0
    if applied:
        for tid in touched:
            enqueue_term(db, tid)
        nested.commit()
        audit(
            db,
            actor,
            "import_manifest",
            "binding",
            None,
            {"items": len(items), "changed_terms": sorted(touched)},
        )
    else:
        nested.rollback()
    return ManifestImportOut(
        applied=applied,
        dry_run=dry_run,
        created=sum(1 for x in items if x.action == "create"),
        updated=sum(1 for x in items if x.action == "update"),
        unchanged=sum(1 for x in items if x.action == "unchanged"),
        errors=errors,
        items=items,
    )
