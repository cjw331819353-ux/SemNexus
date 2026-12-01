from collections.abc import Callable, Sequence

from sqlalchemy.orm import Session

from semnexus.retrieval.base import FusedHit, PreparedQuery, Retriever, SearchFilter
from semnexus.retrieval.fusion import rrf_fuse


def calibrate(hits: list[FusedHit]) -> list[FusedHit]:
    """RRF 只看排名：只有向量通道命中時，第 1 名總是滿分，哪怕語義並不相關。
    對沒有任何字面命中（詞典 / BM25）的結果，用向量相似度折算，讓 score 具備絕對含義（< 0.5 = 弱相關）。"""
    for h in hits:
        if not h.lexical:
            h.score = round(h.score * max(0.0, h.vector_sim or 0.0), 4)
    return sorted(hits, key=lambda h: (-h.score, h.term_id))


class Reranker:
    """重排接口（P1 接入 bge-reranker）。默認不做任何事。"""

    def rerank(self, q: PreparedQuery, hits: list[FusedHit]) -> list[FusedHit]:
        return hits


class HybridSearcher:
    def __init__(
        self,
        retrievers: Sequence[Retriever],
        weights: dict[str, float],
        rrf_k: int = 60,
        per_channel_k: int = 50,
        reranker: Reranker | None = None,
    ):
        self.retrievers = retrievers
        self.weights = weights
        self.rrf_k = rrf_k
        self.per_channel_k = per_channel_k
        self.reranker = reranker or Reranker()

    def search(
        self,
        session: Session,
        q: PreparedQuery,
        f: SearchFilter,
        boosts_fn: Callable[[set[int]], dict[int, float]] | None = None,
        rerank: bool = False,
    ) -> list[FusedHit]:
        results = {r.name: r.retrieve(session, q, f, self.per_channel_k) for r in self.retrievers}
        term_ids = {h.term_id for hits in results.values() for h in hits}
        # 一次性批量計算加權（例如按術語所屬業務域），避免逐個查詢
        boosts = boosts_fn(term_ids) if boosts_fn and term_ids else None
        fused = calibrate(rrf_fuse(results, self.weights, self.rrf_k, boosts))
        return self.reranker.rerank(q, fused) if rerank else fused
