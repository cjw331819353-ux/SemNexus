from collections import defaultdict

from sqlalchemy import select
from sqlalchemy.orm import Session

from semnexus.app.common import Principal, audit, enqueue_term
from semnexus.app.domain_service import get_domain
from semnexus.app.term_service import get_term
from semnexus.domain.enums import PARAM_LOCATIONS
from semnexus.domain.errors import Conflict, Invalid, NotFound
from semnexus.infra.orm import (
    BusinessDomain,
    Dataset,
    DatasetField,
    DataSource,
    FieldBinding,
    ValueMapping,
)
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
def field_out(f: DatasetField) -> FieldOut:
    return FieldOut(
        id=f.id,
        name=f.name,
        data_type=f.data_type,
        description=f.description,
        location=f.location,
        json_path=f.json_path,
        required=f.required,
        props=f.props or {},
        sync_state=f.sync_state,
    )


def dataset_out(db: Session, d: Dataset, include_missing: bool = True) -> DatasetOut:
    domain = None
    if d.domain_id:
        bd = db.get(BusinessDomain, d.domain_id)
        domain = bd.code if bd else None
    fields = [f for f in d.fields if include_missing or f.sync_state == "active"]
    return DatasetOut(
        id=d.id,
        ref=d.ref,
        name=d.qualified_name,
        data_source=d.data_source.code if d.data_source else None,
        kind=d.kind,
        source=d.source,
        description=d.description,
        domain=domain,
        props=d.props or {},
        sync_state=d.sync_state,
        fields=[field_out(f) for f in fields],
    )


def get_source(db: Session, code: str) -> DataSource:
    s = db.scalar(select(DataSource).where(DataSource.code == code))
    if not s:
        raise NotFound(f"數據源不存在：{code}")
    return s


def resolve_dataset(db: Session, ref: str) -> Dataset:
    """ref：數字 id、source:schema.table、source:table、schema.table、table。"""
    if ref.isdigit():
        d = db.get(Dataset, int(ref))
        if not d:
            raise NotFound(f"數據集不存在：{ref}")
        return d
    source_code, sep, name = ref.partition(":")
    if not sep:
        source_code, name = "", ref
    stmt = select(Dataset)
    if source_code:
        stmt = stmt.where(Dataset.data_source_id == get_source(db, source_code).id)
    # 先按 schema.table 拆；API operationId 不含點，table_name 直接匹配
    schema, _, table = name.rpartition(".")
    cond = [Dataset.table_name == table] + ([Dataset.schema_name == schema] if schema else [])
    cands = list(db.scalars(stmt.where(*cond)).unique())
    if not cands and schema:  # 表名本身含點的情況
        cands = list(db.scalars(stmt.where(Dataset.table_name == name)).unique())
    if len(cands) > 1:
        refs = "、".join(sorted(d.ref for d in cands))
        raise Conflict(f"數據集引用不唯一：{ref}，請使用 source:schema.table（候選：{refs}）")
    if not cands:
        raise NotFound(f"數據集不存在：{ref}")
    return cands[0]


def resolve_field(db: Session, dataset_ref: str, field: str) -> DatasetField:
    d = resolve_dataset(db, dataset_ref)
    f = db.scalar(
        select(DatasetField).where(DatasetField.dataset_id == d.id, DatasetField.name == field)
    )
    if not f:
        hint = "；API 字段名形如 query.xxx / response.data.xxx" if d.kind == "api" else ""
        raise NotFound(f"字段不存在：{d.ref}.{field}{hint}")
    return f


def list_datasets(db: Session, source: str | None = None, kind: str | None = None) -> list[Dataset]:
    stmt = select(Dataset)
    if source:
        stmt = stmt.where(Dataset.data_source_id == get_source(db, source).id)
    if kind:
        stmt = stmt.where(Dataset.kind == kind)
    return list(db.scalars(stmt.order_by(Dataset.id)).unique())


