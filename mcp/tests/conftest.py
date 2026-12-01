import httpx
import pytest

from semnexus_client import SemNexusClient
from semnexus_mcp import config, resources, tools
from semnexus_mcp.server import build_server


@pytest.fixture
def make_server(monkeypatch):
    """用 httpx MockTransport 模擬 service：handler(request) -> httpx.Response"""

    def _make(handler, default_domain: str | None = "ecommerce"):
        calls: list[httpx.Request] = []

        def wrapped(req: httpx.Request) -> httpx.Response:
            calls.append(req)
            return handler(req)

        client = SemNexusClient("http://test/api/v1", "k", transport=httpx.MockTransport(wrapped))
        for mod in (config, tools, resources):
            monkeypatch.setattr(mod, "get_client", lambda: client)
        if default_domain:
            monkeypatch.setenv("SEMNEXUS_DEFAULT_DOMAIN", default_domain)
        else:
            monkeypatch.delenv("SEMNEXUS_DEFAULT_DOMAIN", raising=False)
        config.get_config.cache_clear()
        return build_server(), calls

    yield _make
    config.get_config.cache_clear()
