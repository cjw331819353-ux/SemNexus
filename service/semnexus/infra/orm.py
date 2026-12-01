"""ORM 映射。表結構以 migrations/ 為準，這裡只聲明應用需要的字段。"""

import uuid
from datetime import datetime
from typing import Any

from pgvector.sqlalchemy import Vector
from sqlalchemy import (
    BigInteger,
    Boolean,
    DateTime,
    Float,
    ForeignKey,
    Integer,
    String,
    Text,
    func,
)
from sqlalchemy.dialects.postgresql import JSONB, TSVECTOR, UUID
from sqlalchemy.orm import DeclarativeBase, Mapped, mapped_column, relationship

from semnexus.config import get_settings


class Base(DeclarativeBase):
    pass


class Timestamps:
    created_at: Mapped[datetime] = mapped_column(DateTime(timezone=True), server_default=func.now())
    updated_at: Mapped[datetime] = mapped_column(
        DateTime(timezone=True), server_default=func.now(), onupdate=func.now()
    )


class BusinessDomain(Timestamps, Base):
    __tablename__ = "business_domain"
    id: Mapped[int] = mapped_column(BigInteger, primary_key=True)
    code: Mapped[str] = mapped_column(String(64), unique=True)
    name: Mapped[str] = mapped_column(String(128))
    description: Mapped[str | None] = mapped_column(Text)
    owner: Mapped[str | None] = mapped_column(String(128))
    status: Mapped[str] = mapped_column(String(16), default="active")


class SubjectArea(Timestamps, Base):
    __tablename__ = "subject_area"
    id: Mapped[int] = mapped_column(BigInteger, primary_key=True)
    domain_id: Mapped[int] = mapped_column(ForeignKey("business_domain.id"))
    parent_id: Mapped[int | None] = mapped_column(ForeignKey("subject_area.id"))
    code: Mapped[str] = mapped_column(String(64))
    name: Mapped[str] = mapped_column(String(128))
    path: Mapped[str] = mapped_column(String(512))  # domain_code.parent.child
    description: Mapped[str | None] = mapped_column(Text)
    sort_order: Mapped[int] = mapped_column(Integer, default=0)
    status: Mapped[str] = mapped_column(String(16), default="active")

    domain: Mapped[BusinessDomain] = relationship(lazy="joined")


class Term(Timestamps, Base):
    __tablename__ = "term"
    id: Mapped[int] = mapped_column(BigInteger, primary_key=True)
    domain_id: Mapped[int] = mapped_column(ForeignKey("business_domain.id"))
    subject_id: Mapped[int | None] = mapped_column(ForeignKey("subject_area.id"))
    code: Mapped[str] = mapped_column(String(128))
    name: Mapped[str] = mapped_column(String(256))
    name_en: Mapped[str | None] = mapped_column(String(256))
    term_type: Mapped[str] = mapped_column(String(32))
    definition: Mapped[str | None] = mapped_column(Text)
    formula: Mapped[str | None] = mapped_column(Text)
    owner: Mapped[str | None] = mapped_column(String(128))
    status: Mapped[str] = mapped_column(String(16), default="draft")
    version: Mapped[int] = mapped_column(Integer, default=1)
    replaced_by: Mapped[int | None] = mapped_column(ForeignKey("term.id"))
    extra: Mapped[dict[str, Any]] = mapped_column(JSONB, default=dict)
    created_by: Mapped[str | None] = mapped_column(String(128))
    updated_by: Mapped[str | None] = mapped_column(String(128))

    domain: Mapped[BusinessDomain] = relationship(lazy="joined")
    subject: Mapped[SubjectArea | None] = relationship(lazy="joined")


class Alias(Base):
    __tablename__ = "alias"
    id: Mapped[int] = mapped_column(BigInteger, primary_key=True)
    text: Mapped[str] = mapped_column(String(256))
    text_norm: Mapped[str] = mapped_column(String(256), unique=True)
    pinyin: Mapped[str | None] = mapped_column(String(512))


class AliasBinding(Timestamps, Base):
    __tablename__ = "alias_binding"
    id: Mapped[int] = mapped_column(BigInteger, primary_key=True)
    alias_id: Mapped[int] = mapped_column(ForeignKey("alias.id"))
    term_id: Mapped[int] = mapped_column(ForeignKey("term.id"))
    alias_type: Mapped[str] = mapped_column(String(32))
    scope_domain_id: Mapped[int | None] = mapped_column(ForeignKey("business_domain.id"))
    scope_subject_id: Mapped[int | None] = mapped_column(ForeignKey("subject_area.id"))
    weight: Mapped[float] = mapped_column(Float, default=1.0)
    source: Mapped[str] = mapped_column(String(32), default="manual")
    status: Mapped[str] = mapped_column(String(16), default="draft")

    alias: Mapped[Alias] = relationship(lazy="joined")
    scope_domain: Mapped[BusinessDomain | None] = relationship(lazy="joined")
    scope_subject: Mapped[SubjectArea | None] = relationship(lazy="joined")


