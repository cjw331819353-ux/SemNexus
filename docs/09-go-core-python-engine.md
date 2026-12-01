# 09 · Go 核心 + Python 智能引擎

> 決策（2026-12-01）：**以 Go 作為平台核心後端，以 Python 作為 AI 與智能語義計算的擴展語言。**
> 本文定義兩者的邊界、通信契約、目錄結構與遷移步驟。對外契約（REST `/api/v1`、MCP 工具、管理端）在遷移中**保持不變**。
>
> **M0、M1 已完成。** Go 管理接口已在網關接流量，交付物見第 11 節。下一階段為 M2 檢索與歸一化。

## 1. 為什麼這樣分

| 維度 | Go 擅長、放 Go | Python 擅長、放 Python |
|------|---------------|-----------------------|
| 職責 | 業務規則、持久化、權限審計、編排、併發 I/O | 分詞、繁簡、拼音、向量、重排、LLM、詞庫挖掘 |
| 原因 | 單二進制部署、內存與併發可控、強類型利於長期維護 | 中文 NLP 與模型生態（jieba、OpenCC、sentence-transformers、bge-reranker）只有 Python 成熟 |
| 變化頻率 | 低：接口與數據模型穩定 | 高：算法、模型、閾值頻繁迭代 |

分界原則：**Python 引擎是無狀態的計算服務**——不寫平台數據庫、不做權限判斷；Go 負責一切「有狀態」和「對外」的事情。這樣引擎可以獨立擴容（GPU 節點）、獨立發版，崩潰也不影響管理類功能。

## 2. 架構

```mermaid
flowchart LR
    subgraph Clients
        WEB[管理端 web/]
        AG[Agent]
        BI[BI / NL2SQL]
    end
    subgraph Go[Go 核心（semnexus）]
        API[REST /api/v1<br/>chi + OpenAPI]
        MCP[MCP Server<br/>go-sdk，指南 go:embed]
        APP[應用層<br/>術語 · 審核 · 數據源 · 清單 · 檢索編排]
        RET[檢索<br/>BM25 / pgvector SQL · RRF 融合]
        CONN[數據源連接器<br/>database/sql · OpenAPI]
        WK[Worker<br/>outbox 索引 · 定時同步]
    end
    subgraph Py[Python 智能引擎（semnexus-engine）]
        ENG[gRPC EngineService]
        NLP[文本歸一 · 分詞 · 拼音]
        NORM[歸一化：規則 · 詞典匹配 · 消歧]
        EMB[Embedding · Rerank · LLM 兜底]
        LEX[(詞典緩存<br/>按版本熱加載)]
    end
    PG[(PostgreSQL + pgvector)]
    MODEL[模型服務 / GPU]

    WEB & BI --> API
    AG --> MCP --> APP
    API --> APP --> RET --> PG
    APP --> CONN
    WK --> PG
    APP -- gRPC --> ENG
    WK -- gRPC --> ENG
    ENG --> NLP & NORM & EMB
    NORM --> LEX
    LEX -. 拉取詞典快照 .-> API
    EMB --> MODEL
```

## 3. 職責劃分（逐模塊）

| 現有 Python 模塊 | 去向 | 說明 |
|-----------------|------|------|
| `api/`、`schemas/` | **Go** | REST 路由與 DTO；以現有 OpenAPI 為準逐條對齊 |
| `app/domain_service`、`term_service`、`binding_service`、`feedback_service` | **Go** | CRUD、生命週期、審核、反饋 |
| `app/datasource_service`、`manifest_service`、`connectors/` | **Go** | `database/sql` + pgx / mysql / clickhouse-go 驅動；OpenAPI 用 kin-openapi |
| `app/index_service`、`workers/` | **Go** | outbox 消費、定時同步；分詞與向量調用引擎 |
| `retrieval/pg.py`、`fusion.py`、`hybrid.py` | **Go** | SQL 召回與 RRF 融合是確定性計算，留在核心減少跨進程往返 |
| `retrieval/dict_retriever.py` | **Python** | 依賴詞典 Trie 與拼音，隨引擎走 |
| `nlp/`（text、tokenizer、embedding、lexicon） | **Python** | 繁簡、分詞、拼音、向量 |
| `normalize/`（rules、pipeline、disambiguate） | **Python** | 歸一化全流程；後續 LLM 兜底也在這裡 |
| `mcp/` | **Go** | 官方 Go SDK；`guides.py` 改為 Markdown 文件 `go:embed`，內容不變 |
| `sdk/` | 保留 Python SDK，並生成 Go client | 給腳本 / 其他系統用 |
| `skills/` | 不變 | 只指向 `get_usage_guide` |

