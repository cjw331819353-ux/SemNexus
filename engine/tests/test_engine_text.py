from semnexus_engine.nlp.embedding import HashEmbedder
from semnexus_engine.nlp.text import normalize_text, to_pinyin


def test_normalize_keeps_length_and_converts():
    src = "上個月大客的ＧＭＶ掉了多少"
    out = normalize_text(src)
    assert len(out) == len(src)
    assert out == "上个月大客的gmv掉了多少"


def test_pinyin():
    assert to_pinyin("毛利") == "maoli"
    assert to_pinyin("毛力") == "maoli"


def test_hash_embedder_similarity():
    e = HashEmbedder(256)
    a, b, c = e.embed(["高价值客户", "高价值用户", "库存周转天数"])
    cos = lambda x, y: sum(i * j for i, j in zip(x, y, strict=True))  # noqa: E731
    assert cos(a, b) > cos(a, c)
    assert abs(cos(a, a) - 1.0) < 1e-6
