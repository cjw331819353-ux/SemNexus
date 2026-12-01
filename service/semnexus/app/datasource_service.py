"""數據源管理與元數據同步。

同步語義（冪等）：
- 新出現的表 / 接口 / 字段 → 新建；
- 已有的 → 更新類型、描述、位置等屬性；之前標記 missing 的恢復為 active；
- 源中消失的 → 標記 sync_state=missing（不刪除：綁定仍引用它們，需人工處理）。
綁定到 missing 字段的映射不再對外提供（見 binding_service.load_bindings），並在同步結果與健康檢查中列出。
"""

import logging
from datetime import UTC, datetime, timedelta
from typing import Any

from sqlalchemy import func, or_, select
from sqlalchemy.orm import Session

from semnexus.app.binding_service import get_source
from semnexus.app.common import Principal, audit, enqueue_term
from semnexus.app.domain_service import get_domain
from semnexus.connectors import ConnectorError, DatasetSpec, build_connector
from semnexus.connectors.secrets import (
    find_secret_keys,
    redact,
    resolve_credential,
    validate_credential_ref,
)
from semnexus.domain.errors import Conflict, Invalid, NotFound
from semnexus.infra.orm import (
    Dataset,
    DatasetField,
    DataSource,
    FieldBinding,
    SyncRun,
    Term,
    ValueMapping,
)
from semnexus.schemas.datasource import (
    BrokenBinding,
    ConnectionTestOut,
    DataSourceCreate,
    DataSourceHealth,
    DataSourceOut,
    DataSourceUpdate,
    SyncRunOut,
)

log = logging.getLogger(__name__)
_FIELD_ATTRS = ("data_type", "location", "json_path", "required", "ordinal", "props")


# ---------------- CRUD ----------------
def _validate(kind: str, config: dict[str, Any], credential_ref: str | None) -> None:
    if bad := find_secret_keys(config):
        raise Invalid(f"config 中不能包含憑據明文（{', '.join(bad)}），請改用 credential_ref")
    try:
        validate_credential_ref(credential_ref)
    except ConnectorError as e:
        raise Invalid(str(e)) from e
    if kind == "sql" and not credential_ref:
        raise Invalid(
            "sql 數據源需要 credential_ref（指向完整連接 URL 的環境變量，如 env:SEMNEXUS_DS_DW_URL）"
        )
    if kind == "openapi" and not (config.get("spec") or config.get("spec_url")):
        raise Invalid("openapi 數據源需要 config.spec（內聯文檔）或 config.spec_url")


def source_out(db: Session, s: DataSource) -> DataSourceOut:
    n = (
        db.scalar(
            select(func.count())
            .select_from(Dataset)
            .where(Dataset.data_source_id == s.id, Dataset.sync_state == "active")
        )
        or 0
    )
    cfg = dict(s.config or {})
    if isinstance(cfg.get("spec"), dict):  # 內聯文檔可能很大，只回摘要
        info = cfg["spec"].get("info", {})
        cfg["spec"] = {"inline": True, "title": info.get("title"), "version": info.get("version")}
    return DataSourceOut(
        id=s.id,
        code=s.code,
        name=s.name,
        kind=s.kind,
        description=s.description,
        domain=s.domain.code if s.domain else None,
        config=cfg,
        credential_ref=s.credential_ref,
        sync_interval_minutes=s.sync_interval_minutes,
        status=s.status,
        last_sync_at=s.last_sync_at,
        last_sync_status=s.last_sync_status,
        dataset_count=n,
    )


def list_sources(db: Session) -> list[DataSource]:
    return list(db.scalars(select(DataSource).order_by(DataSource.id)).unique())


def create_source(db: Session, data: DataSourceCreate, actor: Principal) -> DataSource:
    if db.scalar(select(DataSource.id).where(DataSource.code == data.code)):
        raise Conflict(f"數據源已存在：{data.code}")
    _validate(data.kind, data.config, data.credential_ref)
    s = DataSource(
        code=data.code,
        name=data.name,
        kind=data.kind,
        description=data.description,
        domain_id=get_domain(db, data.domain).id if data.domain else None,
        config=data.config,
        credential_ref=data.credential_ref,
        sync_interval_minutes=data.sync_interval_minutes,
    )
    db.add(s)
    db.flush()
    audit(
        db,
        actor,
        "create",
        "data_source",
        s.id,
        {"code": s.code, "kind": s.kind, "credential_ref": s.credential_ref},
    )
    return s


def update_source(db: Session, code: str, data: DataSourceUpdate, actor: Principal) -> DataSource:
    s = get_source(db, code)
    changes = data.model_dump(exclude_unset=True)
    if "domain" in changes:
        d = changes.pop("domain")
        s.domain_id = get_domain(db, d).id if d else None
    for k, v in changes.items():
        setattr(s, k, v)
    _validate(s.kind, s.config or {}, s.credential_ref)
    audit(
        db,
        actor,
        "update",
        "data_source",
        s.id,
        {k: v for k, v in changes.items() if k != "config"}
        | {"config_changed": "config" in changes},
    )
    return s


