from functools import lru_cache

from pydantic_settings import BaseSettings, SettingsConfigDict


class Settings(BaseSettings):
    model_config = SettingsConfigDict(env_prefix="SEMNEXUS_", env_file=".env", extra="ignore")

    # 基礎
    database_url: str = "postgresql+psycopg://semnexus:semnexus@localhost:5432/semnexus"
    host: str = "0.0.0.0"
    port: int = 8000
    # "key:role[:name],..."；role ∈ reader / writer / reviewer / admin
    api_keys: str = "dev-admin-key:admin:dev-admin"
    timezone: str = "Asia/Shanghai"
    common_domain_code: str = "common"

    # Embedding
    embedding_provider: str = "hash"  # hash | openai
    embedding_model: str = "bge-m3"
    embedding_dim: int = 1024
    embedding_base_url: str | None = None
    embedding_api_key: str | None = None
    embedding_timeout: float = 10.0

    # 索引
    index_sync: bool = True
    lexicon_refresh_seconds: float = 2.0
    vector_iterative_scan: bool = True

    # 檢索與融合
    rrf_k: int = 60
    weight_dict: float = 1.5
    weight_bm25: float = 1.0
    weight_vector: float = 1.0
    per_channel_k: int = 50
    common_domain_boost: float = 0.9

    # 歸一化
    auto_accept_threshold: float = 0.85
    auto_accept_margin: float = 0.15
    hybrid_min_score: float = 0.5
    vector_min_sim: float = 0.6
    max_hybrid_spans: int = 5

    @property
    def api_key_map(self) -> dict[str, tuple[str, str]]:
        """api_key -> (role, name)"""
        out: dict[str, tuple[str, str]] = {}
        for item in filter(None, (s.strip() for s in self.api_keys.split(","))):
            parts = item.split(":")
            key, role = parts[0], parts[1] if len(parts) > 1 else "reader"
            name = parts[2] if len(parts) > 2 else f"key-{key[:4]}"
            out[key] = (role, name)
        return out


@lru_cache
def get_settings() -> Settings:
    return Settings()
