import json

import yaml
from fastapi import APIRouter, Depends, Query, Request, status
from fastapi.responses import JSONResponse
from pydantic import ValidationError
from sqlalchemy.orm import Session
from starlette.concurrency import run_in_threadpool

from semnexus.api.deps import commit, get_db, require
from semnexus.app import datasource_service as svc
from semnexus.app.binding_service import get_source
from semnexus.app.common import Principal
from semnexus.app.manifest_service import import_manifest
from semnexus.domain.errors import Invalid
from semnexus.schemas.datasource import (
    BindingManifest,
    ConnectionTestOut,
    DataSourceCreate,
    DataSourceHealth,
    DataSourceOut,
    DataSourceUpdate,
    ManifestImportOut,
    SyncRunOut,
)

router = APIRouter(tags=["數據源 / 數據綁定"])


@router.get("/datasources", response_model=list[DataSourceOut])
def list_sources(db: Session = Depends(get_db), _: Principal = Depends(require("reader"))):
    return [svc.source_out(db, s) for s in svc.list_sources(db)]


@router.post("/datasources", response_model=DataSourceOut, status_code=status.HTTP_201_CREATED)
def create_source(
    data: DataSourceCreate, db: Session = Depends(get_db), p: Principal = Depends(require("admin"))
):
    s = svc.create_source(db, data, p)
    commit(db)
    return svc.source_out(db, s)


@router.get("/datasources/{code}", response_model=DataSourceOut)
def get_source_(
    code: str, db: Session = Depends(get_db), _: Principal = Depends(require("reader"))
):
    return svc.source_out(db, get_source(db, code))


@router.patch("/datasources/{code}", response_model=DataSourceOut)
def update_source(
    code: str,
    data: DataSourceUpdate,
    db: Session = Depends(get_db),
    p: Principal = Depends(require("admin")),
):
    s = svc.update_source(db, code, data, p)
    commit(db)
    return svc.source_out(db, s)


@router.delete("/datasources/{code}", status_code=status.HTTP_204_NO_CONTENT)
def delete_source(
    code: str, db: Session = Depends(get_db), p: Principal = Depends(require("admin"))
):
    svc.delete_source(db, code, p)
    commit(db)


@router.post("/datasources/{code}:test", response_model=ConnectionTestOut)
def test_source(
    code: str, db: Session = Depends(get_db), _: Principal = Depends(require("writer"))
):
    """測試連通性並返回服務端信息（失敗時 ok=false，錯誤信息已脫敏）。"""
    return svc.test_connection(get_source(db, code))


@router.post("/datasources/{code}:sync", response_model=SyncRunOut)
def sync_source(
    code: str,
    dry_run: bool = Query(False, description="只計算差異，不落庫"),
    db: Session = Depends(get_db),
    p: Principal = Depends(require("writer")),
):
    """同步表 / 接口 / 字段元數據。源中消失的對象標記為 missing，不會刪除。"""
    s = get_source(db, code)
    run = svc.sync_source(db, s, p, dry_run=dry_run)
    commit(db)
    return svc.run_out(run, s.code)


@router.get("/datasources/{code}/sync-runs", response_model=list[SyncRunOut])
def list_runs(
    code: str,
    limit: int = Query(20, ge=1, le=200),
    db: Session = Depends(get_db),
    _: Principal = Depends(require("reader")),
):
    s = get_source(db, code)
    return [svc.run_out(r, s.code) for r in svc.list_runs(db, s, limit)]


@router.get("/datasources/{code}/health", response_model=DataSourceHealth)
def source_health(
    code: str, db: Session = Depends(get_db), _: Principal = Depends(require("reader"))
):
    """失效對象統計與「綁定到已消失字段」的映射清單。"""
    return svc.health(db, get_source(db, code))


_MANIFEST_BODY = {
    "requestBody": {
        "required": True,
        "content": {
            "application/json": {"schema": BindingManifest.model_json_schema()},
            "application/yaml": {"schema": {"type": "string"}},
        },
    }
}


@router.post("/bindings:import", response_model=ManifestImportOut, openapi_extra=_MANIFEST_BODY)
async def import_bindings(
    request: Request,
    dry_run: bool = Query(False, description="只校驗並返回執行計劃，不落庫"),
    db: Session = Depends(get_db),
    p: Principal = Depends(require("writer")),
):
    """導入映射清單（JSON 或 YAML）。冪等；任意一條出錯則整批不落庫並返回 422。"""
    raw = await request.body()
    ctype = request.headers.get("content-type", "")
    try:
        payload = yaml.safe_load(raw) if "yaml" in ctype else json.loads(raw or b"null")
    except (yaml.YAMLError, ValueError) as e:
        raise Invalid(f"清單無法解析：{e}") from e
    try:
        manifest = BindingManifest.model_validate(payload)
    except ValidationError as e:
        raise Invalid(
            "清單格式錯誤："
            + "; ".join(
                f"{'.'.join(map(str, err['loc']))}: {err['msg']}" for err in e.errors()[:10]
            )
        ) from e

    def _apply() -> ManifestImportOut:
        """同步的落庫與索引刷新（含 gRPC 調用引擎）。"""
        result = import_manifest(db, manifest, p, dry_run=dry_run)
        commit(db)
        return result

    # 必須放到線程池：在事件循環線程上做阻塞調用會卡住整個服務，
    # 而引擎刷新詞典時要回調本服務的 /internal/v1/lexicon，會形成自鎖
    out = await run_in_threadpool(_apply)
    if out.errors and not dry_run:
        return JSONResponse(out.model_dump(mode="json"), status_code=422)
    return out
