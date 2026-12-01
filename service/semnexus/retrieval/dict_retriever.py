"""詞典召回：整句精確 → 整句拼音 → 句內最長匹配。"""

from sqlalchemy.orm import Session

from semnexus.nlp.lexicon import LexEntry, Lexicon, TermMeta
from semnexus.nlp.text import has_cjk, to_pinyin
from semnexus.retrieval.base import DocHit, PreparedQuery, SearchFilter


def term_passes(meta: TermMeta, f: SearchFilter) -> bool:
    if f.domain_ids is not None and meta.domain_id not in f.domain_ids:
        return False
    if f.term_types and meta.term_type not in f.term_types:
        return False
    if f.subject_path:
        p = meta.subject_path or ""
        if p != f.subject_path and not p.startswith(f.subject_path + "."):
            return False
    return True


class DictRetriever:
    name = "dict"

    def __init__(self, lexicon: Lexicon):
        self.lex = lexicon

    def _hits(self, entries: list[LexEntry], score: float, f: SearchFilter) -> list[DocHit]:
        out = []
        for e in sorted(entries, key=lambda e: -e.weight):
            meta = self.lex.terms.get(e.term_id)
            if meta and term_passes(meta, f):
                kind = "alias" if e.method == "alias_exact" else "term_name"
                out.append(DocHit(e.term_id, self.name, score, kind, e.surface))
        return out

    def retrieve(self, session: Session, q: PreparedQuery, f: SearchFilter, k: int) -> list[DocHit]:
        text = q.norm.strip()
        hits = self._hits(self.lex.entries(text), 1.0, f)
        if not hits and has_cjk(text):
            hits = self._hits(self.lex.by_pinyin.get(to_pinyin(text), []), 0.8, f)
        # 句內匹配：查詢包含多個詞時（如「大客gmv」）
        i = 0
        while i < len(text):
            lengths = self.lex.match_lengths(text, i)
            if lengths and lengths[-1] < len(text):
                L = lengths[-1]
                hits.extend(self._hits(self.lex.entries(text[i : i + L]), 0.6, f))
                i += L
            else:
                i += 1
        return hits[:k]
