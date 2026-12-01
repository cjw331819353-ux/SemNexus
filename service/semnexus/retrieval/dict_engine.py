"""詞典召回通道（核心側適配器）：真正的詞典匹配在智能語義引擎中完成，這裡只負責調用。"""

from collections.abc import Callable

from sqlalchemy.orm import Session

from semnexus.retrieval.base import DocHit, PreparedQuery, SearchFilter

DictLookup = Callable[[str, SearchFilter, int], list[DocHit]]


class EngineDictRetriever:
    """把引擎的 DictSearch 包裝成與 BM25 / 向量相同的 Retriever 接口。"""

    name = "dict"

    def __init__(self, lookup: DictLookup):
        self.lookup = lookup

    def retrieve(self, session: Session, q: PreparedQuery, f: SearchFilter, k: int) -> list[DocHit]:
        """用原始查詢調用引擎（引擎內部歸一化），返回詞典命中。"""
        return self.lookup(q.raw, f, k)
