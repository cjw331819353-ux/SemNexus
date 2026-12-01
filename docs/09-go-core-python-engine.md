# 09 · Go 核心 + Python 智能引擎

> 決策（2026-12-01）：**以 Go 作為平台核心後端，以 Python 作為 AI 與智能語義計算的擴展語言。**
> 本文定義兩者的邊界、通信契約、目錄結構與遷移步驟。對外契約（REST `/api/v1`、MCP 工具、管理端）在遷移中**保持不變**。
>
> **M0 至 M4 已全部完成。** Go 承載 REST、管理端鑑權、數據綁定層、索引、同步、數據庫遷移與 MCP；Python 只剩 `engine/`（無狀態 gRPC 語義引擎），`service/` 與 `mcp/` 已刪除。M4 交付見第 14 節。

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

內部通信用 gRPC（強類型、流式、雙方都有成熟實現）；契約放在 [`proto/semnexus_proto/engine/v1/engine.proto`](../proto/semnexus_proto/engine/v1/engine.proto)（目錄名用 `semnexus_proto`，避免 Python 生成代碼與核心包 `semnexus` 衝突），兩端代碼生成：Python 用 `make proto` 生成到 `proto/python/`，Go 用 `make go-gen` 生成到 `gen/`。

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
    G->>E: Extract(text, today, lexicon_version)
    E-->>G: entities[候選] + fallback_phrases[]
    G->>E: Analyze + Embed(fallback_phrases)（批量一次）
    E-->>G: tokens + vectors
    G->>P: BM25 / 向量召回（每個片段）
    G->>G: RRF 融合 + 域加權 + 校準
    G->>E: Rank(entities, hybrid_candidates, request_domain_ids, lexicon_version)
    E-->>G: 排好序的候選 + accepted / needs_confirmation
    G->>P: 綁定展開 + query_log
    G-->>C: NormalizeResponse（與現在完全一致）
```

每次歸一化最多 4 次引擎調用（Extract、批量 Analyze、批量 Embed、Rank）。兜底片段已確認不在詞典中，召回時跳過詞典通道。換來的是：檢索 SQL 與融合在核心內，算法與模型在 Python 內，各自可獨立演進。

### 詞典同步

Go worker 在一個事務中遞增 `lexicon_state.version` 並為一批 outbox 事件填上該版本，提交後才請求引擎分詞。如果重試，沿用事件已記錄的版本。Go 查詢直接讀取當前已提交版本，查詢向量的快取鍵包含版本與文本。

引擎發現詞典落後時，攜帶 `X-Internal-Token` 直連 `GET http://core:8080/internal/v1/lexicon`。Go 使用專屬連接池，以同一 SQL 快照讀取版本、域、已發布術語與別名，即使公開 API 的連接正在等引擎也能完成回調。網關對 `/internal/` 返回 404。`Analyze` 的負版本用於別名入庫，只需文本歸一與拼音。

### 降級

| 引擎不可用時 | 對外行為 |
|--------------|----------|
| `/search` | HTTP 200，`degraded: true`。核心使用已發布名稱、英文名、別名及 PostgreSQL 全文索引，沿用域、主題、術語類型與有效數據集過濾。請求 `include: ["explain"]` 可見 `literal`、`bm25` 命中。 |
| `/normalize`、`/resolve` 與需要引擎的別名寫入 | 返回 503 Problem Details。MCP 的 `search_terms` 會提示可用已知名稱或別名查找，管理端會顯示降級提示。 |
| `/healthz` 與管理查詢 | 存活檢查回報 `engine.status=unavailable`，管理查詢持續服務。 |
| 索引 | 已提交的 outbox 事件保留，失敗批次的文件寫入回滾，引擎恢復後 worker 重試並確認事件。 |

## 5. 目錄結構與後續遷移位置

M2 的執行入口是 `cmd/semnexus-core/` 和 `cmd/semnexus-worker/`。下圖標示後續階段的預留位置，當前完整檔案樹見 [06 項目目錄結構](06-project-structure.md)。

