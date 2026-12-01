from datetime import date

from semnexus_engine.normalize.pipeline import HybridCandidate, NormalizePipeline

TODAY = date(2026, 12, 1)


def make(lexicon, tokenizer, search=None):
    return NormalizePipeline(lexicon, tokenizer, search, common_domain_id=1)


def by_text(result):
    return {e.text: e for e in result.entities}


def test_full_sentence_with_domain(lexicon, tokenizer):
    seen = []

    def search(phrase):
        seen.append(phrase)
        return [HybridCandidate(14, 0.9, lexical=False, vector_sim=0.7)] if "掉" in phrase else []

    r = make(lexicon, tokenizer, search).run("上個月大客的GMV掉了多少", {2}, TODAY)
    ents = by_text(r)
    assert ents["上個月"].rule.code == "time.last_month"
    # 電商域內「大客」→ 高價值客戶，B2B 的含義作為備選
    assert ents["大客"].candidates[0].term_id == 11
    assert ents["大客"].status == "accepted"
    assert ents["大客"].candidates[1].term_id == 12
    assert ents["GMV"].candidates[0].term_id == 10
    assert ents["掉了多少"].method == "hybrid"
    assert seen == ["掉了多少"]  # 「的」被裁掉，不觸發檢索


def test_ambiguous_without_domain_uses_context(lexicon, tokenizer):
    # 未指定域，但句中 GMV 屬電商 → 「大客」偏向電商含義
    r = make(lexicon, tokenizer).run("大客的gmv", set(), TODAY)
    e = by_text(r)["大客"]
    assert e.candidates[0].term_id == 11
    # 差距不足 margin → 需要確認
    assert e.status == "needs_confirmation"


def test_ascii_word_boundary(lexicon, tokenizer):
    r = make(lexicon, tokenizer).run("gmvx指标", set(), TODAY)
    assert all(e.text.lower() != "gmv" for e in r.entities)


def test_pinyin_fuzzy(lexicon, tokenizer):
    r = make(lexicon, tokenizer).run("毛力怎么样", {2}, TODAY)
    e = by_text(r)["毛力"]
    assert e.method == "fuzzy"
    assert e.candidates[0].term_id == 13
    assert e.status == "needs_confirmation"


def test_unmatched_and_vector_guard(lexicon, tokenizer):
    # 只有向量命中且相似度低 → 不採納，記為 unmatched
    search = lambda p: [HybridCandidate(14, 0.95, lexical=False, vector_sim=0.2)]  # noqa: E731
    r = make(lexicon, tokenizer, search).run("拉新效果", {2}, TODAY)
    assert r.entities == []
    assert [u[2] for u in r.unmatched] == ["拉新效果"]


def test_unmatched_split_by_punctuation(lexicon, tokenizer):
    r = make(lexicon, tokenizer).run("复购还行，动销要抓", {2}, TODAY)
    assert [u[2] for u in r.unmatched] == ["复购还行", "动销要抓"]


def test_question_words_are_not_searched(lexicon, tokenizer):
    seen = []

    def search(p):
        seen.append(p)
        return []

    r = make(lexicon, tokenizer, search).run("GMV是多少，拉新怎么样", {2}, TODAY)
    assert seen == ["拉新怎么样"]  # 「是多少」整段只是疑問詞，不檢索也不算未識別
    assert [u[2] for u in r.unmatched] == ["拉新怎么样"]
