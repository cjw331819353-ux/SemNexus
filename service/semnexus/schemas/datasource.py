from datetime import datetime
from typing import Any, Literal

from pydantic import BaseModel, Field, model_validator

from semnexus.domain.enums import BindingRole, DataSourceKind, ValueOperator

CODE_PATTERN = r"^[a-z][a-z0-9_]{0,63}$"


class DataSourceCreate(BaseModel):
    code: str = Field(pattern=CODE_PATTERN, examples=["dw_pg"])
    name: str = Field(min_length=1, max_length=128, examples=["數倉 PostgreSQL"])
    kind: DataSourceKind
    description: str | None = None
    domain: str | None = Field(None, description="默認歸屬業務域 code")
    config: dict[str, Any] = Field(
        default_factory=dict,
        description="非敏感配置。sql：schemas/include/exclude/include_views/max_tables；"
        "openapi：spec 或 spec_url、base_url、include_tags、include_paths、max_depth",
    )
    credential_ref: str | None = Field(
        None,
        description="憑據引用（env:VAR）。sql 指向完整連接 URL；openapi 為拉取文檔的 Token（可選）",
        examples=["env:SEMNEXUS_DS_DW_PG_URL"],
    )
    sync_interval_minutes: int | None = Field(
        None, ge=5, description="定時同步間隔；空 = 只手動同步"
    )


class DataSourceUpdate(BaseModel):
    name: str | None = Field(None, min_length=1, max_length=128)
    description: str | None = None
    domain: str | None = None
    config: dict[str, Any] | None = None
    credential_ref: str | None = None
    sync_interval_minutes: int | None = Field(None, ge=5)
    status: Literal["active", "inactive"] | None = None


class DataSourceOut(BaseModel):
    id: int
    code: str
    name: str
    kind: str
    description: str | None
    domain: str | None
    config: dict[str, Any]
    credential_ref: str | None  # 只是引用名，不含明文
    sync_interval_minutes: int | None
    status: str
    last_sync_at: datetime | None
    last_sync_status: str | None
    dataset_count: int = 0


class SyncRunOut(BaseModel):
    id: int
    data_source: str
    status: str
    dry_run: bool
    stats: dict[str, Any]
    error: str | None
    triggered_by: str | None
    started_at: datetime
    finished_at: datetime | None


class ConnectionTestOut(BaseModel):
    ok: bool
    info: dict[str, Any] = {}
    error: str | None = None


class BrokenBinding(BaseModel):
    kind: Literal["field_binding", "value_mapping"]
    id: int
    term_id: int
    term: str  # domain/code
    dataset: str
    field: str
    reason: str


class DataSourceHealth(BaseModel):
    data_source: str
    datasets_active: int
    datasets_missing: int
    fields_missing: int
    broken_bindings: list[BrokenBinding]


# ---------------- 映射清單（manifest） ----------------
class ManifestBinding(BaseModel):
    """一條映射：要麼是字段綁定（給 role），要麼是值映射（給 values），二選一。"""

    term: str = Field(description="術語引用 domain/code，如 ecommerce/gmv；或術語 id")
    source: str | None = Field(None, description="數據源 code；手工登記的數據集可省略")
    dataset: str = Field(description="schema.table（SQL）或 operationId（API）")
    field: str = Field(description="列名（SQL）或 location.path（API），如 response.data.gmv")
    role: BindingRole | None = None
    expression: str | None = None
    filter: str | None = None
    is_primary: bool = False
    operator: ValueOperator = "eq"
    values: list[Any] | None = None
    display: str | None = None

    @model_validator(mode="after")
    def _one_kind(self) -> "ManifestBinding":
        if (self.role is None) == (self.values is None):
            raise ValueError("每條映射必須且只能指定 role（字段綁定）或 values（值映射）之一")
        return self

    @property
    def dataset_ref(self) -> str:
        return f"{self.source}:{self.dataset}" if self.source else self.dataset


class BindingManifest(BaseModel):
    version: Literal[1] = 1
    bindings: list[ManifestBinding] = Field(min_length=1, max_length=5000)


class ManifestItemResult(BaseModel):
    index: int
    term: str
    target: str
    kind: Literal["field_binding", "value_mapping"]
    action: Literal["create", "update", "unchanged", "error"]
    error: str | None = None


class ManifestImportOut(BaseModel):
    applied: bool
    dry_run: bool
    created: int
    updated: int
    unchanged: int
    errors: int
    items: list[ManifestItemResult]
