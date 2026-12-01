from collections import defaultdict

from sqlalchemy import select
from sqlalchemy.orm import Session

from semnexus.app.common import Principal, audit, enqueue_term
from semnexus.app.domain_service import get_domain
from semnexus.app.term_service import get_term
from semnexus.domain.errors import Conflict, NotFound
from semnexus.infra.orm import BusinessDomain, Dataset, DatasetField, FieldBinding, ValueMapping
from semnexus.schemas.binding import (
    DatasetCreate,
    DatasetOut,
    FieldBindingIn,
    FieldBindingOut,
    FieldIn,
    FieldOut,
    TermBindings,
    ValueMappingIn,
    ValueMappingOut,
)


# ---------------- 數據集 ----------------
def dataset_out(db: Session, d: Dataset) -> DatasetOut:
    domain = None
    if d.domain_id:
        bd = db.get(BusinessDomain, d.domain_id)
        domain = bd.code if bd else None
    return DatasetOut(
        id=d.id,
        name=d.qualified_name,
        source=d.source,
        description=d.description,
        domain=domain,
        fields=[
            FieldOut(id=f.id, name=f.name, data_type=f.data_type, description=f.description)
            for f in d.fields
        ],
    )


def resolve_dataset(db: Session, ref: str) -> Dataset:
    if ref.isdigit():
        d = db.get(Dataset, int(ref))
    else:
        schema, _, table = ref.rpartition(".")
        stmt = select(Dataset).where(Dataset.table_name == table)
        stmt = stmt.where(Dataset.schema_name == schema) if schema else stmt
        rows = db.scalars(stmt).all()
        if len(rows) > 1:
            raise Conflict(f"數據集名稱不唯一，請使用 schema.table：{ref}")
        d = rows[0] if rows else None
    if not d:
        raise NotFound(f"數據集不存在：{ref}")
    return d


def resolve_field(db: Session, dataset_ref: str, field: str) -> DatasetField:
    d = resolve_dataset(db, dataset_ref)
    f = db.scalar(
        select(DatasetField).where(DatasetField.dataset_id == d.id, DatasetField.name == field)
    )
    if not f:
        raise NotFound(f"字段不存在：{d.qualified_name}.{field}")
    return f


def list_datasets(db: Session) -> list[Dataset]:
    return list(db.scalars(select(Dataset).order_by(Dataset.id)))


def create_dataset(db: Session, data: DatasetCreate, actor: Principal) -> Dataset:
    exists = db.scalar(
        select(Dataset.id).where(
            Dataset.table_name == data.table_name,
            Dataset.schema_name.is_(None)
            if data.schema_name is None
            else Dataset.schema_name == data.schema_name,
        )
    )
    if exists:
        raise Conflict(f"數據集已存在：{data.schema_name or ''}.{data.table_name}")
    d = Dataset(
        source=data.source,
        schema_name=data.schema_name,
        table_name=data.table_name,
        description=data.description,
        domain_id=get_domain(db, data.domain).id if data.domain else None,
    )
    db.add(d)
    db.flush()
    for f in data.fields:
        db.add(DatasetField(dataset_id=d.id, **f.model_dump()))
    db.flush()
    db.refresh(d)
    audit(db, actor, "create", "dataset", d.id, data.model_dump())
    return d


def add_fields(db: Session, dataset_id: int, fields: list[FieldIn], actor: Principal) -> Dataset:
    d = resolve_dataset(db, str(dataset_id))
    existing = {f.name for f in d.fields}
    for f in fields:
        if f.name in existing:
            raise Conflict(f"字段已存在：{f.name}")
        db.add(DatasetField(dataset_id=d.id, **f.model_dump()))
    db.flush()
    db.refresh(d)
    audit(db, actor, "add_fields", "dataset", d.id, {"fields": [f.name for f in fields]})
    return d


