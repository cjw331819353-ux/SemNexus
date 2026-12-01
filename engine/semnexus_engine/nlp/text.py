"""文本預處理：繁→簡、全角→半角、小寫。保證輸出與輸入**等長**，以便 span 直接映射回原文。"""

import re
from functools import lru_cache

from opencc import OpenCC
from pypinyin import lazy_pinyin

_CJK = re.compile(r"[㐀-䶿一-鿿豈-﫿]")
_ASCII_WORD = re.compile(r"[a-z0-9]")


@lru_cache(maxsize=1)
def _t2s() -> OpenCC:
    return OpenCC("t2s")


def _half(ch: str) -> str:
    o = ord(ch)
    if o == 0x3000:
        return " "
    if 0xFF01 <= o <= 0xFF5E:
        return chr(o - 0xFEE0)
    return ch


def _lower(ch: str) -> str:
    low = ch.lower()
    return low if len(low) == 1 else ch


def normalize_text(text: str) -> str:
    s = "".join(_lower(_half(c)) for c in text)
    if not _CJK.search(s):
        return s
    conv = _t2s().convert(s)
    if len(conv) != len(s):  # 詞組級轉換改變了長度時退回逐字轉換
        out = []
        for c in s:
            cc = _t2s().convert(c)
            out.append(cc if len(cc) == 1 else c)
        conv = "".join(out)
    return conv


def has_cjk(text: str) -> bool:
    return bool(_CJK.search(text))


def is_ascii_word_char(ch: str) -> bool:
    return bool(_ASCII_WORD.fullmatch(ch))


def to_pinyin(text: str) -> str:
    return "".join(lazy_pinyin(text)).lower()
