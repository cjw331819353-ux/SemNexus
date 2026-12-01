"""Embedding 提供方。

- hash：開發 / 測試用的確定性字符 n-gram 哈希向量，無需模型，只具備字面相似能力；
- openai：任意 OpenAI 兼容 `/embeddings` 接口（TEI、vLLM、Xinference 部署的 bge-m3 等）。
"""

import hashlib
import math
from functools import lru_cache
from typing import Protocol

import httpx

from semnexus_engine.config import get_settings


class Embedder(Protocol):
    model: str
    dim: int

    def embed(self, texts: list[str]) -> list[list[float]]: ...


class HashEmbedder:
    def __init__(self, dim: int, model: str = "hash-ngram"):
        self.dim = dim
        self.model = model

    def _vec(self, text: str) -> list[float]:
        v = [0.0] * self.dim
        chars = [c for c in text if not c.isspace()]
        grams = [(c, 1.0) for c in chars] + [
            (chars[i] + chars[i + 1], 1.5) for i in range(len(chars) - 1)
        ]
        for g, w in grams:
            h = int.from_bytes(hashlib.blake2b(g.encode(), digest_size=8).digest(), "little")
            v[h % self.dim] += w if (h >> 63) & 1 else -w
        norm = math.sqrt(sum(x * x for x in v))
        if norm == 0:
            v[0] = 1.0
            return v
        return [x / norm for x in v]

    def embed(self, texts: list[str]) -> list[list[float]]:
        return [self._vec(t) for t in texts]


class OpenAICompatibleEmbedder:
    def __init__(self, base_url: str, model: str, dim: int, api_key: str | None, timeout: float):
        self.model = model
        self.dim = dim
        headers = {"Authorization": f"Bearer {api_key}"} if api_key else {}
        self._client = httpx.Client(base_url=base_url.rstrip("/"), headers=headers, timeout=timeout)

    def embed(self, texts: list[str]) -> list[list[float]]:
        if not texts:
            return []
        resp = self._client.post("/embeddings", json={"model": self.model, "input": texts})
        resp.raise_for_status()
        data = sorted(resp.json()["data"], key=lambda d: d["index"])
        vecs = [d["embedding"] for d in data]
        if vecs and len(vecs[0]) != self.dim:
            raise ValueError(f"embedding 維度 {len(vecs[0])} 與配置 {self.dim} 不一致")
        return vecs


@lru_cache(maxsize=1)
def get_embedder() -> Embedder:
    s = get_settings()
    if s.embedding_provider == "openai":
        if not s.embedding_base_url:
            raise ValueError("SEMNEXUS_EMBEDDING_BASE_URL 未配置")
        return OpenAICompatibleEmbedder(
            s.embedding_base_url,
            s.embedding_model,
            s.embedding_dim,
            s.embedding_api_key,
            s.embedding_timeout,
        )
    return HashEmbedder(s.embedding_dim)


@lru_cache(maxsize=4096)
def embed_query(text: str) -> tuple[float, ...]:
    """查詢向量進程內緩存（生產可換 Redis）。"""
    return tuple(get_embedder().embed([text])[0])
