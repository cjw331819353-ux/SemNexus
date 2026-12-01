from dataclasses import dataclass, field
from typing import Protocol

from sqlalchemy.orm import Session


@dataclass(slots=True)
class PreparedQuery:
    raw: str
    norm: str  # 歸一化文本
    tokens: list[str]  # 檢索分詞
    embedding: tuple[float, ...] | None = None


@dataclass(slots=True)
class SearchFilter:
    domain_ids: list[int] | None = None
    subject_path: str | None = None
    term_types: list[str] | None = None
    dataset_id: int | None = None


@dataclass(slots=True)
class DocHit:
    term_id: int
    channel: str
    score: float
    doc_kind: str
    text: str | None = None


@dataclass(slots=True)
class ChannelMatch:
    rank: int
    score: float
    doc_kind: str
    text: str | None = None


@dataclass(slots=True)
class FusedHit:
    term_id: int
    score: float = 0.0
    raw: float = 0.0
    channels: dict[str, ChannelMatch] = field(default_factory=dict)

    @property
    def vector_sim(self) -> float | None:
        m = self.channels.get("vector")
        return m.score if m else None

    @property
    def lexical(self) -> bool:
        return "dict" in self.channels or "bm25" in self.channels


class Retriever(Protocol):
    name: str

    def retrieve(
        self, session: Session, q: PreparedQuery, f: SearchFilter, k: int
    ) -> list[DocHit]: ...
