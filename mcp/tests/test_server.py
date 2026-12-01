"""MCP 契約測試：用 httpx MockTransport 模擬 service，不需要真實後端。"""

import json

import httpx
import pytest
from mcp.server.mcpserver.exceptions import ToolError

NORMALIZE_RESP = {
    "query_id": "00000000-0000-0000-0000-000000000001",
    "normalized_text": "上月高价值客户的成交总额掉了多少",
    "entities": [
        {
            "index": 0,
            "span": [3, 5],
            "text": "大客",
            "method": "alias_exact",
            "status": "needs_confirmation",
            "confidence": 0.8,
            "term": {
                "id": 11,
                "code": "high_value_customer",
                "name": "高价值客户",
                "type": "dim_value",
                "domain": "ecommerce",
                "subject": None,
                "definition": "VIP3 及以上",
            },
            "resolved": None,
            "field_bindings": [],
            "value_mappings": [
                {
                    "id": 1,
                    "term_id": 11,
                    "dataset": "dw.dim_customer",
                    "field": "customer_level",
                    "operator": "in",
                    "values": ["VIP3"],
                    "display": None,
                }
            ],
            "alternatives": [
                {
                    "term": {
                        "id": 12,
                        "code": "key_account",
                        "name": "大客户",
                        "type": "dim_value",
                        "domain": "b2b",
                    },
                    "score": 0.7,
                }
            ],
        },
    ],
    "needs_confirmation": [0],
    "unmatched": [{"span": [9, 13], "text": "掉了多少"}],
    "took_ms": 3,
}

ALL_TOOLS = {
    "get_usage_guide",
    "list_domains",
    "normalize_text",
    "search_terms",
    "resolve_terms",
    "get_term",
    "get_field_mapping",
    "submit_feedback",
    "suggest_alias",
    "extract_glossary_candidates",
}


def data_of(result):
    assert not result.is_error, result
    return result.structured_content or json.loads(result.content[0].text)


def _router(req: httpx.Request) -> httpx.Response:
    path = req.url.path
    if path.endswith("/normalize"):
        return httpx.Response(200, json=NORMALIZE_RESP)
    if path.endswith("/suggestions"):
        return httpx.Response(403, json={"detail": "nope"})
    return httpx.Response(404, json={"detail": "業務域不存在：x"})


async def test_tools_registered(make_server):
    mcp, _ = make_server(_router)
    tools = {t.name: t for t in await mcp.list_tools()}
    assert set(tools) == ALL_TOOLS
    assert tools["normalize_text"].annotations.read_only_hint is True
    assert tools["suggest_alias"].annotations.read_only_hint is False
    # 參數描述齊全：每個工具的每個參數都要有 description，Agent 才知道怎麼傳
    for t in tools.values():
        for name, schema in t.input_schema.get("properties", {}).items():
            assert schema.get("description"), f"{t.name}.{name} 缺少參數描述"


async def test_normalize_shaped_and_default_domain(make_server):
    mcp, calls = make_server(_router)
    data = data_of(await mcp.call_tool("normalize_text", {"text": "上个月大客的GMV掉了多少"}))
    assert data["needs_confirmation"] == [0]
    assert data["unmatched"] == ["掉了多少"]
    ent = data["entities"][0]
    assert ent["alternatives"][0]["code"] == "key_account"
    assert "span" not in ent  # 裁剪掉了
    assert json.loads(calls[0].content)["domain"] == "ecommerce"


async def test_error_hint(make_server):
    mcp, _ = make_server(_router)
    with pytest.raises(ToolError, match="403"):
        await mcp.call_tool("suggest_alias", {"alias": "x", "term_id": 1, "reason": "r"})
    with pytest.raises(ToolError, match="list_domains"):
        await mcp.call_tool("search_terms", {"query": "gmv", "domain": "x"})


async def test_connection_error(make_server):
    def down(req):
        raise httpx.ConnectError("refused", request=req)

    mcp, _ = make_server(down)
    with pytest.raises(ToolError, match="無法連接 SemNexus"):
        await mcp.call_tool("list_domains", {})


async def test_extract_glossary_candidates(make_server):
    def handler(req: httpx.Request) -> httpx.Response:
        body = json.loads(req.content)
        if req.url.path.endswith("/normalize"):
            unmatched = [{"span": [0, 2], "text": "动销"}] if "动销" in body["text"] else []
            return httpx.Response(
                200,
                json={
                    **NORMALIZE_RESP,
                    "entities": [],
                    "needs_confirmation": [],
                    "unmatched": unmatched,
                },
            )
        if req.url.path.endswith("/search"):
            return httpx.Response(
                200,
                json={
                    "query_id": "q",
                    "took_ms": 1,
                    "hits": [
                        {
                            "term": {
                                "id": 5,
                                "code": "sell_through",
                                "name": "动销率",
                                "type": "metric",
                                "domain": "ecommerce",
                            },
                            "score": 0.8,
                        }
                    ],
                },
            )
        return httpx.Response(404, json={"detail": "x"})

    mcp, _ = make_server(handler)
    text = "本周动销不好。动销要抓紧！其他都正常"
    data = data_of(await mcp.call_tool("extract_glossary_candidates", {"text": text}))
    assert data["segments_analyzed"] == 3
    c = data["candidates"][0]
    assert (c["text"], c["count"]) == ("动销", 2)
    assert c["nearest"]["name"] == "动销率"
