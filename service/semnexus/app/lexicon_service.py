"""詞典版本與快照。

詞典本身由智能語義引擎緩存；核心只負責：
- 維護版本號（lexicon_state.version，索引刷新時遞增）；
- 向引擎提供已發布術語與別名的快照（GET /internal/v1/lexicon）；
- 在每個請求中把當前版本號傳給引擎（短 TTL 緩存，避免每次查庫）。
"""

import threading
import time
from typing import Any

from sqlalchemy import select, text
from sqlalchemy.orm import Session

from semnexus.config import get_settings
from semnexus.infra.orm import AliasBinding, BusinessDomain, Term


def current_version(db: Session) -> int:
    """讀取數據庫中的詞典版本號。"""
    return int(db.execute(text("SELECT version FROM lexicon_state WHERE id = 1")).scalar_one())


def bump_version(db: Session) -> None:
    """遞增詞典版本號（調用方負責提交）。"""
    db.execute(
        text("UPDATE lexicon_state SET version = version + 1, updated_at = now() WHERE id = 1")
    )


class _VersionCache:
    """詞典版本號的短時緩存；同進程寫入後可主動失效。"""

    def __init__(self) -> None:
        self._value: int | None = None
        self._at = 0.0
        self._lock = threading.Lock()

    def get(self, db: Session) -> int:
        ttl = get_settings().lexicon_refresh_seconds
        now = time.monotonic()
        with self._lock:
            if self._value is not None and now - self._at < ttl:
                return self._value
        v = current_version(db)
        with self._lock:
            self._value, self._at = v, now
        return v

    def invalidate(self) -> None:
        with self._lock:
            self._at = 0.0


version_cache = _VersionCache()


def cached_version(db: Session) -> int:
    """當前詞典版本號（帶 TTL 緩存），作為引擎調用的 lexicon_version。"""
    return version_cache.get(db)


def snapshot(db: Session) -> dict[str, Any]:
    """已發布術語與別名的完整快照，供引擎構建詞典。"""
    version = current_version(db)
    terms = db.scalars(select(Term).where(Term.status == "published")).unique().all()
    bindings = (
        db.scalars(
            select(AliasBinding)
            .join(Term, Term.id == AliasBinding.term_id)
            .where(AliasBinding.status == "published", Term.status == "published")
        )
        .unique()
        .all()
    )
    domains = dict(db.execute(select(BusinessDomain.code, BusinessDomain.id)).all())
    return {
        "version": version,
        "domains": domains,
        "terms": [
            {
                "id": t.id,
                "code": t.code,
                "name": t.name,
                "name_en": t.name_en,
                "term_type": t.term_type,
                "domain_id": t.domain_id,
                "domain_code": t.domain.code,
                "subject_path": t.subject.path if t.subject else None,
                "definition": t.definition,
            }
            for t in terms
        ],
        "aliases": [
            {
                "term_id": b.term_id,
                "text_norm": b.alias.text_norm,
                "alias_type": b.alias_type,
                "scope_domain_id": b.scope_domain_id,
                "weight": b.weight,
                "binding_id": b.id,
            }
            for b in bindings
        ],
    }
