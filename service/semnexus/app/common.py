from dataclasses import dataclass
from typing import Any

from sqlalchemy.orm import Session

from semnexus.domain.enums import ROLE_LEVEL
from semnexus.domain.errors import Forbidden
from semnexus.infra.orm import AuditLog, Outbox


@dataclass(frozen=True, slots=True)
class Principal:
    name: str
    role: str

    def has(self, role: str) -> bool:
        return ROLE_LEVEL.get(self.role, -1) >= ROLE_LEVEL[role]

    def require(self, role: str) -> None:
        if not self.has(role):
            raise Forbidden(f"需要 {role} 權限（當前 {self.role}）")


def audit(
    db: Session,
    actor: Principal | None,
    action: str,
    entity: str,
    entity_id: int | None,
    payload: dict[str, Any] | None = None,
) -> None:
    db.add(
        AuditLog(
            actor=actor.name if actor else None,
            action=action,
            entity=entity,
            entity_id=entity_id,
            payload=payload,
        )
    )


def enqueue_term(db: Session, term_id: int, event: str = "reindex") -> None:
    """寫入 outbox，由 indexer 異步（或請求內同步）刷新檢索文檔與詞典。"""
    db.add(Outbox(entity="term", entity_id=term_id, event=event))
