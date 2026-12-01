"""候選消歧打分。特徵：匹配方式、域匹配、別名權重、句內共現一致性。

TODO(P1)：加入歷史採納率特徵（feedback 表），權重用標註數據擬合。
"""

from dataclasses import dataclass, field

METHOD_BASE = {"term_name": 0.95, "alias_exact": 0.92, "fuzzy": 0.70}


@dataclass(slots=True)
class Candidate:
    term_id: int
    method: str  # term_name | alias_exact | fuzzy | hybrid
    term_domain_id: int
    base: float | None = None  # hybrid 時由檢索分數給出
    scope_domain_id: int | None = None
    weight: float = 1.0
    score: float = 0.0
    signals: dict[str, float] = field(default_factory=dict)


def score_candidate(
    c: Candidate,
    req_domain_ids: set[int],
    context_domain_ids: set[int],
    common_domain_id: int | None,
) -> float:
    s = c.base if c.base is not None else METHOD_BASE.get(c.method, 0.6)
    sig: dict[str, float] = {"base": s}
    if c.weight != 1.0:
        d = max(-0.1, min(0.1, 0.05 * (c.weight - 1.0)))
        s += d
        sig["weight"] = d
    if req_domain_ids:
        if c.scope_domain_id is not None and c.scope_domain_id in req_domain_ids:
            d = 0.05
        elif c.term_domain_id in req_domain_ids:
            d = 0.03
        elif c.term_domain_id == common_domain_id:
            d = 0.0
        else:
            d = -0.35
        if c.scope_domain_id is not None and c.scope_domain_id not in req_domain_ids:
            d -= 0.2  # 別名限定在其他域
        s += d
        sig["domain"] = d
    elif context_domain_ids and (
        c.term_domain_id in context_domain_ids or c.scope_domain_id in context_domain_ids
    ):
        s += 0.05
        sig["context"] = 0.05
    c.score = round(max(0.0, min(1.0, s)), 4)
    c.signals = sig
    return c.score


def rank_candidates(
    cands: list[Candidate],
    req_domain_ids: set[int],
    context_domain_ids: set[int],
    common_domain_id: int | None,
) -> list[Candidate]:
    best: dict[int, Candidate] = {}
    for c in cands:
        score_candidate(c, req_domain_ids, context_domain_ids, common_domain_id)
        if c.term_id not in best or c.score > best[c.term_id].score:
            best[c.term_id] = c
    return sorted(best.values(), key=lambda c: (-c.score, c.term_id))


def decide(ranked: list[Candidate], threshold: float, margin: float) -> str:
    if not ranked:
        return "unmatched"
    top = ranked[0].score
    second = ranked[1].score if len(ranked) > 1 else 0.0
    return "accepted" if top >= threshold and top - second >= margin else "needs_confirmation"