```
SemNexus/
├── go.mod                      # module github.com/cjw331819353-ux/SemNexus
├── cmd/
│   ├── semnexus-core/          # REST + 內部詞典快照
│   ├── semnexus-worker/        # outbox 索引
│   ├── semnexus-mcp/           # Go MCP（M4）：stdio / streamable-http
│   └── semnexus-sync/          # 數據源同步 CLI / 常駐排程（M3）
├── internal/
│   ├── api/                    # 路由、中間件（鑑權、審計、Problem Details）
│   ├── app/                    # 用例：domain / term / binding / datasource / manifest / search / normalize
│   ├── domain/                 # 實體、狀態機、錯誤
│   ├── store/                  # pgx 連接池、事務、詞典快照、遷移（migrations/*.sql）
│   ├── indexer/                # 版本發布、搜尋文件重建與事件確認
│   ├── retrieval/              # BM25 / 向量 SQL、RRF、校準
│   ├── connectors/             # MySQL / StarRocks / Oracle / OpenAPI 連接器（M3）
│   ├── engine/                 # gRPC 客戶端、降級
│   └── mcp/                    # 工具、資源、prompts 與指南（M4）
├── proto/semnexus_proto/engine/v1/   # gRPC 契約（Go / Python 共用）
├── engine/                     # Python 智能引擎（uv 項目）
│   └── semnexus_engine/        # nlp / normalize / embedding / rerank / grpc server
├── gen/                        # Go gRPC 生成代碼
├── web/  skills/  docs/  deploy/  scripts/
└── tests/                      # contract/ 黑盒契約、acceptance/ 帳號與 OIDC 驗收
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
| **M2 檢索與歸一化** ✅ | Go 檢索 SQL + RRF + 校準；normalize / search / resolve 編排；worker 索引 | 契約測試全綠；評測集 Recall@5 / Top-1 與 Python 版持平（±1%） |
| **M3 數據綁定層** ✅ | 數據源、連接器（MySQL / StarRocks / Oracle / OpenAPI）、同步、清單導入、健康檢查 | ✅ 契約測試在 MySQL、Oracle、StarRocks 數倉上全綠，網關 `/api/v1` 全量切到 Go |
| **M4 MCP + 下線 Python service** ✅ | Go MCP（指南內容原樣遷移，`test_guides` 契約改寫為 Go 測試）；刪除 `service/` 與 `mcp/` 的 Python 實現 | MCP 契約測試全綠；只剩 `engine/` 是 Python |

## 8. 風險與應對

| 風險 | 應對 |
|------|------|
| 遷移期兩套實現並存 | 契約測試是唯一驗收標準；網關按路徑切流，正常部署只有 Go worker 消費索引事件。Python 實作保留作獨立契約與排序基線，M4 下線 |
| 跨進程延遲 | 批量接口（Analyze / Embed 一次處理多個片段）；引擎與核心同節點部署；P95 預算中為引擎留 15ms |
| 分詞不一致導致 BM25 失配 | 索引與查詢都只通過引擎的 Analyze 分詞，Go 側不做分詞 |
| 數據源範圍 | M3 起只支持 MySQL / StarRocks / Oracle（均有成熟的純 Go 驅動：go-sql-driver/mysql、go-ora）與 OpenAPI；新增數據庫類型時在 `internal/connectors` 增加一個 dialect |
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

## 12. M2 交付物與驗收

| 內容 | 位置與行為 |
|------|------------|
| 搜尋與批量解析 | `internal/app/search.go`、`internal/retrieval/`。詞典、全文、向量按術語做加權 RRF，公共域降權，純向量命中按相似度校準。查詢日誌可供既有反饋接口引用。 |
| 歸一化 | `internal/app/normalize.go`。引擎執行 Extract 與 Rank，Go 批量召回兜底片段，按 Unicode 字符偏移拼接標準名稱並展開有效字段和 API 綁定。 |
| 索引與詞典 | `cmd/semnexus-worker/`、`internal/indexer/`、`internal/store/lexicon.go`、遷移 `0003`。名稱、別名與定義按術語原子替換。舊的待辦事件自動取得版本。Go 處理 `/admin/reindex`；數據源排程在 M3 也遷至 Go。 |
| 切流 | `/search`、`/normalize`、`/resolve`、`/admin/reindex`、`/healthz` 由網關送到 Go。數據源、綁定、術語 context、OpenAPI 仍由 Python 提供。 |

`make contract` 驗證正常網關入口。`make contract CONTRACT_TARGET=python` 使用 Python 基線與其詞典快照。

`make eval` 讓兩個 worker 在相同演示資料上分別重建索引，再向兩套 REST 實作發送相同的標註查詢。使用 hash embedding、3 個域、8 個術語、36 條查詢，涵蓋繁簡、全形、口語、近音、同名跨域及定義。Python 與 Go 的 Recall@5 均為 100.00%，Top-1 均為 97.22%（35/36），34 筆搜尋文件與 4 個歸一化／解析響應相符。試點業務的真實查詢標註集仍待收集。

`make verify-m2` 另在隔離環境停止引擎，驗證降級搜尋、過濾、反饋、503 與待辦事件，然後重啟引擎並等待常駐 Go worker 自動補建。

## 13. M3 交付物與驗收

| 內容 | 位置與行為 |
|------|------------|
| 連接器 | `internal/connectors/`。SQL 方言由連接 URL scheme 決定：`mysql://`、`starrocks://`（MySQL 協議 + FE information_schema）、`oracle://`（go-ora，讀 `ALL_*` 字典視圖）；其他 scheme 拒絕。OpenAPI 解析器逐項移植自 Python（`$ref` 循環保護、`allOf` 合併、字段扁平化、保序），單元測試以 `scripts/demo/trade_api.yaml` 為基準。 |
| 用例 | `internal/app/datasources.go`、`datasets.go`、`termbindings.go`、`manifest.go`：數據源增刪改查與連接測試、同步差異（missing / restored、失效綁定、受影響術語重建索引）、數據集與字段登記、字段綁定 / 值映射、批量查綁定、術語 context、映射清單導入（冪等、原子、dry-run，每條保存點）。錯誤信息與 Python 版逐字一致。 |
| 同步 | `cmd/semnexus-sync`：`<code> [--dry-run]`、`--due`、`--watch`（Compose 的 `sync` 服務）。先讀元數據再開短事務寫入；失敗記為 `failed` 的同步記錄，信息脫敏。 |
| 演示數倉 | Compose 新增 `warehouse`（mysql:8.4），首次啟動執行 `scripts/demo/dw_schema.sql` 建 `dw`、`crm` 兩個庫與只讀賬號 `semnexus_ro`；`SEMNEXUS_DS_DEMO_DW_URL` 只配置在 Go 核心與同步進程。 |
| 切流 | 網關把 `/api/v1/*` 全部送到 Go；Python service 只負責 Alembic 遷移與 `/docs`、`/openapi.json`，M4 下線。 |

