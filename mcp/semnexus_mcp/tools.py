"""MCP 工具。工具描述 = 給模型的調用說明：用途、何時調用、參數、返回、下一步。

詳細工作流在 guides.py 中維護，這裡的描述只寫該工具自身的契約，並指向對應指南。
"""

import re
from collections import Counter
from typing import Annotated, Literal

from mcp.server.mcpserver import MCPServer
from mcp.types import ToolAnnotations
from pydantic import Field

from semnexus_client import SemNexusClient
from semnexus_mcp import guides, shaping
from semnexus_mcp.calls import call, default_domain
from semnexus_mcp.config import get_client

READ = ToolAnnotations(read_only_hint=True, open_world_hint=False)
WRITE_SAFE = ToolAnnotations(
    read_only_hint=False, destructive_hint=False, idempotent_hint=False, open_world_hint=False
)

Topic = Literal["overview", "normalize", "sql", "api", "lookup", "curation", "parameters"]
TermType = Literal["metric", "dimension", "dim_value", "entity", "time_expr", "concept"]

DomainArg = Annotated[
    str | None,
    Field(description="業務域 code（如 ecommerce），取自 list_domains；為空時用服務端默認域"),
]
DatasetArg = Annotated[
    str | None,
    Field(description="數據集 schema.table（如 dw.dws_trade_d）；只返回該表上的綁定"),
]

_SENTENCE_SPLIT = re.compile(r"[。！？!?\n；;]")


def _extract_candidates(
    client: SemNexusClient, text: str, domain: str | None, min_count: int, max_segments: int
) -> dict:
    """統計未識別詞，查找已有候選，並保留每筆搜尋的降級狀態。"""
    segments = [s.strip() for s in _SENTENCE_SPLIT.split(text) if len(s.strip()) >= 2]
    analyzed = segments[:max_segments]
    counts: Counter[str] = Counter()
    examples: dict[str, str] = {}
    for seg in analyzed:
        r = client.normalize(seg[:2000], domain=domain)
        for u in r.get("unmatched", []):
            counts[u["text"]] += 1
            examples.setdefault(u["text"], seg)
    candidates = []
    for word, n in counts.most_common(50):
        if n < min_count:
            continue
        response = client.search(word, domains=[domain] if domain else None, top_k=1)
        hits = response["hits"]
        nearest = None
        if hits:
            t = hits[0]["term"]
            nearest = {
                "id": t["id"],
                "name": t["name"],
                "domain": t["domain"],
                "score": hits[0]["score"],
            }
        candidates.append(
            {
                "text": word,
                "count": n,
                "example": examples[word][:80],
                "nearest": nearest,
                **shaping.search_status(response),
            }
        )
    return {
        "segments_analyzed": len(analyzed),
        "truncated": len(segments) > len(analyzed),
        "candidates": candidates,
        "next_step": "按 get_usage_guide('curation') 的流程逐條與用戶確認後再提交 suggest_alias。",
    }


