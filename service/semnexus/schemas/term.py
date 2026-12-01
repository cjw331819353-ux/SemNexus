from typing import Any

from pydantic import BaseModel, Field

from semnexus.domain.enums import AliasType, TermStatus, TermType

TERM_CODE_PATTERN = r"^[a-z][a-z0-9_.]{0,127}$"


class AliasIn(BaseModel):
    text: str = Field(min_length=1, max_length=256, examples=["GMV"])
    alias_type: AliasType = "slang"
    scope_domain: str | None = Field(None, description="作用域業務域 code；為空 = 全局")
    scope_subject: str | None = Field(None, description="作用域主題域 code 或 path")
    weight: float = Field(1.0, ge=0.0, le=3.0)


class TermCreate(BaseModel):
    domain: str = Field(examples=["ecommerce"])
    subject: str | None = Field(None, description="主題域 code 或 path（可選）")
    code: str = Field(pattern=TERM_CODE_PATTERN, examples=["gmv"])
    name: str = Field(min_length=1, max_length=256, examples=["成交总额"])
    name_en: str | None = None
    term_type: TermType
    definition: str | None = None
    formula: str | None = None
    owner: str | None = None
    extra: dict[str, Any] = {}
    aliases: list[AliasIn] = []


class TermUpdate(BaseModel):
    subject: str | None = None
    name: str | None = Field(None, min_length=1, max_length=256)
    name_en: str | None = None
    term_type: TermType | None = None
    definition: str | None = None
    formula: str | None = None
    owner: str | None = None
    extra: dict[str, Any] | None = None


class DeprecateIn(BaseModel):
    replaced_by: int | None = None


class TermOut(BaseModel):
    id: int
    domain: str
    subject: str | None
    code: str
    name: str
    name_en: str | None
    term_type: TermType
    definition: str | None
    formula: str | None
    owner: str | None
    status: TermStatus
    version: int
    replaced_by: int | None
    extra: dict[str, Any]


class AliasBindingOut(BaseModel):
    id: int
    term_id: int
    text: str
    alias_type: str
    scope_domain: str | None
    scope_subject: str | None
    weight: float
    source: str
    status: str


class TermPage(BaseModel):
    items: list[TermOut]
    total: int