def create_dataset(db: Session, data: DatasetCreate, actor: Principal) -> Dataset:
    src = get_source(db, data.data_source) if data.data_source else None
    exists = db.scalar(
        select(Dataset.id).where(
            Dataset.data_source_id.is_(None) if src is None else Dataset.data_source_id == src.id,
            Dataset.table_name == data.table_name,
            Dataset.schema_name.is_(None)
            if data.schema_name is None
            else Dataset.schema_name == data.schema_name,
        )
    )
    if exists:
        raise Conflict(f"數據集已存在：{data.schema_name or ''}.{data.table_name}")
    if data.kind == "api" and not {"method", "path"} <= set(data.props):
        raise Invalid("api 數據集需要 props.method 與 props.path")
    d = Dataset(
        data_source_id=src.id if src else None,
        source=data.source,
        schema_name=data.schema_name,
        table_name=data.table_name,
        kind=data.kind,
        props=data.props,
        description=data.description,
        domain_id=get_domain(db, data.domain).id if data.domain else None,
    )
    db.add(d)
    db.flush()
    for i, f in enumerate(data.fields):
        db.add(DatasetField(dataset_id=d.id, ordinal=i, **f.model_dump()))
    db.flush()
    db.refresh(d)
    audit(db, actor, "create", "dataset", d.id, data.model_dump(mode="json"))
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
def _target(f: DatasetField) -> dict:
    d = f.dataset
    api = None
    if d.kind == "api":
        api = {k: d.props.get(k) for k in ("method", "path", "base_url") if d.props.get(k)}
    return {
        "dataset": d.qualified_name,
        "dataset_ref": d.ref,
        "data_source": d.data_source.code if d.data_source else None,
        "dataset_kind": d.kind,
        "field": f.name,
        "location": f.location,
        "json_path": f.json_path,
        "data_type": f.data_type,
        "api": api,
    }


def fb_out(b: FieldBinding) -> FieldBindingOut:
    return FieldBindingOut(
        id=b.id,
        term_id=b.term_id,
        role=b.role,
        expression=b.expression,
        filter=b.filter_expr,
        is_primary=b.is_primary,
        **_target(b.field),
    )


def vm_out(v: ValueMapping) -> ValueMappingOut:
    return ValueMappingOut(
        id=v.id,
        term_id=v.term_id,
        operator=v.operator,
        values=v.match_values,
        display=v.display,
        **_target(v.field),
    )


def check_binding_target(f: DatasetField, role: str | None) -> None:
    """綁定合法性：不能綁到已失效字段；API 的指標 / 維度必須是響應字段，過濾條件必須是請求參數。"""
    if not f.active:
        raise Invalid(f"字段已在數據源中消失（sync_state=missing）：{f.dataset.ref}.{f.name}")
    if f.dataset.kind != "api" or role is None:
        return
    if role in ("metric", "dimension") and f.location != "response":
        raise Invalid(f"API 的 {role} 綁定必須指向響應字段（response.*），當前是 {f.location}")
    if role == "filter" and f.location not in PARAM_LOCATIONS:
        raise Invalid(
            f"API 的 filter 綁定必須指向請求參數（query/path/header/body），當前是 {f.location}"
        )


def add_field_binding(
    db: Session, term_id: int, data: FieldBindingIn, actor: Principal
) -> FieldBinding:
    t = get_term(db, term_id)
    f = resolve_field(db, data.dataset, data.field)
    check_binding_target(f, data.role)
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
    check_binding_target(f, None)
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
    db: Session, term_ids: list[int], dataset_id: int | None = None, include_stale: bool = False
) -> dict[int, TermBindings]:
    """取術語綁定。默認排除指向已失效字段 / 數據集的綁定，避免下游用到不存在的列或接口。"""
    out = {tid: TermBindings(term_id=tid) for tid in term_ids}
    if not term_ids:
        return out

    def scoped(stmt, field_col):
        stmt = stmt.join(DatasetField, DatasetField.id == field_col).join(
            Dataset, Dataset.id == DatasetField.dataset_id
        )
        if not include_stale:
            stmt = stmt.where(DatasetField.sync_state == "active", Dataset.sync_state == "active")
        if dataset_id is not None:
            stmt = stmt.where(Dataset.id == dataset_id)
        return stmt

    fbs = scoped(
        select(FieldBinding).where(FieldBinding.term_id.in_(term_ids)), FieldBinding.field_id
    )
    vms = scoped(
        select(ValueMapping).where(ValueMapping.term_id.in_(term_ids)), ValueMapping.field_id
    )
    grouped_fb: dict[int, list] = defaultdict(list)
    for b in db.scalars(fbs.order_by(FieldBinding.is_primary.desc(), FieldBinding.id)).unique():
        grouped_fb[b.term_id].append(fb_out(b))
    grouped_vm: dict[int, list] = defaultdict(list)
    for v in db.scalars(vms.order_by(ValueMapping.id)).unique():
        grouped_vm[v.term_id].append(vm_out(v))
    for tid in term_ids:
        out[tid].field_bindings = grouped_fb.get(tid, [])
        out[tid].value_mappings = grouped_vm.get(tid, [])
    return out
