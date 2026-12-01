"""語義歸一化管線（純邏輯，不訪問數據庫；檢索能力以 search_fn 注入，便於單測）。

預處理 → 規則（時間）→ 詞典最長匹配 → 拼音容錯 → 混合召回 → 消歧
"""

from collections.abc import Callable
from dataclasses import dataclass, field
from datetime import date

from semnexus.nlp.lexicon import Lexicon
from semnexus.nlp.text import has_cjk, is_ascii_word_char, normalize_text, to_pinyin
from semnexus.nlp.tokenizer import Tokenizer
from semnexus.normalize.disambiguate import Candidate, decide, rank_candidates
from semnexus.normalize.rules import RuleMatch, find_time_expressions

_PUNCT = set("，。！？、；：,.!?;:'\"()（）[]【】 \t\n")
_EDGE_TRIM = set(
    "的了吗呢啊吧呀么是在和与及把被就都也还给对从向而或并很太更最所之其这那个些有"
    "，。！？、；：,.!?;:'\"()（）[]【】 \t\n"
)


@dataclass(slots=True)
class HybridCandidate:
    term_id: int
    score: float
    lexical: bool
    vector_sim: float | None = None


SearchFn = Callable[[str], list[HybridCandidate]]


@dataclass(slots=True)
class Entity:
    start: int
    end: int
    text: str
    method: str
    candidates: list[Candidate] = field(default_factory=list)
    rule: RuleMatch | None = None
    status: str = "accepted"

    @property
    def confidence(self) -> float:
        if self.rule is not None:
            return 0.99
        return self.candidates[0].score if self.candidates else 0.0


@dataclass(slots=True)
class PipelineResult:
    norm: str
    entities: list[Entity]
    unmatched: list[tuple[int, int, str]]