## 4. Go ↔ Python 契約（gRPC）

內部通信用 gRPC（強類型、流式、雙方都有成熟實現）；契約放在 [`proto/semnexus_proto/engine/v1/engine.proto`](../proto/semnexus_proto/engine/v1/engine.proto)（目錄名用 `semnexus_proto`，避免 Python 生成代碼與核心包 `semnexus` 衝突），兩端代碼生成：Python 用 `make proto` 生成到 `proto/python/`，Go 在 M1 用 buf 生成到 `gen/`。

```protobuf
service EngineService {
  // 文本分析：歸一化文本、檢索分詞、拼音（索引與查詢共用，保證一致）
  rpc Analyze(AnalyzeRequest) returns (AnalyzeResponse);
  // 詞典召回通道（整句精確 / 拼音 / 句內最長匹配）
  rpc DictSearch(DictSearchRequest) returns (DictSearchResponse);
  // 批量向量化（索引寫入、查詢向量）
  rpc Embed(EmbedRequest) returns (EmbedResponse);
  // 歸一化第一階段：規則 + 詞典最長匹配 + 拼音容錯，返回實體候選與需要混合召回的片段
  rpc Extract(ExtractRequest) returns (ExtractResponse);
  // 歸一化第二階段：合併 Go 返回的混合召回候選，消歧打分並給出採納 / 待確認
  rpc Rank(RankRequest) returns (RankResponse);
  // 重排（可選）
  rpc Rerank(RerankRequest) returns (RerankResponse);
  // 詞典版本與健康
  rpc Status(StatusRequest) returns (StatusResponse);
}
```

### 歸一化調用時序

```mermaid
sequenceDiagram
    participant C as 調用方
    participant G as Go 核心
    participant E as Python 引擎
    participant P as PostgreSQL
    C->>G: POST /api/v1/normalize
    G->>E: Extract(text, domain_ids, today, lexicon_version)
    E-->>G: entities[候選] + fallback_phrases[]
    G->>E: Analyze + Embed(fallback_phrases)（批量一次）
    E-->>G: tokens + vectors
    G->>P: BM25 / 向量召回（每個片段）
    G->>G: RRF 融合 + 域加權 + 校準
    G->>E: Rank(entities, hybrid_candidates)
    E-->>G: 排好序的候選 + accepted / needs_confirmation
    G->>P: 綁定展開 + query_log
    G-->>C: NormalizeResponse（與現在完全一致）
```

每次歸一化最多 4 次引擎調用（Extract、批量 Analyze、批量 Embed、Rank；同機房各 < 3ms）。兜底片段已確認不在詞典中，召回時跳過詞典通道。換來的是：檢索 SQL 與融合在核心內，算法與模型在 Python 內，各自可獨立演進。

### 詞典同步

引擎按 `lexicon_version` 緩存詞典：核心處理 outbox 時**先遞增並提交版本**，再帶著新版本號調用引擎分詞；請求中攜帶當前版本（核心側 2 秒 TTL 緩存），引擎發現落後時調用核心的內部接口 `GET /internal/v1/lexicon`（`X-Internal-Token` 鑑權，不在 OpenAPI 中、nginx 不對外代理）拉取全量快照。`Analyze` 的 `lexicon_version < 0` 表示只要歸一化 / 拼音（如別名入庫），不等待詞典。

> 注意：核心 → 引擎 → 核心存在回調。核心中任何會調用引擎的代碼都不能在事件循環線程上同步執行（M0 中 `/bindings:import` 曾因此自鎖，已改為線程池執行）；Go 版本天然沒有這個問題，但要保證內部接口不與業務請求共用會被耗盡的資源池。

### 降級

