# SemNexus 語義管理平台 — 設計文檔

> 版本：v0.1（方案評估稿） · 日期：2026-12-01

## 1. 一句話定位

SemNexus 是一個**企業語義中台**：把散落在業務人員口中的「黑話、縮寫、口語」統一沉澱為**按業務域 / 主題域組織的標準術語**，並綁定到**數據集的表、字段、枚舉值**；再通過**混合檢索**對外提供「口語 → 標準語義 → 數據字段」的解析能力，以 **Service（REST）+ MCP（給 Agent 調用，並定義全部用法）+ Skill（薄入口）** 三層形態交付。

## 2. 需求 → 方案映射

| # | 需求 | 方案要點 | 詳見 |
|---|------|---------|------|
| 1 | 業務域 + 可擴展的主題域 | `業務域 (BusinessDomain)` 為一級固定分類；`主題域 (SubjectArea)` 掛在業務域下、支持多級樹、運行時增刪 | [02-domain-model](02-domain-model.md) |
| 2 | 黑話 / 口語 → 正式名稱或數據集字段值 | 術語 (Term) + 別名 (Alias，帶域作用範圍) + 數據綁定 (FieldBinding / ValueMapping)；歸一化管線：預處理 → 詞典最長匹配 → 混合召回 → 消歧 → 輸出結構化結果 | [03-semantic-normalization](03-semantic-normalization.md) |
| 3 | 語義檢索服務（混合檢索） | 詞典精確 + BM25（jieba 分詞）+ 向量（bge-m3）三路召回，RRF 融合，可選 Cross-Encoder 重排，按域過濾 | [04-hybrid-retrieval](04-hybrid-retrieval.md) |
| 4 | skills + mcp + service 封裝與目錄 | Go 核心承載全部平台能力，Python 只作語義引擎；MCP（`internal/mcp`）是厚的一層，定義工具及全部用法（工作流、參數、錯誤處理）；`skills/` 只有一個薄入口，指向 MCP 的 `get_usage_guide` | [05-interfaces](05-interfaces.md)、[06-project-structure](06-project-structure.md) |

## 3. 核心結論（評估摘要）

1. **可行性高，難點不在檢索而在治理。** 混合檢索技術成熟；真正決定效果的是術語 / 別名的質量、同一黑話在不同業務域含義不同的消歧，以及持續的「未命中詞 → 人工審核 → 入庫」閉環。設計上把**審核流程與反饋閉環**列為一等公民。
2. **MVP 用單一 PostgreSQL 足夠。** PostgreSQL 16 + `pgvector`（向量）+ 應用側 jieba 分詞寫入 `tsvector`（BM25 近似）即可支撐十萬級術語 / 百萬級別名；檢索層做成可插拔接口，規模或查詢量上來後再切 OpenSearch / Milvus，不影響上層。
3. **別名必須帶作用域。** 「GMV」「拉新」「大客」這類詞在不同業務域可能指向不同字段，別名表以 `(alias_text, business_domain, subject_area)` 為作用範圍，檢索時按調用方上下文優先匹配，再回退到全局。
4. **業務規則在 service，用法在 MCP。** Go 核心與 Python 引擎負責歸一化、消歧與打分，REST / MCP / SDK 共用；MCP 寫操作（新增別名）只產生「待審核建議」，不直接生效。
5. **薄 Skill + 厚 MCP。** Agent 拿到工具不代表會用對，所以「遇到業務口語先 normalize、低置信度要確認、SQL 只用綁定字段」等規則必不可少；這些規則統一寫在 MCP（指南 + 工具描述）裡，Skill 只負責觸發和指路，用法只有一個事實來源。

## 4. 推薦技術棧

| 層 | 選型 | 理由 |
|----|------|------|
| 語言 / 框架 | Go 1.24 · chi · pgx · MCP Go SDK，Python 3.12 · gRPC（語義引擎） | Go 便於部署與長期維護；中文 NLP / 向量生態只有 Python 成熟 |
| 存儲 | PostgreSQL 16 + pgvector + pg_trgm | 一個庫解決關係、全文、向量、模糊匹配，運維最簡 |
| 中文處理 | jieba（加載術語詞典）· OpenCC（繁簡統一）· pypinyin（拼音容錯） | 輕量、可熱更新詞典 |
| Embedding | BAAI/bge-m3（本地）或兼容 OpenAI 接口的 Embedding 服務 | 中英混合效果好，同時輸出 dense + sparse |
| 重排（可選） | BAAI/bge-reranker-v2-m3 | 提升 Top-1 準確率 |
| 緩存 / 異步 | Go 進程內查詢向量緩存、PostgreSQL 詞典版本與 outbox、Go 索引 worker | |
| MCP | 官方 `mcp` Python SDK（v2，MCPServer），支持 stdio 與 Streamable HTTP | |
| 管理端 | React + Ant Design（P1 階段） | 術語審核、批量導入 |
| 工程 | uv workspace monorepo · Docker Compose · pytest | |

## 5. 文檔目錄

- [01-architecture.md](01-architecture.md) — 總體架構、分層、關鍵決策與取捨
- [02-domain-model.md](02-domain-model.md) — 領域模型、表結構、術語生命週期
- [03-semantic-normalization.md](03-semantic-normalization.md) — 黑話 / 口語歸一化管線
- [04-hybrid-retrieval.md](04-hybrid-retrieval.md) — 混合檢索設計、索引、評測
- [05-interfaces.md](05-interfaces.md) — REST API、MCP（工具 / 指南 / 資源 / prompts）、入口 Skill
- [06-project-structure.md](06-project-structure.md) — 項目目錄結構與模塊職責
- [07-roadmap.md](07-roadmap.md) — 分階段實施計劃、風險與待決事項
- [08-data-binding.md](08-data-binding.md) — 數據綁定層：SQL / OpenAPI 數據源同步、表字段與 API 映射、映射清單
- [09-go-core-python-engine.md](09-go-core-python-engine.md) — **Go 核心 + Python 智能引擎**：邊界、gRPC 契約、目錄結構、遷移步驟
- [10-web-console.md](10-web-console.md) — 管理端：頁面、設計規範、運行方式
- [11-semantic-metamodel.md](11-semantic-metamodel.md) — 統一語義元模型層（M5 設計稿）：實體、屬性、指標、規則、關係、版本與發布
- [13-analysis-execution.md](13-analysis-execution.md) — 指標 SQL、基準比對與 MCP 查詢
- [14-simplified-modeling.md](14-simplified-modeling.md) — 五類建模表單、推導、v3 清單與批次審核
