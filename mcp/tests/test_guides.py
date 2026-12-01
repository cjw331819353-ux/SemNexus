"""厚 MCP / 薄 Skill 的契約測試：

- 指南是用法的唯一事實來源：引用的工具必須真實存在，所有工具都必須出現在總覽工具地圖中；
- 指南通過工具、資源、prompts、server instructions 四個渠道都能拿到；
- Skill 必須保持「薄」：只做入口說明，不重複工具參數與流程。
"""

import re
from pathlib import Path

import httpx
from test_server import data_of

from semnexus_mcp import guides

SKILLS_DIR = Path(__file__).resolve().parents[2] / "skills"


def _no_backend(req):
    return httpx.Response(500, json={"detail": "should not be called"})


async def _tool_names(mcp) -> set[str]:
    return {t.name for t in await mcp.list_tools()}


async def test_guides_reference_only_real_tools(make_server):
    mcp, _ = make_server(_no_backend)
    tools = await _tool_names(mcp)
    for g in guides.GUIDES.values():
        called = set(re.findall(r"\b([a-z][a-z_]+)\(", g.body))
        unknown = called - tools
        assert not unknown, f"指南 {g.topic} 引用了不存在的工具：{unknown}"
    overview_tools = set(re.findall(r"`([a-z_]+)`", guides.GUIDES["overview"].body))
    assert tools <= overview_tools, f"總覽工具地圖缺少：{tools - overview_tools}"


async def test_guide_tool_and_resource(make_server):
    mcp, calls = make_server(_no_backend)
    data = data_of(await mcp.call_tool("get_usage_guide", {}))
    assert data["topic"] == "overview"
    assert set(data["available_topics"]) == set(guides.TOPICS)
    for topic in guides.TOPICS:
        r = data_of(await mcp.call_tool("get_usage_guide", {"topic": topic}))
        assert guides.GUIDES[topic].title in r["content"]
    contents = await mcp.read_resource("semnexus://guide/sql")
    text = contents[0].content if hasattr(contents[0], "content") else contents[0].text
    assert "get_field_mapping" in text
    assert calls == []  # 指南完全在 MCP 本地，不依賴 service


async def test_prompts_and_instructions(make_server):
    mcp, _ = make_server(_no_backend)
    names = {p.name for p in await mcp.list_prompts()}
    assert {
        "answer_business_question",
        "write_sql",
        "explain_term",
        "curate_glossary",
        "clarify_ambiguity",
    } <= names
    assert "get_usage_guide" in guides.SERVER_INSTRUCTIONS


async def test_skill_is_thin(make_server):
    mcp, _ = make_server(_no_backend)
    tools = await _tool_names(mcp)
    skill_dirs = [p for p in SKILLS_DIR.iterdir() if p.is_dir()]
    assert [p.name for p in skill_dirs] == ["semnexus"], "只保留一個入口 Skill"
    files = {p.relative_to(SKILLS_DIR).as_posix() for p in SKILLS_DIR.rglob("*") if p.is_file()}
    files.discard(".DS_Store")
    assert files == {"semnexus/SKILL.md"}, f"Skill 不應包含腳本或參考資料：{files}"

    text = (SKILLS_DIR / "semnexus" / "SKILL.md").read_text(encoding="utf-8")
    assert re.match(r"---\nname: semnexus\ndescription: .+\n---\n", text)
    mentioned = set(re.findall(r"`([a-z_]+)`", text)) & tools
    assert mentioned == {"get_usage_guide"}, f"Skill 只能引用入口工具，實際引用：{mentioned}"
    assert len(text.splitlines()) <= 30
