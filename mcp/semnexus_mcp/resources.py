from mcp.server.mcpserver import MCPServer

from semnexus_mcp import guides, shaping
from semnexus_mcp.calls import call
from semnexus_mcp.config import get_client


def register(mcp: MCPServer) -> None:
    @mcp.resource("semnexus://guide/{topic}", mime_type="text/markdown")
    def guide_resource(topic: str) -> str:
        """SemNexus 使用指南（topic：overview / normalize / sql / lookup / curation / parameters）"""
        if topic not in guides.GUIDES:
            raise ValueError(f"未知主題 {topic}，可選：{', '.join(guides.TOPICS)}")
        return guides.render(topic)

    @mcp.resource("semnexus://domains", mime_type="application/json")
    async def domains_resource() -> list[dict]:
        """業務域 / 主題域樹"""
        return shaping.domains(await call(get_client().list_domains, True))

    @mcp.resource("semnexus://terms/{term_id}", mime_type="application/json")
    async def term_resource(term_id: str) -> dict:
        """術語詳情"""
        return await call(get_client().get_term, int(term_id))
