import os
from dataclasses import dataclass
from functools import lru_cache

from semnexus_client import SemNexusClient


@dataclass(frozen=True)
class McpConfig:
    base_url: str
    api_key: str
    default_domain: str | None


@lru_cache
def get_config() -> McpConfig:
    return McpConfig(
        base_url=os.environ.get("SEMNEXUS_BASE_URL", "http://localhost:8000/api/v1"),
        api_key=os.environ.get("SEMNEXUS_API_KEY", ""),
        default_domain=os.environ.get("SEMNEXUS_DEFAULT_DOMAIN") or None,
    )


@lru_cache
def get_client() -> SemNexusClient:
    cfg = get_config()
    return SemNexusClient(cfg.base_url, cfg.api_key)