def register(mcp: MCPServer) -> None:
    @mcp.tool(annotations=READ)
    async def get_usage_guide(
        topic: Annotated[
            Topic,
            Field(
                description="overview=總覽與工具地圖；normalize=業務問題歸一化；sql=查數寫 SQL；"
                "api=通過 API 查數；lookup=解釋術語；curation=詞庫整理；parameters=參數約定與錯誤處理"
            ),
        ] = "overview",
    ) -> dict:
        """SemNexus 使用指南（入口）。第一次使用 SemNexus、或不確定該調哪個工具 / 怎麼傳參 / 怎麼處理結果時，
        先調用本工具。默認返回總覽（必須遵守的規則 + 工具地圖），再按任務讀取對應主題。"""
        g = guides.GUIDES[topic]
        return {
            "topic": topic,
            "title": g.title,
            "version": guides.GUIDE_VERSION,
            "content": guides.render(topic),
            "available_topics": {t: x.summary for t, x in guides.GUIDES.items()},
        }

    @mcp.tool(annotations=READ)
    async def list_domains() -> list[dict]:
        """列出業務域及其主題域樹。

        何時調用：不確定用戶問題屬於哪個業務域、需要主題域 path、或其他工具返回 404 時。
        返回：[{code, name, description, subjects:[{path, name, children}]}]。
        下一步：用 code 作為其他工具的 domain 參數，用 path 作為 subject 參數。"""
        return shaping.domains(await call(get_client().list_domains, True))

    @mcp.tool(annotations=READ)
    async def normalize_text(
        text: Annotated[
            str,
            Field(
                description="用戶原話，原樣傳入，不要改寫 / 翻譯 / 拆句",
                min_length=1,
                max_length=2000,
            ),
        ],
        domain: DomainArg = None,
        dataset: DatasetArg = None,
        verbose: Annotated[
            bool, Field(description="true 返回未裁剪的完整結構，一般不需要")
        ] = False,
    ) -> dict:
        """把一句話中的業務黑話、縮寫、口語、相對時間轉換為標準術語，並給出數據字段 / 字段取值 / 時間範圍。

        何時調用：用戶問題涉及業務指標、客戶或商品分層、內部縮寫、相對時間，且你要據此回答、查數或寫 SQL 之前。
        返回：query_id、normalized_text、entities[]（index、text、status、confidence、term、resolved、
        field_bindings、value_mappings、alternatives）、needs_confirmation、unmatched。
        下一步：status=needs_confirmation 必須先問用戶，確認後 submit_feedback；unmatched 不要臆測，請用戶解釋。
        完整流程見 get_usage_guide('normalize')。"""
        r = await call(get_client().normalize, text, domain=default_domain(domain), dataset=dataset)
        return r if verbose else shaping.normalize_result(r)

    @mcp.tool(annotations=READ)
    async def search_terms(
        query: Annotated[
            str,
            Field(
                description="要查的詞或一段描述，如「GMV」「退貨後還算不算業績」",
                min_length=1,
                max_length=512,
            ),
        ],
        domain: DomainArg = None,
        subject: Annotated[
            str | None, Field(description="主題域 path（如 ecommerce.trade），匹配整棵子樹")
        ] = None,
        term_type: Annotated[TermType | None, Field(description="限定術語類型")] = None,
        top_k: Annotated[int, Field(ge=1, le=20, description="返回條數")] = 5,
    ) -> dict:
        """混合檢索（詞典 + 全文 + 向量）業務術語。

        何時調用：解釋某個詞的含義 / 口徑；normalize_text 返回 unmatched 時找相近術語；比較兩個術語。
        返回：query_id、hits[]（id、code、name、type、domain、subject、definition、score、aliases、
        field_bindings、value_mappings）。score ∈ [0,1]，< 0.5 視為弱相關。
        degraded=true 表示引擎暫時無法使用，請依 hint 用已知名稱或別名搜尋。
        下一步：需要完整信息時 get_term。回答格式見 get_usage_guide('lookup')。"""
        d = default_domain(domain)
        r = await call(
            get_client().search,
            query,
            domains=[d] if d else None,
            subject=subject,
            term_types=[term_type] if term_type else None,
            top_k=top_k,
            include=["bindings", "aliases"],
        )
        return shaping.search_result(r)

    @mcp.tool(annotations=READ)
    async def resolve_terms(
        phrases: Annotated[
            list[str],
            Field(
                description='已切分好的詞語列表，如 ["GMV", "大客"]', min_length=1, max_length=50
            ),
        ],
        domain: DomainArg = None,
        dataset: DatasetArg = None,
    ) -> dict:
        """批量把詞語解析為最匹配的一個標準術語及其綁定。

        何時調用：已經明確知道要用哪些指標 / 維度（例如用戶給出了字段清單），只需逐個確認對應術語。
        整句話請用 normalize_text，它能處理歧義和時間。
        返回：query_id、results[]（phrase、hit 或 null）。"""
        r = await call(
            get_client().resolve, phrases, domain=default_domain(domain), dataset=dataset
        )
        return {
            "query_id": r["query_id"],
            "results": [
                {
                    "phrase": x["phrase"],
                    "hit": shaping.search_result({"query_id": "", "hits": [x["hit"]]})["hits"][0]
                    if x.get("hit")
                    else None,
                }
                for x in r["results"]
            ],
        }

    @mcp.tool(annotations=READ)
    async def get_term(
        term_id: Annotated[int, Field(description="術語 id，取自其他工具返回的 term.id")],
    ) -> dict:
        """獲取術語完整信息：定義、口徑、全部已發布別名、字段綁定和值映射。

        何時調用：search_terms / normalize_text 返回的摘要不夠回答用戶問題時。"""
        return await call(get_client().get_term, term_id)

    @mcp.tool(annotations=READ)
    async def get_field_mapping(
        term_ids: Annotated[
            list[int], Field(description="術語 id 列表", min_length=1, max_length=100)
        ],
        dataset: DatasetArg = None,
    ) -> list[dict]:
        """取術語在數據集（表或 API）上的字段綁定與值映射。

        何時調用：歸一化完成、歧義已確認，準備寫 SQL 或調 API，且需要限定到某個數據集時。
        返回：[{term_id, field_bindings[{dataset, field, kind, role, expression, filter, location?,
        json_path?, api?}], value_mappings[{dataset, field, kind, operator, values, ...}]}]。
        kind=table/view 按 get_usage_guide('sql') 寫 SQL；kind=api 按 get_usage_guide('api') 組裝接口調用。
        只能使用這裡返回的表 / 接口、字段、表達式和過濾條件。"""
        rows = await call(get_client().lookup_bindings, term_ids, dataset)
        return [
            {
                "term_id": r["term_id"],
                "field_bindings": [shaping.field_binding(b) for b in r["field_bindings"]],
                "value_mappings": [shaping.value_mapping(v) for v in r["value_mappings"]],
            }
            for r in rows
        ]

    @mcp.tool(annotations=READ)
    async def get_dataset(
        dataset: Annotated[
            str,
            Field(
                description="數據集引用，直接使用綁定返回的 dataset 值，如 dw_pg:dw.dws_trade_d "
                "或 trade_api:getTradeStats"
            ),
        ],
    ) -> dict:
        """查看一個數據集的結構：表的全部列（類型、主鍵、註釋），或 API 的方法、路徑、參數與響應字段。

        何時調用：寫 SQL 需要綁定之外的關聯鍵 / 分區字段；調 API 前確認必填參數、枚舉值和響應路徑。
        返回：{ref, kind, description, api?{method, path, base_url}, fields[{name, type, description,
        location?, json_path?, required?, primary_key?, enum?}]}。只包含當前仍存在的字段。
        注意：表結構僅用於組裝查詢；業務概念必須通過綁定確定，不要從列名猜測口徑。"""
        return shaping.dataset(await call(get_client().get_dataset, dataset))

    @mcp.tool(annotations=WRITE_SAFE)
    async def submit_feedback(
        query_id: Annotated[
            str, Field(description="normalize_text / search_terms / resolve_terms 返回的 query_id")
        ],
        accepted: Annotated[bool, Field(description="true=用戶認可原結果；false=用戶糾正了結果")],
        entity_index: Annotated[
            int | None, Field(description="normalize_text 結果中被確認 / 糾正的 entities[].index")
        ] = None,
        correct_term_id: Annotated[
            int | None, Field(description="糾正時用戶選中的正確術語 id（通常來自 alternatives）")
        ] = None,
        comment: Annotated[str | None, Field(description="用戶的補充說明")] = None,
    ) -> dict:
        """記錄用戶對解析結果的確認或糾正，用於改進詞庫排序。

        何時調用：僅在用戶明確確認或糾正之後。不要在用戶沒表態時調用。
        效果：糾正時自動生成一條「原話 → 正確術語」的待審別名建議，不會立即改變詞庫。
        返回：{id, suggestion_id}。"""
        return await call(
            get_client().feedback,
            query_id,
            accepted,
            entity_index=entity_index,
            correct_term_id=correct_term_id,
            comment=comment,
        )

    @mcp.tool(annotations=WRITE_SAFE)
    async def suggest_alias(
        alias: Annotated[
            str, Field(description="用戶使用的黑話 / 口語原文", min_length=1, max_length=256)
        ],
        term_id: Annotated[int, Field(description="它對應的已有標準術語 id")],
        reason: Annotated[str, Field(description="依據：用戶的原話解釋或文檔例句")],
        domain: Annotated[
            str | None, Field(description="僅在某業務域內成立時填寫該域 code；通用叫法留空")
        ] = None,
    ) -> dict:
        """提交「黑話 → 標準術語」的別名建議，進入人工審核隊列，**審核通過前不生效**。

        何時調用：用戶明確解釋了某個詞的含義且能對應到已有術語時。不要憑猜測提交。
        調用後告訴用戶「已提交審核，通過後生效」。返回建議記錄（含 status=pending）。"""
        return await call(
            get_client().suggest_alias,
            alias,
            term_id,
            domain=domain,
            reason=reason,
            source="mcp",
        )

    @mcp.tool(annotations=READ)
    async def extract_glossary_candidates(
        text: Annotated[
            str,
            Field(description="文檔 / 會議紀要 / 聊天記錄全文", min_length=2, max_length=200_000),
        ],
        domain: DomainArg = None,
        min_count: Annotated[int, Field(ge=1, description="至少出現幾次才作為候選")] = 1,
        max_segments: Annotated[int, Field(ge=1, le=500, description="最多分析的句子數")] = 200,
    ) -> dict:
        """從長文本中挖掘詞庫未登記的黑話 / 術語候選（詞庫整理用）。

        何時調用：用戶要求「整理這份文檔裡的業務術語 / 黑話」「把這些說法補進詞庫」。
        返回：candidates[]（text、count、example、nearest 最相近的已有術語及得分）、segments_analyzed、truncated。
        下一步：按 get_usage_guide('curation') 逐條與用戶確認，不要直接批量提交。"""
        return await call(
            _extract_candidates, get_client(), text, default_domain(domain), min_count, max_segments
        )
