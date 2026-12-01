"""詞典召回通道（原 service/retrieval/dict_retriever.py，隨詞典遷入引擎）。

順序：整句精確匹配 → 整句拼音匹配 → 句內最長匹配；按調用方給出的業務域 / 主題域 / 類型過濾。
"""

from dataclasses import dataclass, field

from semnexus_engine.nlp.lexicon import LexEntry, Lexicon, TermMeta
from semnexus_engine.nlp.text import has_cjk, normalize_text, to_pinyin


@dataclass(slots=True)
class TermFilter:
    """術語過濾條件；domain_ids 為 None 表示不按業務域過濾。"""

    domain_ids: set[int] | None = None
    subject_path: str | None = None
    term_types: set[str] = field(default_factory=set)


@dataclass(slots=True)
class DictHit:
    term_id: int
    score: float
    doc_kind: str  # alias | term_name
    text: str
    ambiguous: bool = False
    clarification: str = ""


def term_passes(meta: TermMeta, f: TermFilter) -> bool:
    """判斷術語是否滿足過濾條件（主題域匹配整棵子樹）。"""
    if f.domain_ids is not None and meta.domain_id not in f.domain_ids:
        return False
    if f.term_types and meta.term_type not in f.term_types:
        return False
    if f.subject_path:
        p = meta.subject_path or ""
        if p != f.subject_path and not p.startswith(f.subject_path + "."):
            return False
    return True


def _hits(lex: Lexicon, entries: list[LexEntry], score: float, f: TermFilter) -> list[DictHit]:
    """把詞典條目轉成命中，權重高的別名排前面。"""
    out = []
    for e in sorted(entries, key=lambda e: -e.weight):
        meta = lex.terms.get(e.term_id)
        if meta and term_passes(meta, f):
            kind = "alias" if e.method == "alias_exact" else "term_name"
            ambiguous = e.ambiguous and score == 1.0 and (
                not e.scope_domain_id or not f.domain_ids or e.scope_domain_id in f.domain_ids
            )
            out.append(DictHit(e.term_id, score, kind, e.surface, ambiguous, e.clarification or ""))
    return out


def dict_search(lex: Lexicon, query: str, f: TermFilter, limit: int) -> list[DictHit]:
    """在詞典中查找查詢語句涉及的術語。"""
    text = normalize_text(query).strip()
    hits = _hits(lex, lex.entries(text), 1.0, f)
    if not hits and has_cjk(text):
        hits = _hits(lex, lex.by_pinyin.get(to_pinyin(text), []), 0.8, f)
    # 句內匹配：查詢包含多個詞時（如「大客gmv」）
    i = 0
    while i < len(text):
        lengths = lex.match_lengths(text, i)
        if lengths and lengths[-1] < len(text):
            L = lengths[-1]
            hits.extend(_hits(lex, lex.entries(text[i : i + L]), 0.6, f))
            i += L
        else:
            i += 1
    return hits[:limit]