驗收：

- `make go-check`：gofmt、vet、單元測試（含連接器測試）通過。
- `make contract`：13 項契約測試經網關全綠，數據綁定用例使用 MySQL 數倉（`CONTRACT_WAREHOUSE=mysql`，默認）。
- `make contract CONTRACT_WAREHOUSE=oracle`：同一套用例在 Oracle Free 23（`gvenzl/oracle-free:23-slim`）上全綠，標識符按 Oracle 規則大寫。
- `make contract CONTRACT_WAREHOUSE=starrocks`：數據綁定用例在 StarRocks 3.3（`starrocks/allin1-ubuntu:3.3-latest`）上全綠，使用主鍵表，刪列 / 加列等待異步 schema change 完成。

## 14. M4 交付物與驗收

| 內容 | 位置與行為 |
|------|------------|
| Go MCP | `cmd/semnexus-mcp` + `internal/mcp`：11 個工具、3 個資源、6 個 prompts 與 server instructions，工具名、參數 schema、描述、返回裁剪與錯誤提示與 Python 版一致；指南原樣遷移到 `internal/mcp/guides/*.md`（`go:embed`），渲染結果與 Python 逐字比對一致。`test_server.py` / `test_guides.py` 改寫為 `internal/mcp/mcp_test.go`（內存傳輸 + 假後端，12 個用例）。Compose 的 `mcp` 服務、`make mcp-stdio`、插件 `.mcp.json` 使用 Go 二進制。 |
| 數據庫遷移 | `cmd/semnexus-migrate` + `internal/store/migrate.go`：Alembic 0001～0004 以 offline 模式導出為 `internal/store/migrations/*.sql`（`{{EMBEDDING_DIM}}` 運行時替換），每個文件一個事務，記錄在 `schema_migrations`，advisory lock 防並發。在 Alembic 管理的舊庫上首次運行時按 `alembic_version` 登記已執行版本，不重複執行。Compose 新增一次性服務 `migrate`，core / worker / sync 在其成功後啟動。 |
| API 文檔 | `/openapi.json` 為 Python 下線前導出的 REST 契約快照（嵌入 Go 核心），`/docs` 用 Swagger UI 渲染（靜態資源取自公共 CDN）。 |
| 下線 | 刪除 `service/`、`mcp/`；網關只剩 Go 上游；Python 鏡像只承載引擎，同時用於 Python 測試、lint 與演示數據腳本；`make eval` / `verify-m2`（Python 基線比對）退役，腳本保留在 git 歷史。 |

驗收：

- 遷移等價：空庫上 Alembic 與 `semnexus-migrate` 生成的 schema 經 `pg_dump -s` 比對完全一致；Alembic 管理的舊庫（含開發環境）被正確接管，重複執行無操作。
- `make go-check`、`make lint`（import-linter 3 條約束）、`make test`（引擎 26 項）通過。
- `make contract`：17 項契約測試在只有 Go 核心的環境中全綠（遷移由 `migrate` 執行）。
- `make auth-check`：本地帳號、會話、角色、CSRF、API 客戶端、OIDC 全流程與管理員恢復全部通過。
- 開發環境升級後 `make seed`、`/docs`、`/openapi.json` 與 Go MCP 經 streamable-http 的端到端調用正常。
