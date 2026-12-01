"""gRPC EngineService 實現：proto 消息 ↔ 引擎內部數據結構的轉換，以及錯誤到 gRPC 狀態碼的映射。"""

import logging
from datetime import date

import grpc

from semnexus_engine import __version__
from semnexus_engine.config import get_settings
from semnexus_engine.dictionary import TermFilter, dict_search
from semnexus_engine.lexicon_cache import LexiconCache, LexiconUnavailable, release_dictionary
from semnexus_engine.nlp.embedding import get_embedder
from semnexus_engine.nlp.lexicon import Lexicon
from semnexus_engine.nlp.text import has_cjk, normalize_text, to_pinyin
from semnexus_engine.nlp.tokenizer import Tokenizer, get_tokenizer
from semnexus_engine.normalize.disambiguate import Candidate
from semnexus_engine.normalize.pipeline import (
    Entity,
    FallbackSpan,
    HybridCandidate,
    NormalizePipeline,
)
from semnexus_engine.normalize.rules import RuleMatch
from semnexus_proto.engine.v1 import engine_pb2 as pb
from semnexus_proto.engine.v1 import engine_pb2_grpc as pb_grpc

log = logging.getLogger(__name__)


# ---------------- 轉換：內部 → proto ----------------
def _cand_to_pb(c: Candidate) -> pb.Candidate:
    return pb.Candidate(
        term_id=c.term_id,
        method=c.method,
        term_domain_id=c.term_domain_id,
        has_base=c.base is not None,
        base=c.base or 0.0,
        scope_domain_id=c.scope_domain_id or 0,
        weight=c.weight,
        score=c.score,
    )


def _entity_to_pb(e: Entity) -> pb.Entity:
    msg = pb.Entity(
        start=e.start,
        end=e.end,
        text=e.text,
        method=e.method,
        status=e.status,
        confidence=e.confidence,
        candidates=[_cand_to_pb(c) for c in e.candidates],
    )
    if e.rule is not None:
        r = e.rule.resolved
        msg.rule.CopyFrom(
            pb.RuleMatch(
                code=e.rule.code, name=e.rule.name, start=r["start"], end=r["end"], grain=r["grain"]
            )
        )
    return msg


def _span_to_pb(s: int, e: int, text: str, normalized: str = "") -> pb.Span:
    return pb.Span(start=s, end=e, text=text, normalized=normalized)


# ---------------- 轉換：proto → 內部 ----------------
def _cand_from_pb(c: pb.Candidate) -> Candidate:
    return Candidate(
        term_id=c.term_id,
        method=c.method,
        term_domain_id=c.term_domain_id,
        base=c.base if c.has_base else None,
        scope_domain_id=c.scope_domain_id or None,
        weight=c.weight or 1.0,
    )


def _entity_from_pb(e: pb.Entity) -> Entity:
    rule = None
    if e.HasField("rule"):
        rule = RuleMatch(
            e.start,
            e.end,
            e.text,
            e.rule.code,
            e.rule.name,
            {"start": e.rule.start, "end": e.rule.end, "grain": e.rule.grain},
        )
    return Entity(e.start, e.end, e.text, e.method, [_cand_from_pb(c) for c in e.candidates], rule)


