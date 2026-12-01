"""內存詞典：術語名 + 已發布別名，支持最長匹配與拼音查找。純數據結構，不訪問數據庫。"""

from collections import defaultdict
from collections.abc import Iterable
from dataclasses import dataclass

from semnexus_engine.nlp.text import has_cjk, to_pinyin

_END = "\0"


@dataclass(frozen=True, slots=True)
class TermMeta:
    id: int
    code: str
    name: str
    term_type: str
    domain_id: int
    domain_code: str
    subject_path: str | None = None
    definition: str | None = None


@dataclass(frozen=True, slots=True)
class LexEntry:
    term_id: int
    surface: str  # 已歸一化的文本
    method: str  # term_name | alias_exact
    alias_type: str | None = None
    scope_domain_id: int | None = None
    weight: float = 1.0
    binding_id: int | None = None
    locale: str = "zh"
    ambiguous: bool = False
    clarification: str | None = None


class Lexicon:
    def __init__(
        self,
        version: int,
        terms: Iterable[TermMeta],
        entries: Iterable[LexEntry],
        domains: dict[str, int] | None = None,
    ):
        self.version = version
        self.terms: dict[int, TermMeta] = {t.id: t for t in terms}
        self.domains: dict[str, int] = dict(domains or {})
        self.by_surface: dict[str, list[LexEntry]] = defaultdict(list)
        self.by_pinyin: dict[str, list[LexEntry]] = defaultdict(list)
        self._trie: dict = {}
        for e in entries:
            if e.term_id not in self.terms or not e.surface.strip():
                continue
            if e not in self.by_surface[e.surface]:
                self.by_surface[e.surface].append(e)
            self._insert(e.surface)
            if has_cjk(e.surface) and len(e.surface) >= 2:
                self.by_pinyin[to_pinyin(e.surface)].append(e)

    @classmethod
    def empty(cls) -> "Lexicon":
        return cls(-1, [], [])

    def _insert(self, word: str) -> None:
        node = self._trie
        for ch in word:
            node = node.setdefault(ch, {})
        node[_END] = True

    def match_lengths(self, text: str, start: int) -> list[int]:
        """返回從 start 開始所有能匹配到的詞長（升序）。"""
        out: list[int] = []
        node = self._trie
        i = start
        while i < len(text) and text[i] in node:
            node = node[text[i]]
            i += 1
            if _END in node:
                out.append(i - start)
        return out

    def entries(self, surface: str) -> list[LexEntry]:
        return self.by_surface.get(surface, [])

    def words(self) -> set[str]:
        return set(self.by_surface)

    def __len__(self) -> int:
        return len(self.by_surface)
