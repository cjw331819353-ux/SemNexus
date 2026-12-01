"""智能語義引擎的 gRPC 客戶端（核心側）。

- 所有引擎調用都經過這裡：統一超時、錯誤映射（不可用 → 503，參數錯誤 → 422）。
- 查詢向量在核心做進程內 LRU 緩存，減少重複的 Embed 調用。
- 契約見 proto/semnexus_proto/engine/v1/engine.proto。
"""

import threading
from collections import OrderedDict
from collections.abc import Iterable, Sequence
from functools import lru_cache

import grpc

from semnexus.config import get_settings
from semnexus.domain.errors import Invalid, Unavailable
from semnexus_proto.engine.v1 import engine_pb2 as pb
from semnexus_proto.engine.v1 import engine_pb2_grpc as pb_grpc

_MAX_MSG = 32 * 1024 * 1024


class EngineClient:
    """對 EngineService 的薄封裝；方法返回 proto 消息或簡單 Python 值。"""

    def __init__(self, addr: str, timeout: float):
        self.addr = addr
        self.timeout = timeout
        self._channel = grpc.insecure_channel(
            addr,
            options=[
                ("grpc.max_receive_message_length", _MAX_MSG),
                ("grpc.max_send_message_length", _MAX_MSG),
            ],
        )
        self._stub = pb_grpc.EngineServiceStub(self._channel)
        self._vec_cache: OrderedDict[str, list[float]] = OrderedDict()
        self._vec_lock = threading.Lock()

    def _call(self, method: str, request, timeout: float | None = None):
        """調用 RPC 並把 gRPC 錯誤轉成平台錯誤。"""
        try:
            return getattr(self._stub, method)(request, timeout=timeout or self.timeout)
        except grpc.RpcError as e:
            code = e.code() if hasattr(e, "code") else None
            detail = e.details() if hasattr(e, "details") else str(e)
            if code == grpc.StatusCode.INVALID_ARGUMENT:
                raise Invalid(detail) from e
            name = code.name if code else "UNKNOWN"
            raise Unavailable(f"智能語義引擎不可用（{self.addr}，{name}）：{detail}") from e

    # ---------------- 文本與向量 ----------------
    def analyze(
        self, texts: Sequence[str], lexicon_version: int, with_pinyin: bool = False
    ) -> list[pb.Analysis]:
        """歸一化 + 檢索分詞（+ 拼音）。lexicon_version < 0 表示不需要詞典。"""
        if not texts:
            return []
        req = pb.AnalyzeRequest(
            texts=list(texts), lexicon_version=lexicon_version, with_pinyin=with_pinyin
        )
        return list(self._call("Analyze", req).items)

    def embed(self, texts: Sequence[str]) -> tuple[list[list[float]], str, int]:
        """批量向量化，返回 (向量, 模型名, 維度)。不使用緩存（用於索引寫入）。"""
        if not texts:
            return [], "", 0
        r = self._call("Embed", pb.EmbedRequest(texts=list(texts)))
        return [list(v.values) for v in r.vectors], r.model, r.dim

    def embed_queries(self, texts: Sequence[str]) -> list[list[float]]:
        """查詢向量：命中進程內 LRU 的直接返回，其餘一次批量請求。"""
        out: dict[str, list[float]] = {}
        with self._vec_lock:
            for t in texts:
                if t in self._vec_cache:
                    self._vec_cache.move_to_end(t)
                    out[t] = self._vec_cache[t]
        missing = list(dict.fromkeys(t for t in texts if t not in out))
        if missing:
            vecs, _, _ = self.embed(missing)
            with self._vec_lock:
                for t, v in zip(missing, vecs, strict=True):
                    out[t] = v
                    self._vec_cache[t] = v
                while len(self._vec_cache) > 4096:
                    self._vec_cache.popitem(last=False)
        return [out[t] for t in texts]

    # ---------------- 詞典與歸一化 ----------------
    def dict_search(
        self,
        query: str,
        *,
        domain_ids: Iterable[int] | None,
        subject_path: str | None,
        term_types: Iterable[str] | None,
        limit: int,
        lexicon_version: int,
    ) -> list[pb.DocHit]:
        f = pb.TermFilter(
            has_domain_filter=domain_ids is not None,
            domain_ids=list(domain_ids or []),
            subject_path=subject_path or "",
            term_types=list(term_types or []),
        )
        req = pb.DictSearchRequest(
            query=query, filter=f, limit=limit, lexicon_version=lexicon_version
        )
        return list(self._call("DictSearch", req).hits)

    def extract(self, text: str, today: str, lexicon_version: int) -> pb.ExtractResponse:
        return self._call(
            "Extract", pb.ExtractRequest(text=text, today=today, lexicon_version=lexicon_version)
        )

    def rank(
        self,
        entities: Sequence[pb.Entity],
        fallback_results: Sequence[pb.FallbackResult],
        request_domain_ids: Iterable[int],
        lexicon_version: int,
    ) -> pb.RankResponse:
        req = pb.RankRequest(
            entities=list(entities),
            fallback_results=list(fallback_results),
            request_domain_ids=list(request_domain_ids),
            lexicon_version=lexicon_version,
        )
        return self._call("Rank", req)

    def status(self, timeout: float = 1.0) -> pb.StatusResponse:
        return self._call("Status", pb.StatusRequest(), timeout=timeout)


@lru_cache(maxsize=1)
def get_engine() -> EngineClient:
    """進程內共享的引擎客戶端（gRPC channel 線程安全，可複用）。"""
    s = get_settings()
    return EngineClient(s.engine_addr, s.engine_timeout)
