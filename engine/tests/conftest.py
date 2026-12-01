import pytest

from semnexus_engine.nlp.lexicon import LexEntry, Lexicon, TermMeta
from semnexus_engine.nlp.text import normalize_text

# 演示詞典：1=common, 2=ecommerce, 3=b2b
DOMAINS = {"common": 1, "ecommerce": 2, "b2b": 3}


def _meta(tid, code, name, ttype, did):
    dcode = {v: k for k, v in DOMAINS.items()}[did]
    return TermMeta(tid, code, name, ttype, did, dcode)


TERMS = [
    _meta(10, "gmv", "成交总额", "metric", 2),
    _meta(11, "high_value_customer", "高价值客户", "dim_value", 2),
    _meta(12, "key_account", "大客户(KA)", "dim_value", 3),
    _meta(13, "gross_profit", "毛利", "metric", 2),
    _meta(14, "mom_change", "环比变化", "concept", 1),
]


def _alias(tid, text, scope=None, weight=1.0):
    return LexEntry(tid, normalize_text(text), "alias_exact", "slang", scope, weight)


ENTRIES = [
    *[LexEntry(t.id, normalize_text(t.name), "term_name") for t in TERMS],
    _alias(10, "GMV"),
    _alias(10, "流水", scope=2),
    _alias(11, "大客", scope=2),
    _alias(12, "大客", scope=3),
    _alias(13, "毛利额"),
    _alias(14, "环比"),
]


@pytest.fixture(scope="session")
def lexicon() -> Lexicon:
    return Lexicon(1, TERMS, ENTRIES, DOMAINS)


@pytest.fixture(scope="session")
def tokenizer(lexicon):
    from semnexus_engine.nlp.tokenizer import Tokenizer

    tk = Tokenizer()
    tk.sync(lexicon.words())
    return tk


@pytest.fixture
def snapshot():
    """與上面演示詞典等價的核心快照（GET /internal/v1/lexicon 的格式）。"""
    return {
        "version": 7,
        "domains": DOMAINS,
        "terms": [
            {
                "id": t.id,
                "code": t.code,
                "name": t.name,
                "name_en": None,
                "term_type": t.term_type,
                "domain_id": t.domain_id,
                "domain_code": t.domain_code,
                "subject_path": None,
                "definition": None,
            }
            for t in TERMS
        ],
        "aliases": [
            {
                "term_id": e.term_id,
                "text_norm": e.surface,
                "alias_type": e.alias_type,
                "scope_domain_id": e.scope_domain_id,
                "weight": e.weight,
                "binding_id": i,
            }
            for i, e in enumerate(ENTRIES)
            if e.method == "alias_exact"
        ],
    }