def delete_source(db: Session, code: str, actor: Principal) -> None:
    s = get_source(db, code)
    bound = (
        db.scalar(
            select(func.count())
            .select_from(FieldBinding)
            .join(DatasetField, DatasetField.id == FieldBinding.field_id)
            .join(Dataset, Dataset.id == DatasetField.dataset_id)
            .where(Dataset.data_source_id == s.id)
        )
        or 0
    )
    bound += (
        db.scalar(
            select(func.count())
            .select_from(ValueMapping)
            .join(DatasetField, DatasetField.id == ValueMapping.field_id)
            .join(Dataset, Dataset.id == DatasetField.dataset_id)
            .where(Dataset.data_source_id == s.id)
        )
        or 0
    )
    if bound:
        raise Conflict(f"數據源下仍有 {bound} 條術語綁定，請先刪除綁定或改為 inactive")
    for d in db.scalars(select(Dataset).where(Dataset.data_source_id == s.id)).unique():
        db.delete(d)  # dataset_field ON DELETE CASCADE
    db.flush()
    db.delete(s)
    audit(db, actor, "delete", "data_source", s.id, {"code": code})


# ---------------- 連通性 ----------------
def test_connection(s: DataSource) -> ConnectionTestOut:
    secret = None
    try:
        secret = resolve_credential(s.credential_ref)
        return ConnectionTestOut(
            ok=True, info=build_connector(s.kind, s.config, s.credential_ref).test()
        )
    except ConnectorError as e:
        return ConnectionTestOut(ok=False, error=redact(str(e), secret))


# ---------------- 同步 ----------------
def _apply_specs(db: Session, s: DataSource, specs: list[DatasetSpec]) -> dict[str, Any]:
    now = datetime.now(UTC)
    stats: dict[str, Any] = {
        k: 0
        for k in (
            "datasets_added",
            "datasets_updated",
            "datasets_missing",
            "datasets_restored",
            "fields_added",
            "fields_updated",
            "fields_missing",
            "fields_restored",
        )
    }
    existing = {
        (d.schema_name, d.table_name): d
        for d in db.scalars(select(Dataset).where(Dataset.data_source_id == s.id)).unique()
    }
    seen: set[tuple[str | None, str]] = set()
    changed_field_ids: set[int] = set()  # 狀態發生變化的字段，相關術語需重建索引

    for spec in specs:
        if spec.key in seen:
            raise ConnectorError(f"數據源返回了重複的數據集：{spec.schema}.{spec.name}")
        seen.add(spec.key)
        d = existing.get(spec.key)
        if d is None:
            d = Dataset(
                data_source_id=s.id,
                schema_name=spec.schema,
                table_name=spec.name,
                kind=spec.kind,
                description=spec.description,
                props=spec.props,
                domain_id=s.domain_id,
                synced_at=now,
            )
            db.add(d)
            db.flush()
            stats["datasets_added"] += 1
            fields_by_name: dict[str, DatasetField] = {}
        else:
            if d.sync_state == "missing":
                d.sync_state = "active"
                stats["datasets_restored"] += 1
                changed_field_ids |= {f.id for f in d.fields}
            dirty = False
            for attr, val in (("kind", spec.kind), ("props", spec.props)):
                if getattr(d, attr) != val:
                    setattr(d, attr, val)
                    dirty = True
            if spec.description and d.description != spec.description:
                d.description = spec.description
                dirty = True
            stats["datasets_updated"] += int(dirty)
            d.synced_at = now
            fields_by_name = {f.name: f for f in d.fields}

        seen_fields: set[str] = set()
        for fs in spec.fields:
            seen_fields.add(fs.name)
            f = fields_by_name.get(fs.name)
            if f is None:
                db.add(
                    DatasetField(
                        dataset_id=d.id,
                        name=fs.name,
                        description=fs.description,
                        **{a: getattr(fs, a) for a in _FIELD_ATTRS},
                    )
                )
                stats["fields_added"] += 1
                continue
            if f.sync_state == "missing":
                f.sync_state = "active"
                stats["fields_restored"] += 1
                changed_field_ids.add(f.id)
            dirty = False
            for a in _FIELD_ATTRS:
                if getattr(f, a) != getattr(fs, a):
                    setattr(f, a, getattr(fs, a))
                    dirty = True
            if fs.description and f.description != fs.description:
                f.description = fs.description
                dirty = True
            stats["fields_updated"] += int(dirty)
        for name, f in fields_by_name.items():
            if name not in seen_fields and f.sync_state != "missing":
                f.sync_state = "missing"
                stats["fields_missing"] += 1
                changed_field_ids.add(f.id)

    for key, d in existing.items():
        if key not in seen and d.sync_state != "missing":
            d.sync_state = "missing"
            stats["datasets_missing"] += 1
            changed_field_ids |= {f.id for f in d.fields}

    db.flush()
    if changed_field_ids:
        term_ids = set(
            db.scalars(
                select(FieldBinding.term_id).where(FieldBinding.field_id.in_(changed_field_ids))
            )
        )
        term_ids |= set(
            db.scalars(
                select(ValueMapping.term_id).where(ValueMapping.field_id.in_(changed_field_ids))
            )
        )
        for tid in term_ids:
            enqueue_term(db, tid)
    stats["datasets_total"] = len(specs)
    stats["broken_bindings"] = [b.model_dump() for b in broken_bindings(db, s)]
    return stats


