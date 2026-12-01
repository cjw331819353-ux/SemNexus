"""引擎 gRPC 往返測試：進程內起服務，用內存快照代替向核心拉取詞典。"""

import grpc
import pytest

from semnexus_engine.lexicon_cache import LexiconCache, LexiconUnavailable
from semnexus_engine.server import build_server
from semnexus_engine.servicer import EngineServicer
from semnexus_proto.engine.v1 import engine_pb2 as pb
from semnexus_proto.engine.v1 import engine_pb2_grpc as pb_grpc


@pytest.fixture
def engine(snapshot):
    """返回 (stub, 調用計數)。快照版本可通過修改 snapshot['version'] 模擬發布。"""
    calls = {"fetch": 0}

    def fetch():
        calls["fetch"] += 1
        if snapshot.get("down"):
            raise LexiconUnavailable("core down")
        return snapshot

    server, port = build_server(EngineServicer(LexiconCache(fetch)), "127.0.0.1:0", 4)
    server.start()
    channel = grpc.insecure_channel(f"127.0.0.1:{port}")
    yield pb_grpc.EngineServiceStub(channel), calls
    channel.close()
    server.stop(None)


def test_status_without_lexicon(engine):
    stub, calls = engine
    st = stub.Status(pb.StatusRequest())
    assert st.lexicon_version == -1 and st.embedding_dim > 0
    assert calls["fetch"] == 0  # 健康檢查不觸發拉取


def test_analyze_uses_business_words(engine):
    stub, _ = engine
    r = stub.Analyze(
        pb.AnalyzeRequest(texts=["上個月大客的ＧＭＶ"], lexicon_version=7, with_pinyin=True)
    )
    item = r.items[0]
    assert item.normalized == "上个月大客的gmv"
    assert "大客" in item.tokens and item.has_cjk and item.pinyin.startswith("shanggeyue")
    assert r.lexicon_version == 7


def test_lexicon_refetched_only_when_behind(engine, snapshot):
    stub, calls = engine
    stub.Analyze(pb.AnalyzeRequest(texts=["x"], lexicon_version=7))
    stub.Analyze(pb.AnalyzeRequest(texts=["x"], lexicon_version=7))
    assert calls["fetch"] == 1
    snapshot["version"] = 8
    stub.Analyze(pb.AnalyzeRequest(texts=["x"], lexicon_version=8))
    assert calls["fetch"] == 2


def test_dict_search_filter(engine):
    stub, _ = engine
    f = pb.TermFilter(has_domain_filter=True, domain_ids=[1, 3])
    r = stub.DictSearch(pb.DictSearchRequest(query="大客", filter=f, limit=10, lexicon_version=7))
    assert [h.term_id for h in r.hits] == [12]


def test_extract_then_rank(engine):
    stub, _ = engine
    ex = stub.Extract(
        pb.ExtractRequest(text="上個月大客的GMV掉了多少", today="2026-12-01", lexicon_version=7)
    )
    assert [e.text for e in ex.entities] == ["上個月", "大客", "GMV"]
    assert ex.entities[0].rule.start == "2026-11-01"
    assert [s.normalized for s in ex.fallback] == ["掉了多少"]

    hit = pb.HybridHit(term_id=14, score=0.9, lexical=False, has_vector_sim=True, vector_sim=0.7)
    rk = stub.Rank(
        pb.RankRequest(
            entities=ex.entities,
            request_domain_ids=[2],
            lexicon_version=7,
            fallback_results=[pb.FallbackResult(span=ex.fallback[0], hits=[hit])],
        )
    )
    by_text = {e.text: e for e in rk.entities}
    assert by_text["大客"].candidates[0].term_id == 11 and by_text["大客"].status == "accepted"
    assert by_text["掉了多少"].method == "hybrid"
    assert by_text["上個月"].rule.code == "time.last_month" and by_text["上個月"].confidence == 0.99
    assert list(rk.unmatched) == []


def test_rank_drops_weak_hits(engine):
    stub, _ = engine
    ex = stub.Extract(pb.ExtractRequest(text="拉新效果", lexicon_version=7))
    weak = pb.HybridHit(term_id=14, score=0.95, lexical=False, has_vector_sim=True, vector_sim=0.2)
    rk = stub.Rank(
        pb.RankRequest(
            entities=ex.entities,
            lexicon_version=7,
            fallback_results=[pb.FallbackResult(span=ex.fallback[0], hits=[weak])],
        )
    )
    assert list(rk.entities) == [] and [u.text for u in rk.unmatched] == ["拉新效果"]


def test_core_unreachable(engine, snapshot):
    stub, _ = engine
    snapshot["down"] = True
    with pytest.raises(grpc.RpcError) as e:
        stub.Analyze(pb.AnalyzeRequest(texts=["x"], lexicon_version=7))
    assert e.value.code() == grpc.StatusCode.UNAVAILABLE


def test_embed_and_rerank(engine):
    stub, _ = engine
    r = stub.Embed(pb.EmbedRequest(texts=["高价值客户", "成交总额"]))
    assert len(r.vectors) == 2 and len(r.vectors[0].values) == r.dim
    rr = stub.Rerank(
        pb.RerankRequest(
            query="q", docs=[pb.RerankDoc(id=5, text="a"), pb.RerankDoc(id=6, text="b")]
        )
    )
    assert [s.id for s in rr.scores] == [5, 6]