class DataSource(Timestamps, Base):
    __tablename__ = "data_source"
    id: Mapped[int] = mapped_column(BigInteger, primary_key=True)
    code: Mapped[str] = mapped_column(String(64), unique=True)
    name: Mapped[str] = mapped_column(String(128))
    kind: Mapped[str] = mapped_column(String(16))
    description: Mapped[str | None] = mapped_column(Text)
    domain_id: Mapped[int | None] = mapped_column(ForeignKey("business_domain.id"))
    config: Mapped[dict[str, Any]] = mapped_column(JSONB, default=dict)
    credential_ref: Mapped[str | None] = mapped_column(String(256))
    sync_interval_minutes: Mapped[int | None] = mapped_column(Integer)
    status: Mapped[str] = mapped_column(String(16), default="active")
    last_sync_at: Mapped[datetime | None] = mapped_column(DateTime(timezone=True))
    last_sync_status: Mapped[str | None] = mapped_column(String(16))

    domain: Mapped[BusinessDomain | None] = relationship(lazy="joined")


class SyncRun(Base):
    __tablename__ = "sync_run"
    id: Mapped[int] = mapped_column(BigInteger, primary_key=True)
    data_source_id: Mapped[int] = mapped_column(ForeignKey("data_source.id"))
    status: Mapped[str] = mapped_column(String(16))
    dry_run: Mapped[bool] = mapped_column(Boolean, default=False)
    stats: Mapped[dict[str, Any]] = mapped_column(JSONB, default=dict)
    error: Mapped[str | None] = mapped_column(Text)
    triggered_by: Mapped[str | None] = mapped_column(String(128))
    started_at: Mapped[datetime] = mapped_column(DateTime(timezone=True), server_default=func.now())
    finished_at: Mapped[datetime | None] = mapped_column(DateTime(timezone=True))


class Dataset(Timestamps, Base):
    __tablename__ = "dataset"
    id: Mapped[int] = mapped_column(BigInteger, primary_key=True)
    data_source_id: Mapped[int | None] = mapped_column(ForeignKey("data_source.id"))
    source: Mapped[str | None] = mapped_column(String(64))  # 舊字段：自由文本來源，保留兼容
    schema_name: Mapped[str | None] = mapped_column(String(128))
    table_name: Mapped[str] = mapped_column(String(256))
    kind: Mapped[str] = mapped_column(String(16), default="table")
    description: Mapped[str | None] = mapped_column(Text)
    domain_id: Mapped[int | None] = mapped_column(ForeignKey("business_domain.id"))
    props: Mapped[dict[str, Any]] = mapped_column(JSONB, default=dict)
    sync_state: Mapped[str] = mapped_column(String(16), default="active")
    synced_at: Mapped[datetime | None] = mapped_column(DateTime(timezone=True))

    data_source: Mapped[DataSource | None] = relationship(lazy="joined")
    fields: Mapped[list["DatasetField"]] = relationship(
        back_populates="dataset", order_by="DatasetField.id", lazy="selectin"
    )

    @property
    def qualified_name(self) -> str:
        return f"{self.schema_name}.{self.table_name}" if self.schema_name else self.table_name

    @property
    def ref(self) -> str:
        """全局唯一引用：source_code:schema.table（無數據源時為 schema.table）"""
        return (
            f"{self.data_source.code}:{self.qualified_name}"
            if self.data_source
            else self.qualified_name
        )


class DatasetField(Base):
    __tablename__ = "dataset_field"
    id: Mapped[int] = mapped_column(BigInteger, primary_key=True)
    dataset_id: Mapped[int] = mapped_column(ForeignKey("dataset.id"))
    name: Mapped[str] = mapped_column(String(256))
    data_type: Mapped[str | None] = mapped_column(String(256))
    description: Mapped[str | None] = mapped_column(Text)
    location: Mapped[str] = mapped_column(String(16), default="column")
    json_path: Mapped[str | None] = mapped_column(String(512))
    required: Mapped[bool] = mapped_column(Boolean, default=False)
    ordinal: Mapped[int | None] = mapped_column(Integer)
    props: Mapped[dict[str, Any]] = mapped_column(JSONB, default=dict)
    sync_state: Mapped[str] = mapped_column(String(16), default="active")

    dataset: Mapped[Dataset] = relationship(back_populates="fields", lazy="joined")

    @property
    def active(self) -> bool:
        return self.sync_state == "active" and self.dataset.sync_state == "active"


class FieldBinding(Timestamps, Base):
    __tablename__ = "field_binding"
    id: Mapped[int] = mapped_column(BigInteger, primary_key=True)
    term_id: Mapped[int] = mapped_column(ForeignKey("term.id"))
    field_id: Mapped[int] = mapped_column(ForeignKey("dataset_field.id"))
    role: Mapped[str] = mapped_column(String(16))
    expression: Mapped[str | None] = mapped_column(Text)
    filter_expr: Mapped[str | None] = mapped_column(Text)
    is_primary: Mapped[bool] = mapped_column(Boolean, default=False)

    field: Mapped[DatasetField] = relationship(lazy="joined")