def sync_source(
    db: Session, s: DataSource, actor: Principal | None, dry_run: bool = False
) -> SyncRun:
    """執行一次同步並記錄 sync_run。失敗不拋異常，結果寫在 run.status / run.error 中。"""
    run = SyncRun(
        data_source_id=s.id,
        status="running",
        dry_run=dry_run,
        triggered_by=actor.name if actor else "scheduler",
    )
    db.add(run)
    db.flush()
    secret = None
    stats: dict[str, Any] = {}
    status, error = "success", None
    # 注意：savepoint 回滾會讓其中修改過的對象過期，所以結果先放在局部變量，回滾後再寫回 run
    nested = db.begin_nested()
    try:
        secret = resolve_credential(s.credential_ref)
        specs = build_connector(s.kind, s.config, s.credential_ref).introspect()
        stats = _apply_specs(db, s, specs)
        if dry_run:
            nested.rollback()
        else:
            nested.commit()
    except ConnectorError as e:
        nested.rollback()
        status, error = "failed", redact(str(e), secret)[:4000]
    except Exception as e:  # 防禦：未知錯誤也要記錄，不能洩露憑據
        nested.rollback()
        log.exception("sync %s failed", s.code)
        status, error = "failed", redact(f"{e.__class__.__name__}: {e}", secret)[:4000]
    run.stats, run.status, run.error = stats, status, error
    run.finished_at = datetime.now(UTC)
    if not dry_run:
        s.last_sync_at, s.last_sync_status = run.finished_at, run.status
    if actor:
        audit(db, actor, "sync", "data_source", s.id, {"dry_run": dry_run, "status": run.status})
    return run


def run_out(run: SyncRun, code: str) -> SyncRunOut:
    return SyncRunOut(
        id=run.id,
        data_source=code,
        status=run.status,
        dry_run=run.dry_run,
        stats=run.stats or {},
        error=run.error,
        triggered_by=run.triggered_by,
        started_at=run.started_at,
        finished_at=run.finished_at,
    )


def list_runs(db: Session, s: DataSource, limit: int = 20) -> list[SyncRun]:
    return list(
        db.scalars(
            select(SyncRun)
            .where(SyncRun.data_source_id == s.id)
            .order_by(SyncRun.id.desc())
            .limit(limit)
        )
    )


def due_sources(db: Session) -> list[DataSource]:
    now = datetime.now(UTC)
    out = []
    for s in db.scalars(
        select(DataSource).where(
            DataSource.status == "active", DataSource.sync_interval_minutes.is_not(None)
        )
    ).unique():
        if (
            s.last_sync_at is None
            or s.last_sync_at + timedelta(minutes=s.sync_interval_minutes) <= now
        ):
            out.append(s)
    return out


# ---------------- 健康檢查 ----------------
def broken_bindings(db: Session, s: DataSource) -> list[BrokenBinding]:
    out: list[BrokenBinding] = []
    stale = or_(DatasetField.sync_state == "missing", Dataset.sync_state == "missing")
    for model, kind in ((FieldBinding, "field_binding"), (ValueMapping, "value_mapping")):
        rows = (
            db.execute(
                select(model.id, model.term_id, Term, Dataset, DatasetField)
                .join(DatasetField, DatasetField.id == model.field_id)
                .join(Dataset, Dataset.id == DatasetField.dataset_id)
                .join(Term, Term.id == model.term_id)
                .where(Dataset.data_source_id == s.id, stale)
            )
            .unique()
            .all()
        )
        for bid, tid, term, d, f in rows:
            reason = "數據集已消失" if d.sync_state == "missing" else "字段已消失"
            out.append(
                BrokenBinding(
                    kind=kind,
                    id=bid,
                    term_id=tid,
                    term=f"{term.domain.code}/{term.code}",
                    dataset=d.ref,
                    field=f.name,
                    reason=reason,
                )
            )
    return out


def health(db: Session, s: DataSource) -> DataSourceHealth:
    def count(*cond) -> int:
        return (
            db.scalar(
                select(func.count())
                .select_from(Dataset)
                .where(Dataset.data_source_id == s.id, *cond)
            )
            or 0
        )

    fields_missing = (
        db.scalar(
            select(func.count())
            .select_from(DatasetField)
            .join(Dataset, Dataset.id == DatasetField.dataset_id)
            .where(Dataset.data_source_id == s.id, DatasetField.sync_state == "missing")
        )
        or 0
    )
    return DataSourceHealth(
        data_source=s.code,
        datasets_active=count(Dataset.sync_state == "active"),
        datasets_missing=count(Dataset.sync_state == "missing"),
        fields_missing=fields_missing,
        broken_bindings=broken_bindings(db, s),
    )


def get_run(db: Session, run_id: int) -> SyncRun:
    r = db.get(SyncRun, run_id)
    if not r:
        raise NotFound(f"同步記錄不存在：{run_id}")
    return r
