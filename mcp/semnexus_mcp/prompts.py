"""MCP prompts：把 guides 中的工作流包裝成可直接使用的任務模板（支持 prompts 的客戶端可選用）。"""

from mcp.server.mcpserver import MCPServer

from semnexus_mcp.guides import render


def _domain_line(domain: str) -> str:
    return (
        f"業務域：{domain}"
        if domain
        else "業務域：未指定（需要時先調用 list_domains 推斷或詢問用戶）"
    )


def register(mcp: MCPServer) -> None:
    @mcp.prompt()
    def answer_business_question(question: str, domain: str = "") -> str:
        """回答含業務黑話的問題：先歸一化、處理歧義，再作答。"""
        return (
            f"用戶問題：{question}\n{_domain_line(domain)}\n\n"
            f"請嚴格按以下指南處理：\n\n{render('normalize')}"
        )

    @mcp.prompt()
    def write_sql(question: str, domain: str = "", dataset: str = "") -> str:
        """把業務問題寫成 SQL，只使用 SemNexus 登記的口徑。"""
        ds = f"\n目標數據集：{dataset}" if dataset else ""
        return (
            f"用戶需求：{question}\n{_domain_line(domain)}{ds}\n\n"
            f"第一步按此指南歸一化：\n\n{render('normalize')}\n\n"
            f"第二步按此指南寫 SQL：\n\n{render('sql')}"
        )

    @mcp.prompt()
    def query_via_api(question: str, domain: str = "") -> str:
        """通過 API 綁定回答業務數據問題（數據在接口而不是表裡時）。"""
        return (
            f"用戶需求：{question}\n{_domain_line(domain)}\n\n"
            f"第一步按此指南歸一化：\n\n{render('normalize')}\n\n"
            f"第二步按此指南組裝接口調用：\n\n{render('api')}"
        )

    @mcp.prompt()
    def explain_term(term: str, domain: str = "") -> str:
        """解釋某個業務詞語的含義與口徑。"""
        return f"要解釋的詞：{term}\n{_domain_line(domain)}\n\n{render('lookup')}"

    @mcp.prompt()
    def curate_glossary(source_description: str, domain: str = "") -> str:
        """從文檔中整理業務黑話並提交詞庫建議。"""
        return f"材料：{source_description}\n{_domain_line(domain)}\n\n{render('curation')}"

    @mcp.prompt()
    def clarify_ambiguity(entity_text: str, candidates: str) -> str:
        """生成向用戶澄清歧義術語的提問。candidates 為「名稱：定義」逐行列表。"""
        return (
            f"用戶提到的「{entity_text}」在詞庫中有多種含義：\n{candidates}\n"
            "請用一句話向用戶確認指的是哪一個，列出選項（名稱 + 一句話定義），不要替用戶做決定。"
            "用戶選定後調用 submit_feedback。"
        )