class NormalizePipeline:
    def __init__(
        self,
        lexicon: Lexicon,
        tokenizer: Tokenizer,
        search_fn: SearchFn | None = None,
        *,
        auto_threshold: float = 0.85,
        margin: float = 0.15,
        hybrid_min_score: float = 0.5,
        vector_min_sim: float = 0.6,
        max_hybrid_spans: int = 5,
        common_domain_id: int | None = None,
    ):
        self.lex = lexicon
        self.tok = tokenizer
        self.search_fn = search_fn
        self.auto_threshold = auto_threshold
        self.margin = margin
        self.hybrid_min_score = hybrid_min_score
        self.vector_min_sim = vector_min_sim
        self.max_hybrid_spans = max_hybrid_spans
        self.common_domain_id = common_domain_id

    # ---------- helpers ----------
    def _longest(self, norm: str, i: int, covered: list[bool]) -> int:
        for L in reversed(self.lex.match_lengths(norm, i)):
            j = i + L
            if any(covered[i:j]):
                continue
            if is_ascii_word_char(norm[i]) and i > 0 and is_ascii_word_char(norm[i - 1]):
                continue
            if is_ascii_word_char(norm[j - 1]) and j < len(norm) and is_ascii_word_char(norm[j]):
                continue
            return L
        return 0

    @staticmethod
    def _uncovered(covered: list[bool]) -> list[tuple[int, int]]:
        spans, start = [], None
        for i, c in enumerate(covered + [True]):
            if not c and start is None:
                start = i
            elif c and start is not None:
                spans.append((start, i))
                start = None
        return spans

    @staticmethod
    def _split_punct(norm: str, spans: list[tuple[int, int]]) -> list[tuple[int, int]]:
        """未覆蓋片段按標點再切開，避免把兩個小句當成一個候選。"""
        out: list[tuple[int, int]] = []
        for s, e in spans:
            start = s
            for i in range(s, e + 1):
                if i == e or norm[i] in _PUNCT:
                    if i > start:
                        out.append((start, i))
                    start = i + 1
        return out

    @staticmethod
    def _trim(norm: str, s: int, e: int) -> tuple[int, int]:
        while s < e and norm[s] in _EDGE_TRIM:
            s += 1
        while e > s and norm[e - 1] in _EDGE_TRIM:
            e -= 1
        return s, e

    def _cands(self, entries, method: str | None = None) -> list[Candidate]:
        return [
            Candidate(
                term_id=e.term_id,
                method=method or e.method,
                term_domain_id=self.lex.terms[e.term_id].domain_id,
                scope_domain_id=e.scope_domain_id,
                weight=e.weight,
            )
            for e in entries
            if e.term_id in self.lex.terms
        ]

    # ---------- main ----------
    def run(self, text: str, req_domain_ids: set[int], today: date) -> PipelineResult:
        norm = normalize_text(text)
        n = len(norm)
        covered = [False] * n
        entities: list[Entity] = []
        unmatched: list[tuple[int, int, str]] = []

        def cover(s: int, e: int) -> None:
            for k in range(s, e):
                covered[k] = True

        # 1) 規則
        for r in find_time_expressions(norm, today):
            entities.append(Entity(r.start, r.end, text[r.start : r.end], "rule", rule=r))
            cover(r.start, r.end)

        # 2) 詞典最長匹配
        i = 0
        while i < n:
            L = 0 if covered[i] else self._longest(norm, i, covered)
            if not L:
                i += 1
                continue
            cands = self._cands(self.lex.entries(norm[i : i + L]))
            if cands:
                entities.append(Entity(i, i + L, text[i : i + L], cands[0].method, cands))
                cover(i, i + L)
            i += L

        # 3) 拼音容錯（同音錯字）：在未覆蓋的中文片段上做 2~6 字滑窗，取最長的同音命中
        for s, e in self._uncovered(covered):
            i = s
            while i < e:
                hit = 0
                for L in range(min(6, e - i), 1, -1):
                    w = norm[i : i + L]
                    if all(has_cjk(c) for c in w) and to_pinyin(w) in self.lex.by_pinyin:
                        cands = self._cands(self.lex.by_pinyin[to_pinyin(w)], "fuzzy")
                        if cands:
                            entities.append(Entity(i, i + L, text[i : i + L], "fuzzy", cands))
                            cover(i, i + L)
                            hit = L
                            break
                i += hit or 1

        # 4) 混合召回兜底
        budget = self.max_hybrid_spans
        for s, e in self._split_punct(norm, self._uncovered(covered)):
            s, e = self._trim(norm, s, e)
            phrase = norm[s:e]
            if e - s < 2 or not any(ch.isalnum() for ch in phrase):
                continue
            hits: list[HybridCandidate] = []
            if self.search_fn and budget > 0:
                budget -= 1
                hits = [
                    h
                    for h in self.search_fn(phrase)
                    if h.term_id in self.lex.terms
                    and h.score >= self.hybrid_min_score
                    and (h.lexical or (h.vector_sim or 0.0) >= self.vector_min_sim)
                ][:3]
            if hits:
                cands = [
                    Candidate(
                        h.term_id,
                        "hybrid",
                        self.lex.terms[h.term_id].domain_id,
                        base=round(h.score * 0.85, 4),
                    )
                    for h in hits
                ]
                entities.append(Entity(s, e, text[s:e], "hybrid", cands))
            else:
                unmatched.append((s, e, text[s:e]))

        entities.sort(key=lambda x: x.start)

        # 5) 消歧：先用無歧義實體確定上下文域，再對全部實體打分
        context: set[int] = set()
        for ent in entities:
            ids = {c.term_id for c in ent.candidates}
            if len(ids) == 1 and ent.candidates[0].term_domain_id != self.common_domain_id:
                context.add(ent.candidates[0].term_domain_id)
        for ent in entities:
            if ent.rule is not None:
                continue
            ent.candidates = rank_candidates(
                ent.candidates, req_domain_ids, context, self.common_domain_id
            )
            ent.status = decide(ent.candidates, self.auto_threshold, self.margin)
            if ent.candidates:
                ent.method = ent.candidates[0].method

        return PipelineResult(norm, entities, unmatched)
