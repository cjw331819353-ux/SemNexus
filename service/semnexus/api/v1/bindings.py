from fastapi import APIRouter, Depends, Query, status
from sqlalchemy.orm import Session

from semnexus.api.deps import commit, get_db, require
from semnexus.app import binding_service as svc
from semnexus.app.common import Principal
from semnexus.schemas.binding import (
    BindingLookupIn,
    DatasetCreate,
    DatasetOut,
    FieldBindingIn,
    FieldBindingOut,
    FieldIn,
    TermBindings,
    ValueMappingIn,
    ValueMappingOut,
)

router = APIRouter(tags=["數據集 / 綁定"])


@router.get("/datasets", response_model=list[DatasetOut])
def list_datasets(
    source: str | None = Query(None, description="按數據源 code 過濾"),
    kind: str | None = Query(None, description="table / view / api"),
    db: Session = Depends(get_db),
    _: Principal = Depends(require("reader")),
):
    return [svc.dataset_out(db, d) for d in svc.list_datasets(db, source, kind)]


@router.post("/datasets", response_model=DatasetOut, status_code=status.HTTP_201_CREATED)
def create_dataset(
    data: DatasetCreate, db: Session = Depends(get_db), p: Principal = Depends(require("writer"))
):
    d = svc.create_dataset(db, data, p)
    commit(db)
    return svc.dataset_out(db, d)


@router.get("/datasets/{ref}", response_model=DatasetOut)
def get_dataset(
    ref: str,
    include_missing: bool = Query(True, description="是否包含已在源中消失的字段"),
    db: Session = Depends(get_db),
    _: Principal = Depends(require("reader")),
):
    """ref：id、source:schema.table、schema.table、table，API 用 source:operationId。"""
    return svc.dataset_out(db, svc.resolve_dataset(db, ref), include_missing)


@router.post("/datasets/{dataset_id:int}/fields", response_model=DatasetOut)
def add_fields(
    dataset_id: int,
    fields: list[FieldIn],
    db: Session = Depends(get_db),
    p: Principal = Depends(require("writer")),
):
    d = svc.add_fields(db, dataset_id, fields, p)
    commit(db)
    return svc.dataset_out(db, d)


@router.get("/terms/{term_id:int}/field-bindings", response_model=list[FieldBindingOut])
def list_field_bindings(
    term_id: int, db: Session = Depends(get_db), _: Principal = Depends(require("reader"))
):
    return svc.load_bindings(db, [term_id], include_stale=True)[term_id].field_bindings


@router.post(
    "/terms/{term_id:int}/field-bindings",
    response_model=FieldBindingOut,
    status_code=status.HTTP_201_CREATED,
)
def add_field_binding(
    term_id: int,
    data: FieldBindingIn,
    db: Session = Depends(get_db),
    p: Principal = Depends(require("writer")),
):
    b = svc.add_field_binding(db, term_id, data, p)
    commit(db)
    return svc.fb_out(b)


@router.delete("/field-bindings/{binding_id:int}", status_code=status.HTTP_204_NO_CONTENT)
def delete_field_binding(
    binding_id: int, db: Session = Depends(get_db), p: Principal = Depends(require("writer"))
):
    svc.delete_field_binding(db, binding_id, p)
    commit(db)


@router.get("/terms/{term_id:int}/value-mappings", response_model=list[ValueMappingOut])
def list_value_mappings(
    term_id: int, db: Session = Depends(get_db), _: Principal = Depends(require("reader"))
):
    return svc.load_bindings(db, [term_id], include_stale=True)[term_id].value_mappings


@router.post(
    "/terms/{term_id:int}/value-mappings",
    response_model=ValueMappingOut,
    status_code=status.HTTP_201_CREATED,
)
def add_value_mapping(
    term_id: int,
    data: ValueMappingIn,
    db: Session = Depends(get_db),
    p: Principal = Depends(require("writer")),
):
    v = svc.add_value_mapping(db, term_id, data, p)
    commit(db)
    return svc.vm_out(v)


@router.delete("/value-mappings/{mapping_id:int}", status_code=status.HTTP_204_NO_CONTENT)
def delete_value_mapping(
    mapping_id: int, db: Session = Depends(get_db), p: Principal = Depends(require("writer"))
):
    svc.delete_value_mapping(db, mapping_id, p)
    commit(db)


@router.post("/bindings/lookup", response_model=list[TermBindings])
def lookup(
    data: BindingLookupIn, db: Session = Depends(get_db), _: Principal = Depends(require("reader"))
):
    """批量取術語綁定（NL2SQL 專用），可按數據集過濾。"""
    ds = svc.resolve_dataset(db, data.dataset).id if data.dataset else None
    return list(svc.load_bindings(db, data.term_ids, ds).values())
