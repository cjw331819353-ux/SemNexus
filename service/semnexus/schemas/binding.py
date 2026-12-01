from typing import Any

from pydantic import BaseModel, Field

from semnexus.domain.enums import BindingRole, ValueOperator


class FieldIn(BaseModel):
    name: str = Field(min_length=1, max_length=256)
    data_type: str | None = None
    description: str | None = None


class DatasetCreate(BaseModel):
    table_name: str = Field(min_length=1, max_length=256, examples=["dws_trade_d"])
    schema_name: str | None = Field(None, examples=["dw"])
    source: str | None = Field(None, examples=["hive"])
    description: str | None = None
    domain: str | None = None
    fields: list[FieldIn] = []


class FieldOut(BaseModel):
    id: int
    name: str
    data_type: str | None
    description: str | None


class DatasetOut(BaseModel):
    id: int
    name: str  # schema.table
    source: str | None
    description: str | None
    domain: str | None
    fields: list[FieldOut]


class FieldBindingIn(BaseModel):
    dataset: str = Field(description="schema.table 或 table")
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


class FieldBindingOut(BaseModel):
    id: int
    term_id: int
    dataset: str
    field: str
    role: str
    expression: str | None
    filter: str | None
    is_primary: bool


class ValueMappingOut(BaseModel):
    id: int
    term_id: int
    dataset: str
    field: str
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
