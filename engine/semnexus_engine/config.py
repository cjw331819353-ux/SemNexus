"""引擎配置（環境變量前綴 SEMNEXUS_）。

引擎不連數據庫：詞典通過核心的內部接口拉取（core_url + internal_token），
向量模型與歸一化閾值等「算法參數」只在這裡配置。
"""

from functools import lru_cache

from pydantic_settings import BaseSettings, SettingsConfigDict


class EngineSettings(BaseSettings):
    model_config = SettingsConfigDict(env_prefix="SEMNEXUS_", env_file=".env", extra="ignore")

    # 服務
    engine_host: str = "0.0.0.0"
    engine_port: int = 50051
    engine_workers: int = 16

    # 詞典來源：核心內部接口
    core_url: str = "http://localhost:8000"
    internal_token: str = ""
    lexicon_fetch_timeout: float = 10.0
    common_domain_code: str = "common"

    # Embedding
    embedding_provider: str = "hash"  # hash | openai
    embedding_model: str = "bge-m3"
    embedding_dim: int = 1024
    embedding_base_url: str | None = None
    embedding_api_key: str | None = None
    embedding_timeout: float = 10.0

    # 歸一化
    auto_accept_threshold: float = 0.85
    auto_accept_margin: float = 0.15
    hybrid_min_score: float = 0.5
    vector_min_sim: float = 0.6
    max_hybrid_spans: int = 5


@lru_cache
def get_settings() -> EngineSettings:
    """進程內單例配置。"""
    return EngineSettings()


# 與核心舊代碼保持同名，便於遷移
Settings = EngineSettings
