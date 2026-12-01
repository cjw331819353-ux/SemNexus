# 06 · 項目目錄結構

Go 核心和 Python uv workspace 共用此儲存庫。以下目錄對應目前交付的服務，後續遷移位置見 [09 第 5 節](09-go-core-python-engine.md)。

```
SemNexus/
├── docs/                              # 設計文檔（本目錄）
│
├── go.mod / go.sum                    # Go 1.24.8
├── cmd/semnexus-core/                 # Go REST 和內部詞典快照入口
├── cmd/semnexus-worker/               # Go 索引 worker，支援 --once / --reindex-all
├── cmd/semnexus-sync/                 # Go 數據源同步：<code> [--dry-run] / --due / --watch
├── internal/
│   ├── api/                           # 路由、API Key、Problem Details、參數校驗
│   ├── app/                           # 管理、搜尋、歸一化、解析、查詢日誌、數據源 / 數據集 / 綁定 / 映射清單
│   ├── connectors/                    # MySQL / StarRocks / Oracle / OpenAPI 連接器（只讀元數據）
│   ├── domain/                        # 角色、生命週期與業務錯誤
│   ├── engine/                        # gRPC 客戶端
│   ├── indexer/                       # outbox 版本發布、搜尋文件重建及事件確認
│   ├── retrieval/                     # PostgreSQL 全文、向量、字面降級與加權 RRF
│   ├── config/                        # 環境配置
│   └── store/                         # pgx 連接池、事務、引擎詞典快照
├── gen/semnexus_proto/engine/v1/       # Go gRPC 生成代碼
├── service/                           # Alembic 遷移與 Python REST 基線（M4 下線）
│   ├── pyproject.toml                 #   命令：semnexus-api / semnexus-worker
│   ├── alembic.ini
│   ├── migrations/versions/          # 0001 初始表、0002 數據綁定、0003 outbox 詞典版本
│   ├── semnexus/
│   │   ├── main.py                    #   FastAPI 入口、Problem Details 錯誤處理
│   │   ├── config.py                  #   pydantic-settings（SEMNEXUS_* 環境變量）
│   │   ├── api/                       #   接口層：參數校驗、鑑權、提交事務
│   │   │   ├── deps.py                #     API Key → Principal、DB 會話、詞典注入、commit+同步索引
│   │   │   └── v1/
│   │   │       ├── domains.py         #     業務域 / 主題域（樹、移動、刪除校驗）
│   │   │       ├── terms.py           #     術語 CRUD、submit/approve/reject/deprecate、別名
│   │   │       ├── bindings.py        #     數據集、字段綁定、值映射、/bindings/lookup
│   │   │       ├── semantic.py        #     /search /normalize /resolve /feedback /suggestions
│   │   │       └── admin.py           #     /admin/reindex
│   │   ├── schemas/                   #   Pydantic 請求 / 響應模型（OpenAPI 來源）
│   │   ├── domain/                    #   純領域規則（無 IO）
│   │   │   ├── enums.py               #     術語類型、狀態、角色
│   │   │   ├── errors.py              #     NotFound / Conflict / Forbidden …
│   │   │   └── lifecycle.py           #     術語狀態機
│   │   ├── app/                       #   應用服務（用例編排）
│   │   │   ├── common.py              #     Principal、審計、outbox 入隊
│   │   │   ├── domain_service.py
│   │   │   ├── term_service.py        #     術語 + 別名
│   │   │   ├── binding_service.py     #     數據集 + 綁定（引用解析、API 校驗、排除失效字段）
│   │   │   ├── datasource_service.py  #     數據源 CRUD、連通性測試、同步差異比對、健康檢查
│   │   │   ├── manifest_service.py    #     映射清單導入（冪等、原子、dry-run）
│   │   │   ├── lexicon_service.py     #     Python 基線的詞典版本與快照
│   │   │   ├── index_service.py       #     outbox → search_doc（分詞 + 向量）
│   │   │   ├── search_service.py      #     檢索、resolve、查詢日誌
│   │   │   ├── normalize_service.py   #     歸一化 + 綁定展開
│   │   │   └── feedback_service.py    #     反饋、別名建議與審核
│   │   ├── connectors/                #   數據綁定層連接器（只讀元數據，不寫平台庫）
│   │   │   ├── base.py                #     DatasetSpec / FieldSpec / Connector 協議
│   │   │   ├── sql.py                 #     SQLAlchemy Inspector：表 / 視圖 / 列 / 主鍵 / 註釋
│   │   │   ├── openapi.py             #     OpenAPI 3 解析：operation → api 數據集
│   │   │   └── secrets.py             #     憑據引用解析、明文鍵檢查、脫敏
│   │   ├── retrieval/                 #   混合檢索
│   │   │   ├── base.py                #     Retriever 協議、PreparedQuery、FusedHit
│   │   │   ├── dict_engine.py         #     詞典通道適配器（調用引擎 DictSearch）
│   │   │   ├── pg.py                  #     BM25（tsvector）+ 向量（pgvector）
│   │   │   ├── fusion.py              #     加權 RRF + 域加權
│   │   │   └── hybrid.py              #     編排 + Reranker 接口（P1 接 bge-reranker）
│   │   ├── infra/
│   │   │   ├── db.py                  #     數據庫引擎與會話
│   │   │   ├── engine.py              #     智能語義引擎 gRPC 客戶端
│   │   │   └── orm.py                 #     ORM 映射
│   │   └── workers/
│   │       ├── indexer.py             #     outbox 消費（--once / --reindex-all）
│   │       └── sync.py                #     數據源同步 CLI 與到期排程
│   └── tests/
│       └── unit/                      # 連接器、生命週期、檢索融合
│
├── engine/                            # Python 智能語義引擎（gRPC，無狀態）
│   ├── semnexus_engine/
│   │   ├── nlp/                       #   繁簡 / 全半角 / 拼音、jieba 分詞、內存詞典、Embedding
│   │   ├── normalize/                 #   規則、消歧、歸一化管線（extract / rank）
│   │   ├── dictionary.py              #   詞典召回通道
│   │   ├── lexicon_cache.py           #   按版本從核心拉取詞典快照
│   │   ├── servicer.py / server.py    #   gRPC 實現與入口 semnexus-engine
│   │   └── config.py
│   └── tests/
│
├── proto/
│   ├── semnexus_proto/engine/v1/engine.proto   # 核心 ↔ 引擎契約
│   └── python/                        # 生成的 Python 代碼（make proto）
│
├── tests/contract/                    # 黑盒 HTTP 契約測試（Go 遷移驗收標準）
├── tests/acceptance/                  # 比對 Python / Go 索引、搜尋評分並演練引擎停機
│
├── mcp/                               # ② MCP Server（厚）：工具 + 用法的唯一事實來源（包名 semnexus-mcp，mcp SDK v2）
│   ├── semnexus_mcp/
│   │   ├── server.py                  #   MCPServer 實例、instructions、stdio / streamable-http
│   │   ├── guides.py                  #   用法指南：overview / normalize / sql / api / lookup / curation / parameters
│   │   ├── tools.py                   #   11 個工具（含入口 get_usage_guide、get_dataset、extract_glossary_candidates）
│   │   ├── resources.py               #   semnexus://guide/{topic}、domains、terms/{id}
│   │   ├── prompts.py                 #   6 個工作流模板（由 guides 生成）
│   │   ├── calls.py                   #   調用 service、錯誤 → 帶處理建議的 ToolError
│   │   ├── shaping.py                 #   返回值裁剪，控制 token
│   │   └── config.py                  #   環境變量、SDK 客戶端
│   └── tests/
│       ├── test_server.py             #   MockTransport 契約測試：工具、參數描述、錯誤提示
│       └── test_guides.py             #   指南 ↔ 工具一致性、Skill 保持「薄」
│
├── sdk/semnexus_client/               # 共享 Python 客戶端（mcp 與 seed 腳本共用）
│
├── skills/                            # ③ Skill（薄）：只有一個入口
│   └── semnexus/SKILL.md              #   觸發場景 + 「先調 get_usage_guide」+ MCP 不可用時的兜底
│
├── plugin/                            # 插件清單 + .mcp.json；make plugin 組裝到 dist/
├── web/                               # 管理端：React + Ant Design
├── deploy/
│   ├── docker-compose.yml             # 平台、網關、管理端與可選 MCP
│   ├── docker-compose.contract.yml    # 隔離的契約測試環境
│   ├── gateway/nginx.conf             # /api/v1 全部到 Go，/docs 到 Python，限制內部接口
│   ├── docker/                        # Go 與 Python Dockerfile
│   └── postgres/init.sql
├── scripts/
│   ├── seed_demo.py                   # 演示數據：術語 → 數據源同步 → 清單導入（冪等）
│   └── demo/                          # 演示數倉 DDL、OpenAPI 文檔、映射清單 bindings.yaml
├── pyproject.toml                     # uv workspace、ruff、pytest、import-linter 契約
├── uv.lock
├── Makefile
└── README.md
```

