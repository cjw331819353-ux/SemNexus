from typing import Any

from pydantic import BaseModel, Field

from semnexus.domain.enums import BindingRole, DatasetKind, FieldLocation, ValueOperator


class FieldIn(BaseModel):
    name: str = Field(min_length=1, max_length=256)
    data_type: str | None = None
    description: str | None = None
    location: FieldLocation = "column"
    json_path: str | None = None
    required: bool = False


class DatasetCreate(BaseModel):
    """手工登記數據集（無法自動同步時使用）；可自動同步的請註冊數據源。"""

    table_name: str = Field(min_length=1, max_length=256, examples=["dws_trade_d"])
    schema_name: str | None = Field(None, examples=["dw"])
    data_source: str | None = Field(None, description="掛到某個數據源下（code）")
    kind: DatasetKind = "table"
    props: dict[str, Any] = Field(default_factory=dict, description="api：method / path / base_url")
    source: str | None = Field(None, description="舊字段：自由文本來源", examples=["hive"])
    description: str | None = None
    domain: str | None = None
    fields: list[FieldIn] = []


class FieldOut(BaseModel):
    id: int
    name: str
    data_type: str | None
    description: str | None
    location: str
    json_path: str | None
    required: bool
    props: dict[str, Any]
    sync_state: str


class DatasetOut(BaseModel):
    id: int
    ref: str  # source:schema.table，全局唯一
    name: str  # schema.table / operationId
    data_source: str | None
    kind: str
    source: str | None
    description: str | None
    domain: str | None
    props: dict[str, Any]
    sync_state: str
    fields: list[FieldOut]


class FieldBindingIn(BaseModel):
    dataset: str = Field(
        description="source:schema.table、schema.table 或 table；API 用 source:operationId"
    )
    field: str
    role: BindingRole
    expression: str | None = Field(None, examples=["SUM(gmv_amt)"])
    filter: str | None = Field(None, examples=["order_status <> 'CANCEL'"])
    is_primary: bool = False


class ValueMappingIn(BaseModel):
    dataset: str
    field: str
    operator: ValueOperator = "eq"
    values: list[Any] = Field(min_length=1)
    display: str | None = None


class BindingTarget(BaseModel):
    """綁定指向的物理位置：表字段或 API 參數 / 響應字段。"""

    dataset: str  # schema.table / operationId
    dataset_ref: str  # source:schema.table
    data_source: str | None
    dataset_kind: str  # table | view | api
    field: str
    location: str  # column | query | path | header | cookie | body | response
    json_path: str | None = None
    data_type: str | None = None
    api: dict[str, Any] | None = None  # {method, path, base_url}


class FieldBindingOut(BindingTarget):
    id: int
    term_id: int
    role: str
    expression: str | None
    filter: str | None
    is_primary: bool


class ValueMappingOut(BindingTarget):
    id: int
    term_id: int
    operator: str
    values: list[Any]
    display: str | None


class TermBindings(BaseModel):
    term_id: int
    field_bindings: list[FieldBindingOut] = []
    value_mappings: list[ValueMappingOut] = []


class BindingLookupIn(BaseModel):
    term_ids: list[int] = Field(min_length=1, max_length=100)
    dataset: str | None = None
