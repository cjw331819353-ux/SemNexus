# 01 · 總體架構

## 1. 分層視圖

```mermaid
flowchart TB
    subgraph Consumers[調用方]
        A1[AI Agent<br/>Claude / 自研 Agent]
        A2[BI / NL2SQL / 搜索業務]
        A3[管理端 Web<br/>術語管理員]
    end

    subgraph Skills[skills/ — 薄：入口說明]
        S1[semnexus<br/>何時用 + 先調 get_usage_guide]
    end

    subgraph MCP[mcp/ — 厚：用法的唯一事實來源]
        M0[guides: 工作流 / 參數約定 / 錯誤處理]
        M1[tools: get_usage_guide / normalize_text / search_terms ...]
        M2[resources + prompts]
    end

    subgraph Service[service/ — 核心服務]
        API[REST API 層<br/>FastAPI]
        APP[應用服務層<br/>Domain / Term / Normalize / Search / Review]
        CORE[領域與算法層<br/>詞典匹配 · 召回 · 融合 · 消歧]
        INFRA[基礎設施層<br/>Repo · Embedding · Indexer · Cache]
    end

    subgraph Storage[存儲]
        PG[(PostgreSQL<br/>+ pgvector + pg_trgm)]
        RD[(Redis)]
        EMB[Embedding / Rerank 模型服務]
    end

    A1 -. 讀取 .-> Skills
    A1 --> MCP
    MCP -->|HTTP + API Key| API
    A2 --> API
    A3 --> API
    API --> APP --> CORE --> INFRA
    INFRA --> PG & RD & EMB
```

**原則：業務邏輯只存在於 service；用法知識只存在於 MCP。** MCP 負責把 REST 能力包裝成 Agent 可用的工具，並維護「怎麼調用、怎麼傳參、怎麼處理結果」的全部說明；Skill 只是入口，指向 MCP 的 `get_usage_guide`。三者都不在別處重複對方的職責。

## 2. 關鍵架構決策（ADR 摘要）

### ADR-1：MCP 通過 HTTP 調用 Service，而非直接 import service 代碼
- **選擇**：MCP Server 是獨立進程，通過 service 的 REST API（`/api/v1/...`）工作。
- **理由**：①權限、審計、限流只在 service 實現一次；② MCP 可以 stdio 方式分發到用戶本機，而 service 部署在內網；③兩者可獨立發版。
- **代價**：多一跳網絡。對檢索類毫秒級接口影響可忽略。
- **替代方案**：本地開發可通過 `SEMNEXUS_MODE=embedded` 讓 MCP 進程內直接調用 service 應用層，兩種模式共用同一 client 接口。

### ADR-2：MVP 單 PostgreSQL，檢索層可插拔
- 定義 `Retriever` 協議（`retrieve(query, filters, k) -> list[Hit]`），提供 `PgLexicalRetriever`、`PgVectorRetriever`、`DictRetriever` 三個實現。
- 當術語規模 > 百萬或 QPS > 數百時，新增 `OpenSearchRetriever` / `MilvusRetriever`，通過配置切換，上層融合邏輯不變。

### ADR-3：別名（黑話）帶作用域，消歧優先用上下文而非模型
- 同一別名可綁定多個術語，每條綁定帶 `business_domain_id` / `subject_area_id`（可空 = 全局）及權重。
- 消歧順序：調用方顯式域 → 會話上下文中已識別的術語所屬域 → 全局權重 → （可選）LLM 判別。可解釋、可控，LLM 只是兜底。

### ADR-4：寫入走審核流
- 術語、別名、綁定都有 `status`（draft / in_review / published / deprecated）。檢索默認只查 `published`。
- 外部（MCP / 反饋接口）提交的新別名一律進入 `alias_suggestion` 待審表。

### ADR-6：薄 Skill + 厚 MCP
- **選擇**：Skill 只保留一個入口（觸發場景 + 「先調 `get_usage_guide`」）；工作流、參數約定、結果處理規則、錯誤處理建議全部在 MCP 中定義（`guides.py` + 工具描述），通過 instructions / 工具 / 資源 / prompts 四個渠道暴露。
- **理由**：①用法只有一個事實來源，改用法只發布 MCP，不用同步更新散落在各 Agent 的 Skill；②不支持 Skills 的 MCP 客戶端也能拿到完整用法；③工具描述與參數 schema 本來就要寫，指南與之放在一起最不容易漂移。
- **約束**：MCP 只做編排與說明，不做業務判斷（歸一化、消歧、打分仍在 service）；測試保證 Skill 不引用入口以外的工具、指南引用的工具都存在。

