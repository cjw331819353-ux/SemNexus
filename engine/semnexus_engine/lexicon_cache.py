"""詞典緩存：按版本號從平台核心拉取已發布的術語與別名，構建內存詞典並同步給分詞器。

快照格式（GET {core_url}/internal/v1/lexicon，由核心提供）：
{
  "version": 12,
  "domains": {"ecommerce": 2, ...},
  "terms":   [{"id", "code", "name", "name_en", "term_type", "domain_id", "domain_code",
               "subject_path", "definition"}],
  "aliases": [{"term_id", "text_norm", "alias_type", "scope_domain_id", "weight", "binding_id"}]
}
"""

import logging
import threading
from collections.abc import Callable
from functools import lru_cache
from typing import Any

import httpx

from semnexus_engine.config import get_settings
from semnexus_engine.nlp.lexicon import LexEntry, Lexicon, TermMeta
from semnexus_engine.nlp.text import normalize_text
from semnexus_engine.nlp.tokenizer import Tokenizer, get_tokenizer

log = logging.getLogger(__name__)

SnapshotFetcher = Callable[[], dict[str, Any]]


class LexiconUnavailable(Exception):
    """無法從核心獲取詞典快照。"""


def build_lexicon(snapshot: dict[str, Any]) -> Lexicon:
    """把核心返回的快照轉成內存詞典；術語名在這裡歸一化（別名在核心入庫時已歸一化）。"""
    terms = [
        TermMeta(
            id=t["id"],
            code=t["code"],
            name=t["name"],
            term_type=t["term_type"],
            domain_id=t["domain_id"],
            domain_code=t["domain_code"],
            subject_path=t.get("subject_path"),
            definition=t.get("definition"),
        )
        for t in snapshot.get("terms", [])
    ]
    entries: list[LexEntry] = []
    for t in snapshot.get("terms", []):
        for name in filter(None, (t.get("name"), t.get("name_en"))):
            entries.append(LexEntry(t["id"], normalize_text(name), "term_name"))
    for a in snapshot.get("aliases", []):
        entries.append(
            LexEntry(
                term_id=a["term_id"],
                surface=a["text_norm"] if "text_norm" in a else normalize_text(a["text"]),
                method="alias_exact",
                alias_type=a.get("alias_type"),
                scope_domain_id=a.get("scope_domain_id"),
                weight=a.get("weight", 1.0),
                binding_id=a.get("binding_id"),
                locale=a.get("locale", "zh"),
                ambiguous=a.get("ambiguous", False),
                clarification=a.get("clarification"),
            )
        )
    return Lexicon(int(snapshot["version"]), terms, entries, snapshot.get("domains", {}))


def http_fetcher(release_id: int | None = None) -> dict[str, Any]:
    """從核心內部接口拉取快照（需要 internal token）。"""
    s = get_settings()
    try:
        resp = httpx.get(
            f"{s.core_url.rstrip('/')}/internal/v1/lexicon",
            headers={"X-Internal-Token": s.internal_token},
            params={"release_id": release_id} if release_id is not None else {},
            timeout=s.lexicon_fetch_timeout,
        )
        resp.raise_for_status()
        return resp.json()
    except httpx.HTTPError as e:
        raise LexiconUnavailable(f"拉取詞典失敗：{e}") from e


class LexiconCache:
    """線程安全的詞典緩存。請求攜帶核心當前版本號，落後時才重新拉取。"""

    def __init__(self, fetcher: SnapshotFetcher = http_fetcher):
        self._fetch = fetcher
        self._lex: Lexicon | None = None
        self._lock = threading.Lock()

    @property
    def current(self) -> Lexicon | None:
        return self._lex

    def get(self, version: int) -> Lexicon:
        """返回版本不低於 version 的詞典；version<=0 表示使用當前緩存（沒有則拉取）。"""
        lex = self._lex
        if lex is not None and (version <= 0 or lex.version >= version):
            return lex
        with self._lock:
            lex = self._lex
            if lex is not None and (version <= 0 or lex.version >= version):
                return lex
            new = build_lexicon(self._fetch())
            get_tokenizer().sync(new.words())  # 讓分詞器認識新的業務詞
            if lex is None or new.version >= lex.version:
                self._lex = new
                log.info("lexicon loaded: version=%s entries=%s", new.version, len(new))
            return self._lex  # type: ignore[return-value]


@lru_cache(maxsize=2)
def release_dictionary(release_id: int) -> tuple[Lexicon, Tokenizer]:
    """為不可變發布建立獨立的詞典與分詞器，限制常駐數量以控制 jieba 的記憶體用量。"""
    lex = build_lexicon(http_fetcher(release_id))
    tokenizer = Tokenizer()
    tokenizer.sync(lex.words())
    return lex, tokenizer
