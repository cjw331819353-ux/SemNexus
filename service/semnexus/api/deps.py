import hashlib
import hmac
from collections.abc import Iterator

from fastapi import Depends, Header, Request, Response
from sqlalchemy import text
from sqlalchemy.orm import Session

from semnexus.app.common import Principal
from semnexus.app.index_service import process_pending
from semnexus.config import get_settings
from semnexus.domain.errors import AppError, Forbidden
from semnexus.infra.db import get_sessionmaker


class Unauthorized(AppError):
    status = 401
    title = "Unauthorized"


def get_db() -> Iterator[Session]:
    db = get_sessionmaker()()
    try:
        yield db
    finally:
        db.close()


def get_principal(
    request: Request,
    response: Response,
    db: Session = Depends(get_db),
    authorization: str | None = Header(None),
    x_api_key: str | None = Header(None, alias="X-API-Key"),
) -> Principal:
    """明確提供的 API Key 優先；管理端跨服務共用 PostgreSQL 工作階段與 CSRF 驗證。"""
    key = x_api_key
    if not key and authorization and authorization.lower().startswith("bearer "):
        key = authorization[7:].strip()
    if not key and not authorization and not x_api_key:
        response.headers["Cache-Control"] = "private, no-store"
        raw = request.cookies.get("semnexus_session", "")
        if len(raw) != 43 or not raw.isascii():
            raise Unauthorized("請登入管理端")
        account = db.execute(
            text("""SELECT coalesce(a.username, 'sso:' || a.id::text) AS name, a.role
                    FROM console_sessions s JOIN console_accounts a ON a.id=s.account_id
                    WHERE s.token_hash=:digest AND s.expires_at>now() AND a.enabled"""),
            {"digest": hashlib.sha256(raw.encode()).digest()},
        ).one_or_none()
        if account is None:
            raise Unauthorized("登入已失效，請重新登入")
        if request.method not in {"GET", "HEAD", "OPTIONS"}:
            csrf = hashlib.sha256(f"semnexus-csrf:{raw}".encode()).hexdigest().encode()
            if not hmac.compare_digest(csrf, request.headers.get("X-CSRF-Token", "").encode()):
                raise Forbidden("登入驗證已更新，請重新整理頁面")
        return Principal(name=account.name, role=account.role)
    found = get_settings().api_key_map.get(key or "")
    if not key or not found:
        raise Unauthorized("API Key 無效")
    role, name = found
    return Principal(name=name, role=role)


def require(role: str):
    def dep(p: Principal = Depends(get_principal)) -> Principal:
        p.require(role)
        return p

    return dep


def commit(db: Session) -> None:
    """提交事務；開發模式下同步刷新索引（生產交給 worker）。"""
    db.commit()
    if get_settings().index_sync:
        while process_pending(db):
            pass
