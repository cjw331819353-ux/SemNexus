"""詞典召回通道（原核心 DictRetriever 的用例）。"""

from semnexus_engine.dictionary import TermFilter, dict_search


def test_dict_filters_domain(lexicon):
    assert {h.term_id for h in dict_search(lexicon, "大客", TermFilter(), 10)} == {11, 12}
    only_b2b = dict_search(lexicon, "大客", TermFilter(domain_ids={1, 3}), 10)
    assert [h.term_id for h in only_b2b] == [12]


def test_dict_inner_match_and_case(lexicon):
    ids = [h.term_id for h in dict_search(lexicon, "大客GMV", TermFilter(), 10)]
    assert 10 in ids and 11 in ids


def test_dict_pinyin_whole_query(lexicon):
    hits = dict_search(lexicon, "毛力", TermFilter(), 10)
    assert hits[0].term_id == 13 and hits[0].score == 0.8