引擎不可用時：管理類讀接口照常工作；需要引擎的寫操作（新增別名、索引刷新）與 `/search`、`/normalize` 返回 503 並給出明確原因，`/healthz` 中 `engine.status=unavailable`（核心本身仍存活）。已提交的數據不會丟：outbox 事件保留，引擎恢復後 worker 自動補建索引。

**待做（M2）**：`/search` 降級為「核心內字面匹配 + BM25」並標記 `degraded: true`；MCP 工具把降級信息轉成給 Agent 的處理建議。

## 5. 目錄結構（遷移完成後）

```
SemNexus/
├── go.mod                      # module github.com/.../semnexus
├── cmd/
│   ├── semnexus-api/           # REST + 內部接口
│   ├── semnexus-worker/        # outbox 索引、定時同步
│   ├── semnexus-mcp/           # MCP（stdio / streamable-http）
│   └── semnexus-sync/          # 數據源同步 CLI
├── internal/
│   ├── api/                    # 路由、中間件（鑑權、審計、Problem Details）
│   ├── app/                    # 用例：domain / term / binding / datasource / manifest / search / normalize
│   ├── domain/                 # 實體、狀態機、錯誤
│   ├── store/                  # pgx + sqlc 生成的查詢
│   ├── retrieval/              # BM25 / 向量 SQL、RRF、校準
│   ├── connectors/             # sql / openapi / secrets
│   ├── engine/                 # gRPC 客戶端、降級
│   └── mcp/                    # 工具、資源、prompts；guides/*.md 通過 go:embed 加載
├── proto/semnexus_proto/engine/v1/   # gRPC 契約（Go / Python 共用）
├── engine/                     # Python 智能引擎（uv 項目）
│   └── semnexus_engine/        # nlp / normalize / embedding / rerank / grpc server
├── migrations/                 # SQL 遷移（現有兩版直接沿用，改用 goose 執行）
├── web/  skills/  docs/  deploy/  scripts/
└── tests/contract/             # 黑盒 HTTP 契約測試：同一套用例跑 Python 版與 Go 版
```

## 6. Go 技術選型

| 方面 | 選型 |
|------|------|
| HTTP | `net/http` + chi；OpenAPI 用 oapi-codegen 從現有規範生成接口骨架，保證字段一致 |
| 數據庫 | pgx/v5 + sqlc（SQL 優先，與現有遷移一致）；pgvector-go |
| 遷移 | goose，直接執行現有 SQL |
| gRPC | google.golang.org/grpc + buf 生成 |
| MCP | 官方 `modelcontextprotocol/go-sdk` |
| 數據源 | database/sql：pgx、go-sql-driver/mysql、clickhouse-go；OpenAPI：kin-openapi |
| 配置 / 日誌 / 觀測 | envconfig、log/slog、OpenTelemetry |
| 測試 | testing + testcontainers-go；契約測試見下 |

## 7. 遷移步驟（絞殺者模式，隨時可上線）

每一步結束時系統都可用，nginx 按路徑把流量切到 Go，未遷移的路徑仍走 Python service。

| 階段 | 內容 | 完成標準 |
|------|------|---------|
| **M0 契約與基線** ✅ | ① 把現有集成測試改寫為黑盒 HTTP 契約測試（`tests/contract/`，只依賴 base URL）；② 定義 `engine.proto`；③ 抽出 `engine/`：把 nlp / normalize / embedding / 詞典召回包成 gRPC 服務，現有 Python service 也改為調用它 | ✅ `make contract` 7 項全綠；引擎獨立容器運行；import-linter 禁止核心直接 import 引擎 |
| **M1 Go 骨架 + 管理類接口** ✅ | 業務域 / 主題域 / 術語 / 別名 / 審核 / 建議 / 反饋；鑑權、審計、outbox | 這些路徑的契約測試在 Go 版上全綠，nginx 切流 |
| **M2 檢索與歸一化** | Go 檢索 SQL + RRF + 校準；normalize / search / resolve 編排；worker 索引 | 契約測試全綠；評測集 Recall@5 / Top-1 與 Python 版持平（±1%） |
| **M3 數據綁定層** | 數據源、連接器、同步、清單導入、健康檢查 | 契約測試全綠 |
| **M4 MCP + 下線 Python service** | Go MCP（指南內容原樣遷移，`test_guides` 契約改寫為 Go 測試）；刪除 `service/` 與 `mcp/` 的 Python 實現 | MCP 契約測試全綠；只剩 `engine/` 是 Python |