# ---------------- 綁定 ----------------
def fb_out(b: FieldBinding) -> FieldBindingOut:
    return FieldBindingOut(
        id=b.id,
        term_id=b.term_id,
        dataset=b.field.dataset.qualified_name,
        field=b.field.name,
        role=b.role,
        expression=b.expression,
        filter=b.filter_expr,
        is_primary=b.is_primary,
    )


def vm_out(v: ValueMapping) -> ValueMappingOut:
    return ValueMappingOut(
        id=v.id,
        term_id=v.term_id,
        dataset=v.field.dataset.qualified_name,
        field=v.field.name,
        operator=v.operator,
        values=v.match_values,
        display=v.display,
    )


def add_field_binding(
    db: Session, term_id: int, data: FieldBindingIn, actor: Principal
) -> FieldBinding:
    t = get_term(db, term_id)
    f = resolve_field(db, data.dataset, data.field)
    b = FieldBinding(
        term_id=t.id,
        field_id=f.id,
        role=data.role,
        expression=data.expression,
        filter_expr=data.filter,
        is_primary=data.is_primary,
    )
    db.add(b)
    db.flush()
    enqueue_term(db, t.id)  # 數據集過濾依賴綁定
    audit(db, actor, "add_field_binding", "term", t.id, data.model_dump())
    return b


def add_value_mapping(
    db: Session, term_id: int, data: ValueMappingIn, actor: Principal
) -> ValueMapping:
    t = get_term(db, term_id)
    f = resolve_field(db, data.dataset, data.field)
    v = ValueMapping(
        term_id=t.id,
        field_id=f.id,
        operator=data.operator,
        match_values=data.values,
        display=data.display,
    )
    db.add(v)
    db.flush()
    enqueue_term(db, t.id)
    audit(db, actor, "add_value_mapping", "term", t.id, data.model_dump(mode="json"))
    return v


def delete_field_binding(db: Session, binding_id: int, actor: Principal) -> None:
    b = db.get(FieldBinding, binding_id)
    if not b:
        raise NotFound(f"字段綁定不存在：{binding_id}")
    enqueue_term(db, b.term_id)
    db.delete(b)
    audit(db, actor, "delete", "field_binding", binding_id)


def delete_value_mapping(db: Session, mapping_id: int, actor: Principal) -> None:
    v = db.get(ValueMapping, mapping_id)
    if not v:
        raise NotFound(f"值映射不存在：{mapping_id}")
    enqueue_term(db, v.term_id)
    db.delete(v)
    audit(db, actor, "delete", "value_mapping", mapping_id)


def load_bindings(
    db: Session, term_ids: list[int], dataset_id: int | None = None
) -> dict[int, TermBindings]:
    out = {tid: TermBindings(term_id=tid) for tid in term_ids}
    if not term_ids:
        return out
    fbs = select(FieldBinding).where(FieldBinding.term_id.in_(term_ids))
    vms = select(ValueMapping).where(ValueMapping.term_id.in_(term_ids))
    if dataset_id is not None:
        fbs = fbs.join(DatasetField, DatasetField.id == FieldBinding.field_id).where(
            DatasetField.dataset_id == dataset_id
        )
        vms = vms.join(DatasetField, DatasetField.id == ValueMapping.field_id).where(
            DatasetField.dataset_id == dataset_id
        )
    grouped_fb: dict[int, list] = defaultdict(list)
    for b in db.scalars(fbs.order_by(FieldBinding.is_primary.desc(), FieldBinding.id)):
        grouped_fb[b.term_id].append(fb_out(b))
    grouped_vm: dict[int, list] = defaultdict(list)
    for v in db.scalars(vms.order_by(ValueMapping.id)):
        grouped_vm[v.term_id].append(vm_out(v))
    for tid in term_ids:
        out[tid].field_bindings = grouped_fb.get(tid, [])
        out[tid].value_mappings = grouped_vm.get(tid, [])
    return out
