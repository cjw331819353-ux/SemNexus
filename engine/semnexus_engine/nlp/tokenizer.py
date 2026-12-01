"""jieba 分詞封裝：加載術語詞典，保證「拉新」「動銷」等業務詞不會被切碎。"""

import logging
import re
import threading
from collections.abc import Iterable
from functools import lru_cache

import jieba

jieba.setLogLevel(logging.WARNING)

_WORD = re.compile(r"\w", re.UNICODE)
STOPWORDS = frozenset(
    [
        "的",
        "了",
        "吗",
        "呢",
        "啊",
        "吧",
        "呀",
        "么",
        "是",
        "在",
        "和",
        "与",
        "及",
        "把",
        "被",
        "就",
        "都",
        "也",
        "还",
        "给",
        "对",
        "从",
        "向",
        "而",
        "或",
        "并",
        "很",
        "太",
        "更",
        "最",
        "所",
        "之",
        "其",
        "这",
        "那",
        "个",
        "些",
        "有",
    ]
)


class Tokenizer:
    def __init__(self) -> None:
        self._tk = jieba.Tokenizer()
        self._words: set[str] = set()
        self._lock = threading.Lock()

    def sync(self, words: Iterable[str]) -> int:
        """把詞典中新增的詞加入 jieba，返回新增數量。"""
        new = [w for w in words if w not in self._words and len(w) >= 2 and not re.search(r"\s", w)]
        if not new:
            return 0
        with self._lock:
            for w in new:
                self._tk.add_word(w)
                self._words.add(w)
        return len(new)

    def search_tokens(self, text: str) -> list[str]:
        """檢索用分詞（細粒度 + 長詞），去停用詞與純標點。"""
        out: list[str] = []
        for w in self._tk.cut_for_search(text):
            w = w.strip()
            if w and _WORD.search(w) and w not in STOPWORDS:
                out.append(w)
        return out

    def tokenize(self, text: str) -> list[tuple[str, int, int]]:
        """帶位置的分詞，(word, start, end)。"""
        return [(w, s, e) for w, s, e in self._tk.tokenize(text)]


@lru_cache(maxsize=1)
def get_tokenizer() -> Tokenizer:
    return Tokenizer()
