from semnexus.retrieval.base import DocHit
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


def test_calibrate_vector_only_hits():
    from semnexus.retrieval.hybrid import calibrate

    res = {"vector": [h(1, "vector", 0.3), h(2, "vector", 0.2)], "bm25": [h(3, "bm25", 2.0)]}
    out = calibrate(rrf_fuse(res, {"vector": 1.0, "bm25": 1.0}))
    assert out[0].term_id == 3  # 有字面命中的不折算
    assert next(x for x in out if x.term_id == 1).score <= 0.3
