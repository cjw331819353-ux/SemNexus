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
├── cmd/semnexus-migrate/              # Go 數據庫遷移（取代 Alembic，兼容既有 alembic_version）
├── internal/
│   ├── api/                           # 路由、API Key、Problem Details、參數校驗
│   ├── app/                           # 管理、搜尋、歸一化、解析、查詢日誌、數據源 / 數據集 / 綁定 / 映射清單
│   ├── connectors/                    # MySQL / StarRocks / Oracle / OpenAPI 連接器（只讀元數據）
│   ├── domain/                        # 角色、生命週期與業務錯誤
│   ├── engine/                        # gRPC 客戶端
│   ├── indexer/                       # outbox 版本發布、搜尋文件重建及事件確認
│   ├── retrieval/                     # PostgreSQL 全文、向量、字面降級與加權 RRF
│   ├── config/                        # 環境配置
│   └── store/                         # pgx 連接池、事務、引擎詞典快照、遷移執行器
│       └── migrations/*.sql           #   0001 初始表、0002 數據綁定、0003 outbox 詞典版本、0004 管理端帳號
├── gen/semnexus_proto/engine/v1/       # Go gRPC 生成代碼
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
├── tests/acceptance/                  # 管理端帳號與 OIDC 全流程驗收（make auth-check）
│
├── cmd/semnexus-mcp/                  # ② MCP Server（Go，厚）：stdio / streamable-http（/mcp）
├── internal/mcp/                     #   工具、資源、prompts、返回裁剪、REST 客戶端
│   └── guides/*.md                    #   用法指南（唯一事實來源，go:embed）
├── sdk/semnexus_client/               # Python REST 客戶端（演示數據腳本與外部 Python 腳本使用）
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
    skills -->|只指向 get_usage_guide| mcp[Go MCP]
    mcp -->|HTTP| gateway
    sdk -->|HTTP| gateway
    web -->|HTTP| gateway
    gateway --> core[Go 核心]
    core -->|gRPC| engine
    engine -->|詞典快照| core
```

- Go 核心獨佔 PostgreSQL（遷移由 `semnexus-migrate` 執行），透過 `proto/` 的契約調用引擎；引擎無狀態、不連數據庫。
- Go MCP 只通過 REST 訪問平台，不 import 核心的 `internal/app` / `internal/store`；
- Go 核心分層：`api → app → retrieval | connectors | store → domain`；引擎內 `server → servicer → lexicon_cache | dictionary → normalize → nlp`；核心與引擎互不 import，下層不得引用上層（import-linter 已配置，`make lint` 檢查）。

## 模塊職責速查

| 目錄 | 放什麼 | 不放什麼 |
|------|-------|---------|
| `internal/api` | 路由、鑑權、參數校驗、Problem Details | 業務規則、SQL |
| `internal/app` | 用例、事務、調用多個組件 | HTTP 細節 |
| `internal/domain` | 角色、狀態機、取值約束、業務錯誤 | 數據庫、網絡 |
| `internal/retrieval` · `internal/indexer` | SQL 召回與融合、從 outbox 重建搜尋索引 | 中文語言模型 |
| `engine/semnexus_engine` | 分詞、詞典、向量、實體提取與消歧 | 業務資料寫入 |
| `internal/mcp` | 工具、參數 schema 與描述、用法指南、錯誤處理建議、多次調用的編排、返回裁剪 | 歸一化 / 消歧 / 打分等業務判斷 |
| `skills/` | 觸發場景、指向 `get_usage_guide` 的入口說明 | 工具參數、工作流、腳本、密鑰、地址 |