## 8. 風險與應對

| 風險 | 應對 |
|------|------|
| 遷移期兩套實現並存 | 契約測試是唯一驗收標準；按路徑切流，每個階段完成後即刪除對應 Python 代碼，不長期雙寫 |
| 跨進程延遲 | 批量接口（Analyze / Embed 一次處理多個片段）；引擎與核心同節點部署；P95 預算中為引擎留 15ms |
| 分詞不一致導致 BM25 失配 | 索引與查詢都只通過引擎的 Analyze 分詞，Go 側不做分詞 |
| Hive 等數據源的 Go 驅動不成熟 | 連接器接口保留「委託給引擎」的實現：Go 調用引擎的 `Introspect` 擴展點，用 Python 驅動讀取元數據 |
| 團隊 Python 代碼被浪費 | 約 40% 的現有代碼（nlp、normalize、embedding、dict 檢索）原樣進入引擎 |

## 9. 工作量估計

現有 Python 實現約 6,800 行（service + mcp + sdk）。其中約 2,000 行原樣進入引擎，約 4,500 行由 Go 重寫（預計 Go 側 6,000～7,000 行含測試）。按 1 名熟悉 Go 的後端計：M0 1 週、M1 1.5 週、M2 1.5 週、M3 1 週、M4 1 週，合計約 6 週；有 2 人可並行 M1 與 M3，約 4 週。

## 10. M0 交付物

| 內容 | 位置 |
|------|------|
| gRPC 契約 | `proto/semnexus_proto/engine/v1/engine.proto`；生成代碼 `proto/python/`（`make proto`） |
| Python 智能引擎 | `engine/semnexus_engine/`：`nlp/`、`normalize/`（拆為 extract / rank 兩階段）、`dictionary.py`、`lexicon_cache.py`、`servicer.py`、`server.py`；命令 `semnexus-engine`，端口 50051 |
| 引擎測試 | `engine/tests/`：原歸一化 / 規則 / 文本測試 + 詞典通道 + 進程內 gRPC 往返（26 項） |
| 核心改造 | `service/semnexus/infra/engine.py`（gRPC 客戶端、錯誤映射、查詢向量 LRU）、`api/internal.py`（詞典快照）、search / normalize / index / 別名入庫改為調用引擎；核心不再依賴 jieba / OpenCC / pypinyin |
| 契約測試 | `tests/contract/`（7 項，隨機前綴隔離數據、`eventually` 兼容異步索引）；`make contract` 在獨立臨時環境運行，跑完銷毀 |
| 編排 | `deploy/docker-compose.yml` 新增 `engine`；`deploy/docker-compose.contract.yml` |
| 依賴約束 | import-linter：核心不得 import 引擎、引擎不得 import 核心 / mcp / sdk，兩者各自分層 |

## 11. M1 交付物

| 內容 | 位置與驗證方式 |
|------|---------------|
| Go 核心與管理用例 | `cmd/semnexus-core/` 啟動 HTTP 服務。`internal/api/`、`internal/app/`、`internal/domain/`、`internal/store/` 實作域、主題樹、術語與別名審核、建議與反饋，業務修改與審計、outbox 在同一事務寫入。 |
| 引擎客戶端 | `internal/engine/` 調用 Analyze / Status，Go stub 位於 `gen/`，用 `make go-gen` 生成。 |
| 路徑分流 | `deploy/gateway/nginx.conf` 將管理路徑送往 `core:8080`，術語 context、物理綁定、語義查詢、健康與 OpenAPI 送往 `service:8000`。宿主機入口為 `8000`，響應頭 `X-SemNexus-Backend` 標示實作。 |
| 部署與測試 | `deploy/docker/go.Dockerfile` 構建 Go 映像。`make go-check` 檢查 Go 核心，`make contract CONTRACT_TARGET=gateway` 在獨立資料庫驗收管理、語義與綁定的跨服務流程。 |