class EngineServicer(pb_grpc.EngineServiceServicer):
    """引擎服務。lexicons 可注入（測試時用內存快照代替 HTTP 拉取）。"""

    def __init__(self, lexicons: LexiconCache | None = None):
        self.lexicons = lexicons or LexiconCache()
        self.settings = get_settings()

    # ---- 工具 ----
    def _dictionary(
        self, version: int, context: grpc.ServicerContext
    ) -> tuple[Lexicon | None, Tokenizer]:
        """取指定版本的詞典；核心不可達時返回 UNAVAILABLE。"""
        try:
            release = dict(context.invocation_metadata()).get("semnexus-release-id")
            if release is not None:
                return release_dictionary(int(release))
            lex = self.lexicons.get(version) if version >= 0 else self.lexicons.current
            return lex, get_tokenizer()
        except LexiconUnavailable as e:
            context.abort(grpc.StatusCode.UNAVAILABLE, str(e))
            raise  # abort 會拋出，這行只為類型檢查

    def _pipeline(self, lex: Lexicon, tokenizer: Tokenizer) -> NormalizePipeline:
        s = self.settings
        return NormalizePipeline(
            lex,
            tokenizer,
            None,
            auto_threshold=s.auto_accept_threshold,
            margin=s.auto_accept_margin,
            hybrid_min_score=s.hybrid_min_score,
            vector_min_sim=s.vector_min_sim,
            max_hybrid_spans=s.max_hybrid_spans,
            common_domain_id=lex.domains.get(s.common_domain_code),
        )

    # ---- RPC ----
    def Analyze(self, request, context):
        """歸一化 + 檢索分詞 + 拼音。分詞前確保詞典是最新版本（業務詞不被切碎）。"""
        # 只要歸一化 / 拼音時（version < 0）不拉取詞典，避免寫路徑依賴詞典可用
        lex, tok = self._dictionary(request.lexicon_version, context)
        items = []
        for t in request.texts:
            norm = normalize_text(t)
            cjk = has_cjk(norm)
            items.append(
                pb.Analysis(
                    text=t,
                    normalized=norm,
                    tokens=tok.search_tokens(norm),
                    has_cjk=cjk,
                    pinyin=to_pinyin(norm) if request.with_pinyin and cjk else "",
                )
            )
        return pb.AnalyzeResponse(items=items, lexicon_version=lex.version if lex else -1)

    def Embed(self, request, context):
        """批量向量化；模型錯誤返回 UNAVAILABLE。"""
        embedder = get_embedder()
        try:
            vecs = embedder.embed(list(request.texts))
        except Exception as e:  # 外部模型服務異常
            log.exception("embedding failed")
            context.abort(grpc.StatusCode.UNAVAILABLE, f"向量化失敗：{e}")
        return pb.EmbedResponse(
            vectors=[pb.Vector(values=v) for v in vecs], model=embedder.model, dim=embedder.dim
        )

    def DictSearch(self, request, context):
        lex, tokenizer = self._dictionary(request.lexicon_version, context)
        f = request.filter
        flt = TermFilter(
            domain_ids=set(f.domain_ids) if f.has_domain_filter else None,
            subject_path=f.subject_path or None,
            term_types=set(f.term_types),
        )
        hits = dict_search(lex, request.query, flt, request.limit or 50)
        return pb.DictSearchResponse(
            hits=[
                pb.DocHit(term_id=h.term_id, score=h.score, doc_kind=h.doc_kind, text=h.text,
                          ambiguous=h.ambiguous, clarification=h.clarification)
                for h in hits
            ]
        )

    def Extract(self, request, context):
        lex, tokenizer = self._dictionary(request.lexicon_version, context)
        try:
            today = date.fromisoformat(request.today) if request.today else date.today()
        except ValueError:
            context.abort(grpc.StatusCode.INVALID_ARGUMENT, f"today 不是 ISO 日期：{request.today}")
        ex = self._pipeline(lex, tokenizer).extract(request.text, today)
        return pb.ExtractResponse(
            normalized=ex.norm,
            entities=[_entity_to_pb(e) for e in ex.entities],
            fallback=[_span_to_pb(s.start, s.end, s.text, s.normalized) for s in ex.fallback],
            unmatched=[_span_to_pb(s, e, t) for s, e, t in ex.unmatched],
        )

    def Rank(self, request, context):
        lex, tokenizer = self._dictionary(request.lexicon_version, context)
        entities = [_entity_from_pb(e) for e in request.entities]
        fallback = [
            (
                FallbackSpan(r.span.start, r.span.end, r.span.text, r.span.normalized),
                [
                    HybridCandidate(
                        h.term_id, h.score, h.lexical, h.vector_sim if h.has_vector_sim else None
                    )
                    for h in r.hits
                ],
            )
            for r in request.fallback_results
        ]
        ranked, unmatched = self._pipeline(lex, tokenizer).rank(
            entities, fallback, set(request.request_domain_ids)
        )
        return pb.RankResponse(
            entities=[_entity_to_pb(e) for e in ranked],
            unmatched=[_span_to_pb(s, e, t) for s, e, t in unmatched],
        )

    def Rerank(self, request, context):
        """直通實現：保持輸入順序，分數線性遞減。P1 接入 bge-reranker。"""
        n = len(request.docs)
        return pb.RerankResponse(
            scores=[
                pb.RerankScore(id=d.id, score=round(1 - i / max(n, 1), 4))
                for i, d in enumerate(request.docs)
            ],
            model="passthrough",
        )

    def Status(self, request, context):
        lex = self.lexicons.current
        embedder = get_embedder()
        return pb.StatusResponse(
            version=__version__,
            lexicon_version=lex.version if lex else -1,
            lexicon_size=len(lex) if lex else 0,
            embedding_model=embedder.model,
            embedding_dim=embedder.dim,
        )