## 依賴方向（強約束）

```mermaid
flowchart LR
    skills -->|只指向 get_usage_guide| mcp
    mcp --> sdk
    sdk -->|HTTP| gateway
    web -->|HTTP| gateway
    gateway --> core[Go 核心] & service[Python service]
    core & service -->|gRPC| engine
    engine -->|詞典快照| core
```

- Go 核心與 Python service 共用 PostgreSQL，透過 `proto/` 的契約調用引擎。
- `mcp` 只依賴 `sdk`，**禁止** import `semnexus`（service）——用 import-linter 在 CI 中檢查；
- `service` 內部分層：`api → app → retrieval | connectors → domain`；引擎內 `server → servicer → lexicon_cache | dictionary → normalize → nlp`；核心與引擎互不 import，下層不得引用上層（import-linter 已配置，`make lint` 檢查）。

## 模塊職責速查

| 目錄 | 放什麼 | 不放什麼 |
|------|-------|---------|
| `service/semnexus/api` | 路由、鑑權依賴、DTO 轉換 | 業務規則、SQL |
| `service/semnexus/app` | 用例、事務、調用多個組件 | HTTP 細節 |
| `service/semnexus/domain` | 實體、狀態機、校驗規則 | 數據庫、網絡 |
| `internal/retrieval` · `internal/indexer` | SQL 召回與融合、從 outbox 重建搜尋索引 | 中文語言模型 |
| `engine/semnexus_engine` | 分詞、詞典、向量、實體提取與消歧 | 業務資料寫入 |
| `mcp/` | 工具、參數 schema 與描述、用法指南、錯誤處理建議、多次調用的編排、返回裁剪 | 歸一化 / 消歧 / 打分等業務判斷 |
| `skills/` | 觸發場景、指向 `get_usage_guide` 的入口說明 | 工具參數、工作流、腳本、密鑰、地址 |
