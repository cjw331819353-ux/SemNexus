from datetime import date
from typing import Any, Literal
from uuid import UUID

from pydantic import BaseModel, Field

from semnexus.domain.enums import AliasType, TermType
from semnexus.schemas.binding import FieldBindingOut, ValueMappingOut


class TermBrief(BaseModel):
    id: int | None
    code: str
    name: str
    type: str
    domain: str | None = None
    subject: str | None = None
    definition: str | None = None


class MatchInfo(BaseModel):
    channel: str
    rank: int
    score: float
    doc_kind: str
    text: str | None = None


class SearchRequest(BaseModel):
    query: str = Field(min_length=1, max_length=512)
    domains: list[str] | None = Field(None, description="業務域 code 列表；會自動並入公共域")
    subject: str | None = Field(None, description="主題域 path，匹配其子樹")
    term_types: list[TermType] | None = None
    dataset: str | None = Field(None, description="只返回綁定到該數據集的術語")
    top_k: int = Field(5, ge=1, le=50)
    rerank: bool = False
    include: list[Literal["bindings", "aliases", "explain"]] = ["bindings"]


class SearchHit(BaseModel):
    term: TermBrief
    score: float
    matched: list[MatchInfo] | None = None
    aliases: list[str] | None = None
    field_bindings: list[FieldBindingOut] | None = None
    value_mappings: list[ValueMappingOut] | None = None


class SearchResponse(BaseModel):
    degraded: bool | None = Field(None, description="引擎不可用時為 true，僅含字面與全文召回")
    query_id: UUID
    hits: list[SearchHit]
    took_ms: int


class NormalizeRequest(BaseModel):
    text: str = Field(min_length=1, max_length=2000)
    domain: str | None = None
    dataset: str | None = Field(None, description="只展開該數據集上的字段 / 值映射")
    today: date | None = Field(None, description="相對時間的基準日，默認服務端當天")


class Alternative(BaseModel):
    term: TermBrief
    score: float


class NormalizeEntity(BaseModel):
    index: int
    span: tuple[int, int]
    text: str
    method: str
    status: Literal["accepted", "needs_confirmation"]
    confidence: float
    term: TermBrief
    resolved: dict[str, Any] | None = None
    field_bindings: list[FieldBindingOut] = []
    value_mappings: list[ValueMappingOut] = []
    alternatives: list[Alternative] = []


class UnmatchedSpan(BaseModel):
    span: tuple[int, int]
    text: str


class NormalizeResponse(BaseModel):
    query_id: UUID
    normalized_text: str
    entities: list[NormalizeEntity]
    needs_confirmation: list[int]
    unmatched: list[UnmatchedSpan]
    took_ms: int


class ResolveRequest(BaseModel):
    phrases: list[str] = Field(min_length=1, max_length=50)
    domain: str | None = None
    dataset: str | None = None


class ResolveItem(BaseModel):
    phrase: str
    hit: SearchHit | None


class ResolveResponse(BaseModel):
    query_id: UUID
    results: list[ResolveItem]
    took_ms: int


class FeedbackIn(BaseModel):
    query_id: UUID
    entity_index: int | None = None
    accepted: bool
    correct_term_id: int | None = Field(None, description="糾正時給出正確術語，會自動生成別名建議")
    comment: str | None = None


class FeedbackOut(BaseModel):
    id: int
    suggestion_id: int | None = None


class SuggestionIn(BaseModel):
    alias: str = Field(min_length=1, max_length=256)
    term_id: int
    domain: str | None = Field(None, description="別名作用域業務域")
    alias_type: AliasType = "slang"
    reason: str | None = None
    source: str = "api"


class SuggestionOut(BaseModel):
    id: int
    alias: str
    term_id: int
    domain: str | None
    alias_type: str
    reason: str | None
    source: str
    status: str
    created_by: str | None
