from collections.abc import Iterator

from fastapi import Depends, Header
from sqlalchemy.orm import Session

from semnexus.app.common import Principal
from semnexus.app.index_service import process_pending
from semnexus.app.lexicon_service import lexicon_store
from semnexus.config import get_settings
from semnexus.domain.errors import AppError
from semnexus.infra.db import get_sessionmaker
from semnexus.nlp.lexicon import Lexicon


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
    authorization: str | None = Header(None),
    x_api_key: str | None = Header(None, alias="X-API-Key"),
) -> Principal:
    key = x_api_key
    if not key and authorization and authorization.lower().startswith("bearer "):
        key = authorization[7:].strip()
    if not key:
        raise Unauthorized("缺少 API Key（Authorization: Bearer <key> 或 X-API-Key）")
    found = get_settings().api_key_map.get(key)
    if not found:
        raise Unauthorized("API Key 無效")
    role, name = found
    return Principal(name=name, role=role)


def require(role: str):
    def dep(p: Principal = Depends(get_principal)) -> Principal:
        p.require(role)
        return p

    return dep


def get_lexicon(db: Session = Depends(get_db)) -> Lexicon:
    return lexicon_store.get(db)


def commit(db: Session) -> None:
    """提交事務；開發模式下同步刷新索引（生產交給 worker）。"""
    db.commit()
    if get_settings().index_sync:
        while process_pending(db):
            pass
