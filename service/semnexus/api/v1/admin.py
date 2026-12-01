from fastapi import APIRouter, Depends
from sqlalchemy.orm import Session

from semnexus.api.deps import get_db, require
from semnexus.app.common import Principal
from semnexus.app.index_service import enqueue_all, process_pending
from semnexus.config import get_settings

router = APIRouter(prefix="/admin", tags=["運維"])


@router.post("/reindex")
def reindex(db: Session = Depends(get_db), _: Principal = Depends(require("admin"))) -> dict:
    """全量重建檢索文檔（更換 embedding 模型、分詞詞典大幅變化後使用）。"""
    n = enqueue_all(db)
    processed = 0
    if get_settings().index_sync:
        while k := process_pending(db):
            processed += k
    return {"enqueued": n, "processed": processed}