### ADR-7：Go 核心 + Python 智能引擎（2026-12-01）
- **選擇**：平台核心（REST、MCP、持久化、權限、數據源、檢索編排與融合）用 Go；分詞、繁簡、拼音、歸一化、消歧、向量、重排等智能語義計算留在 Python，作為無狀態 gRPC 引擎。
- **理由**：Go 便於部署與長期維護，並發與資源可控；中文 NLP 與模型生態只有 Python 成熟，且算法迭代頻繁，獨立成引擎便於單獨擴容、發版。
- **約束**：對外 REST / MCP 契約不變；以黑盒契約測試驗收，按路徑逐步切流。詳見 [09-go-core-python-engine.md](09-go-core-python-engine.md)。
- **當前狀態**　M2 已完成。網關將管理及語義查詢送往 Go，Go worker 消費索引事件。Python 引擎提供語義計算，數據綁定與遷移由 Python service 處理。

### ADR-5：索引最終一致
- 寫操作在同一事務內寫入業務表 + `outbox` 事件表；後台 Indexer 消費 outbox，計算 embedding、更新分詞、刷新 PostgreSQL 的 `lexicon_state` 版本號，各實例按版本號熱加載。
- 一致性窗口目標 < 5 秒。

## 3. 核心數據流

### 3.1 語義歸一化（normalize）
```mermaid
sequenceDiagram
    participant C as 調用方
    participant N as NormalizeService
    participant D as 詞典匹配器(AC 自動機)
    participant H as HybridSearch
    participant X as Disambiguator
    C->>N: text="上個月大客的GMV掉了多少", domain=電商
    N->>N: 預處理（繁簡、全半角、大小寫）
    N->>D: 最長匹配別名
    D-->>N: [大客→?, GMV→?] 多候選
    N->>H: 未覆蓋片段做混合召回
    H-->>N: 候選術語
    N->>X: 按域上下文 + 權重消歧
    X-->>N: 大客→「高價值客戶」(customer_level in VIP3,VIP4)<br/>GMV→「成交總額」(dws_trade.gmv_amt)
    N-->>C: 結構化結果 + 置信度 + 待確認項
```

### 3.2 檢索（search）
查詢 → 預處理 → 三路召回（詞典 / BM25 / 向量）→ RRF 融合 → 域過濾與加權 → （可選）重排 → 返回術語 + 定義 + 綁定。詳見 [04-hybrid-retrieval](04-hybrid-retrieval.md)。

## 4. 非功能需求

| 項 | 目標（MVP） | 手段 |
|----|------------|------|
| 檢索延遲 | P95 < 150ms（不含重排）；< 400ms（含重排） | 查詢 embedding 緩存、HNSW 索引、三路並發 |
| 歸一化延遲 | P95 < 200ms（不走 LLM） | AC 自動機內存常駐 |
| 可用性 | 99.9% | service 無狀態多副本，PG 主從 |
| 安全 | API Key / OAuth2 Client Credentials；按業務域授權 | MCP 透傳調用方身份；審計日誌 |
| 可觀測性 | 每次查詢記錄 query、命中、得分、耗時 | `query_log` 表 + OpenTelemetry |
| 多語言 | 簡繁中文、中英混寫 | OpenCC 統一到簡體做索引，展示保留原文 |

## 5. 為什麼不用「純向量」或「純 LLM」

- **純向量**：對縮寫、代碼、短黑話（如「DAU」「拉新」「SKU 動銷」）區分力差，且無法保證「人工確認過的映射一定命中」。
- **純 LLM**：成本高、延遲大、不可解釋，且模型不知道企業私有黑話。
- **混合方案**：詞典保證確定性、BM25 保證字面相關、向量補語義泛化，LLM 僅在低置信度時兜底——這是準確率、延遲和可控性的最佳平衡。
