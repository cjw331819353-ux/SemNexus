"""內部接口（只給智能語義引擎使用）。

- 前綴 /internal/v1，不在 OpenAPI 文檔中出現，nginx 也不對外代理；
- 以共享密鑰 X-Internal-Token 鑑權，未配置 SEMNEXUS_INTERNAL_TOKEN 時整組接口關閉。
"""

import secrets

from fastapi import APIRouter, Depends, Header
from sqlalchemy.orm import Session

from semnexus.api.deps import Unauthorized, get_db
from semnexus.app.lexicon_service import snapshot
from semnexus.config import get_settings
from semnexus.domain.errors import Forbidden

router = APIRouter(prefix="/internal/v1", include_in_schema=False)


def require_internal(x_internal_token: str | None = Header(None, alias="X-Internal-Token")) -> None:
    """校驗內部調用密鑰（常量時間比較）。"""
    expected = get_settings().internal_token
    if not expected:
        raise Forbidden("內部接口未啟用：SEMNEXUS_INTERNAL_TOKEN 未配置")
    if not x_internal_token or not secrets.compare_digest(x_internal_token, expected):
        raise Unauthorized("內部接口密鑰無效")


@router.get("/lexicon")
def lexicon(db: Session = Depends(get_db), _: None = Depends(require_internal)) -> dict:
    """已發布術語與別名的快照，引擎據此構建詞典。"""
    return snapshot(db)
