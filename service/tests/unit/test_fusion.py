from semnexus.retrieval.base import DocHit, PreparedQuery, SearchFilter
from semnexus.retrieval.dict_retriever import DictRetriever
from semnexus.retrieval.fusion import rrf_fuse


def h(tid, ch, score=1.0, kind="alias"):
    return DocHit(tid, ch, score, kind)


def test_rrf_prefers_multi_channel_agreement():
    res = {
        "bm25": [h(1, "bm25"), h(2, "bm25")],
        "vector": [h(2, "vector", 0.9), h(3, "vector", 0.8)],
    }
    fused = rrf_fuse(res, {"bm25": 1.0, "vector": 1.0}, k=60)
    assert fused[0].term_id == 2
    assert set(fused[0].channels) == {"bm25", "vector"}
    assert 0 < fused[-1].score < fused[0].score <= 1.0


def test_rrf_dedupes_docs_of_same_term():
    res = {"bm25": [h(1, "bm25", kind="alias"), h(1, "bm25", kind="definition"), h(2, "bm25")]}
    fused = rrf_fuse(res, {"bm25": 1.0})
    assert fused[1].channels["bm25"].rank == 2  # term 2 是第 2 名而非第 3 名


def test_boost():
    res = {"bm25": [h(1, "bm25"), h(2, "bm25")]}
    fused = rrf_fuse(res, {"bm25": 1.0}, boosts={1: 0.5})
    assert fused[0].term_id == 2


def test_dict_retriever_filters_domain(lexicon):
    r = DictRetriever(lexicon)
    q = PreparedQuery("大客", "大客", ["大客"])
    all_hits = r.retrieve(None, q, SearchFilter(), 10)
    assert {x.term_id for x in all_hits} == {11, 12}
    only_b2b = r.retrieve(None, q, SearchFilter(domain_ids=[1, 3]), 10)
    assert [x.term_id for x in only_b2b] == [12]


def test_dict_retriever_inner_match(lexicon):
    q = PreparedQuery("大客gmv", "大客gmv", [])
    ids = [x.term_id for x in DictRetriever(lexicon).retrieve(None, q, SearchFilter(), 10)]
    assert 10 in ids and 11 in ids


def test_calibrate_vector_only_hits():
    from semnexus.retrieval.hybrid import calibrate

    res = {"vector": [h(1, "vector", 0.3), h(2, "vector", 0.2)], "bm25": [h(3, "bm25", 2.0)]}
    out = calibrate(rrf_fuse(res, {"vector": 1.0, "bm25": 1.0}))
    assert out[0].term_id == 3  # 有字面命中的不折算
    assert next(x for x in out if x.term_id == 1).score <= 0.3
