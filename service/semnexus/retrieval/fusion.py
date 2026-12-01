"""Reciprocal Rank Fusion（加權）+ 域加權。

score_raw(term) = Σ_c  w_c / (k + rank_c(term))
score(term)     = score_raw / Σ_{有結果的通道} w_c/(k+1) × boost(term)，截斷到 [0, 1]
"""

from semnexus.retrieval.base import ChannelMatch, DocHit, FusedHit


def rrf_fuse(
    results: dict[str, list[DocHit]],
    weights: dict[str, float],
    k: int = 60,
    boosts: dict[int, float] | None = None,
) -> list[FusedHit]:
    active = [c for c, hits in results.items() if hits]
    if not active:
        return []
    max_raw = sum(weights.get(c, 1.0) for c in active) / (k + 1)
    fused: dict[int, FusedHit] = {}
    for ch in active:
        w = weights.get(ch, 1.0)
        rank = 0
        for hit in results[ch]:  # 每路已按得分降序
            if hit.term_id in fused and ch in fused[hit.term_id].channels:
                continue  # 同一術語多文檔，只取最佳
            rank += 1
            fh = fused.setdefault(hit.term_id, FusedHit(hit.term_id))
            fh.raw += w / (k + rank)
            fh.channels[ch] = ChannelMatch(rank, hit.score, hit.doc_kind, hit.text)
    boosts = boosts or {}
    for fh in fused.values():
        fh.score = min(1.0, fh.raw / max_raw * boosts.get(fh.term_id, 1.0))
    return sorted(fused.values(), key=lambda h: (-h.score, h.term_id))