class ValueMapping(Timestamps, Base):
    __tablename__ = "value_mapping"
    id: Mapped[int] = mapped_column(BigInteger, primary_key=True)
    term_id: Mapped[int] = mapped_column(ForeignKey("term.id"))
    field_id: Mapped[int] = mapped_column(ForeignKey("dataset_field.id"))
    operator: Mapped[str] = mapped_column(String(16), default="eq")
    match_values: Mapped[list[Any]] = mapped_column(JSONB)
    display: Mapped[str | None] = mapped_column(String(256))

    field: Mapped[DatasetField] = relationship(lazy="joined")


class SearchDoc(Base):
    __tablename__ = "search_doc"
    id: Mapped[int] = mapped_column(BigInteger, primary_key=True)
    term_id: Mapped[int] = mapped_column(ForeignKey("term.id"))
    doc_kind: Mapped[str] = mapped_column(String(16))
    ref_id: Mapped[int | None] = mapped_column(BigInteger)
    domain_id: Mapped[int] = mapped_column(BigInteger)
    scope_domain_id: Mapped[int | None] = mapped_column(BigInteger)
    subject_path: Mapped[str | None] = mapped_column(String(512))
    term_type: Mapped[str] = mapped_column(String(32))
    content: Mapped[str] = mapped_column(Text)
    tsv: Mapped[Any] = mapped_column(TSVECTOR)
    embedding: Mapped[list[float] | None] = mapped_column(Vector(get_settings().embedding_dim))
    embedding_model: Mapped[str | None] = mapped_column(String(64))
    status: Mapped[str] = mapped_column(String(16))


class AliasSuggestion(Base):
    __tablename__ = "alias_suggestion"
    id: Mapped[int] = mapped_column(BigInteger, primary_key=True)
    alias_text: Mapped[str] = mapped_column(String(256))
    term_id: Mapped[int] = mapped_column(ForeignKey("term.id"))
    scope_domain_id: Mapped[int | None] = mapped_column(ForeignKey("business_domain.id"))
    alias_type: Mapped[str] = mapped_column(String(32), default="slang")
    reason: Mapped[str | None] = mapped_column(Text)
    source: Mapped[str] = mapped_column(String(32), default="api")
    status: Mapped[str] = mapped_column(String(16), default="pending")
    created_by: Mapped[str | None] = mapped_column(String(128))
    reviewed_by: Mapped[str | None] = mapped_column(String(128))
    created_at: Mapped[datetime] = mapped_column(DateTime(timezone=True), server_default=func.now())
    reviewed_at: Mapped[datetime | None] = mapped_column(DateTime(timezone=True))


class QueryLog(Base):
    __tablename__ = "query_log"
    id: Mapped[uuid.UUID] = mapped_column(UUID(as_uuid=True), primary_key=True, default=uuid.uuid4)
    kind: Mapped[str] = mapped_column(String(16))
    query: Mapped[str] = mapped_column(Text)
    request: Mapped[dict[str, Any]] = mapped_column(JSONB)
    response: Mapped[dict[str, Any]] = mapped_column(JSONB)
    took_ms: Mapped[int] = mapped_column(Integer)
    principal: Mapped[str | None] = mapped_column(String(128))
    created_at: Mapped[datetime] = mapped_column(DateTime(timezone=True), server_default=func.now())


class Feedback(Base):
    __tablename__ = "feedback"
    id: Mapped[int] = mapped_column(BigInteger, primary_key=True)
    query_id: Mapped[uuid.UUID] = mapped_column(UUID(as_uuid=True), ForeignKey("query_log.id"))
    entity_index: Mapped[int | None] = mapped_column(Integer)
    accepted: Mapped[bool] = mapped_column(Boolean)
    correct_term_id: Mapped[int | None] = mapped_column(ForeignKey("term.id"))
    comment: Mapped[str | None] = mapped_column(Text)
    principal: Mapped[str | None] = mapped_column(String(128))
    created_at: Mapped[datetime] = mapped_column(DateTime(timezone=True), server_default=func.now())


class Outbox(Base):
    __tablename__ = "outbox"
    id: Mapped[int] = mapped_column(BigInteger, primary_key=True)
    entity: Mapped[str] = mapped_column(String(32))
    entity_id: Mapped[int] = mapped_column(BigInteger)
    event: Mapped[str] = mapped_column(String(32))
    lexicon_version: Mapped[int | None] = mapped_column(BigInteger)
    attempts: Mapped[int] = mapped_column(Integer, default=0)
    last_error: Mapped[str | None] = mapped_column(Text)
    created_at: Mapped[datetime] = mapped_column(DateTime(timezone=True), server_default=func.now())
    processed_at: Mapped[datetime | None] = mapped_column(DateTime(timezone=True))


class AuditLog(Base):
    __tablename__ = "audit_log"
    id: Mapped[int] = mapped_column(BigInteger, primary_key=True)
    actor: Mapped[str | None] = mapped_column(String(128))
    action: Mapped[str] = mapped_column(String(64))
    entity: Mapped[str] = mapped_column(String(32))
    entity_id: Mapped[int | None] = mapped_column(BigInteger)
    payload: Mapped[dict[str, Any] | None] = mapped_column(JSONB)
    created_at: Mapped[datetime] = mapped_column(DateTime(timezone=True), server_default=func.now())
