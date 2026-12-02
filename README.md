# SemNexus 語義管理平台

把業務黑話 / 口語（「大客」「GMV」「掉了多少」）轉換為**標準術語 → 數據字段 / 字段值**，按**業務域 / 主題域**組織，通過**混合檢索**對外提供服務，並以 **Service + MCP + Skill** 交付：**薄 Skill + 厚 MCP**——Skill 只是入口，怎麼調用、怎麼傳參、怎麼處理結果全部定義在 MCP 中。

設計文檔見 [docs/](docs/README.md)。

> **Go 遷移已完成（M0～M4）。** 平台核心全部由 Go 實現：REST、管理端鑑權、數據綁定層（MySQL / StarRocks / Oracle / OpenAPI）、索引 worker、數據源同步、數據庫遷移與 MCP Server。Python 只保留無狀態的智能語義引擎（分詞、詞典、向量、歸一化與消歧），通過 gRPC 調用。[遷移過程與交付物](docs/09-go-core-python-engine.md)

## 目錄

| 目錄 | 內容 |
|------|------|
| `cmd/`、`internal/` | Go API、索引 worker、數據源同步、連接器、數據庫遷移（`internal/store/migrations`）、檢索與歸一化編排、pgx 存取及引擎客戶端 |
| `cmd/semnexus-mcp`、`internal/mcp/` | MCP Server（Go，厚）：工具 + 用法指南（`get_usage_guide`）+ resources + prompts，只通過 REST 訪問平台 |
| `engine/` | Python 智能語義引擎（gRPC）：分詞、繁簡、拼音、詞典、歸一化與消歧、向量 |
| `proto/`、`gen/` | 引擎契約、Python 與 Go gRPC 生成代碼 |
| `tests/contract/`、`tests/acceptance/` | HTTP 契約、搜尋品質比對、引擎停機與恢復演練 |
| `sdk/` | Python 客戶端 |
| `skills/` | 唯一的入口 Skill `semnexus`（薄，只指向 `get_usage_guide`） |
| `plugin/` | 插件清單，`make plugin` 組裝 skills + MCP 配置 |
| `web/` | 管理端（React + Ant Design），nginx 同源代理 API |
| `deploy/` | Docker Compose、Dockerfile |

## 快速開始（只需 Docker）

首次部署可將 `.env.example` 複製為專案根目錄的 `.env`。例如設定 `PGDATABASE=semnexus_config`，內建 PostgreSQL、遷移與平台服務便會共用這個庫名。`PGUSER`、`PGPASSWORD`、`PGHOST`、`PGPORT` 分別設定帳號、密碼、主機和連線埠。`make up` 會載入根目錄的 `.env`，預設連到 `postgres:5432`。直接執行 Go 程式時，請匯出同名環境變數，預設連到 `localhost:5432`。

若設定 `SEMNEXUS_DATABASE_URL`，連線時會優先使用該字串。舊版 `.env` 若沿用範例中的 `localhost` 連線字串，請移除該行以啟用分項設定。內建 PostgreSQL 會在首次初始化空資料卷時建立指定的庫。要替已有資料的庫改名，先在 PostgreSQL 完成更名或將資料還原至新庫，再更新 `PGDATABASE` 並執行 `make up`。

```bash
make up      # 啟動 PostgreSQL、演示 MySQL 數倉、migrate、engine、core、worker、sync、gateway、web，自動執行遷移
make admin-invite  # 在終端取得第一個本地管理員 admin 的一次性設定密碼連結
make seed    # 寫入演示數據（公共 / 電商 / B2B 三個業務域）
```

- [管理端](http://localhost:8080) 使用帳號密碼或公司 OIDC 單一登入。首次開啟 `make admin-invite` 產生的連結，自訂密碼後即可在「帳號管理」邀請成員、調整角色及停用帳號。[帳號與 SSO 設定](docs/10-web-console.md#帳號與單一登入)
- REST 網關使用宿主機 `8000`，API 文檔見 [Swagger UI](http://localhost:8000/docs)。API 文檔由 Go 核心提供（`/openapi.json` 為 REST 契約快照）。
- Compose 內網使用 `core:8080` 和 `engine:50051`。引擎直連 core 的 `/internal/v1/lexicon` 拉取詞典，網關在 `/internal/` 返回 404。PostgreSQL 的宿主機對外埠預設與 `PGPORT` 相同，可用 `SEMNEXUS_POSTGRES_HOST_PORT` 單獨指定。演示 MySQL 數倉使用宿主機 `3307`。
- CLI、SDK 和 MCP 可繼續用服務 API Key。Compose 的本機示例提供 `dev-admin-key` 和 `dev-reader-key`，部署時以 `SEMNEXUS_API_KEYS` 指定服務憑據，設為空字串即可停用。

```bash
curl -s localhost:8000/api/v1/normalize \
  -H 'Authorization: Bearer dev-reader-key' -H 'Content-Type: application/json' \
  -d '{"text":"上個月大客的GMV掉了多少","domain":"ecommerce"}'
```

返回：`上月 / 高價值客戶（customer_level IN VIP3,VIP4）/ 成交總額（SUM(gmv_amt)）/ 環比變化`，以及時間範圍、置信度、待確認項。

引擎離線時，`POST /api/v1/search` 改用已發布名稱、別名和 PostgreSQL 全文索引，響應包含 `degraded: true`。管理端和 MCP 會顯示降級提示。`/normalize` 與 `/resolve` 此時返回 503。已提交的索引事件由 Go worker 在引擎恢復後補建。

`make seed` 也會建立 `ecommerce@demo-v1`。可用 `GET /api/v1/metrics/ecommerce:pay_amount_30d/explain?release=ecommerce@demo-v1` 查看近三十天支付金額的度量、規則、時間週期與物理字段。[電商元模型與查詢示例](docs/11-semantic-metamodel.md#8-電商演示模型) · [管理端建模與發布](docs/10-web-console.md#元模型操作)

啟用的銷售模型發布為 `ecommerce@demo-v2`。透過 `POST /api/v1/metrics:query` 或 MCP 的 `query_metric` 查詢 `ecommerce:sales_model`，可取得銷售額、依收貨或門店城市分組的結果，以及獨立基準的比對證據。[分析語義執行層與查詢示例](docs/13-analysis-execution.md)

## 接入物理數據源（數據綁定層）

支持 **MySQL、StarRocks、Oracle** 三種數據庫與 **OpenAPI** 接口。`make seed` 會註冊 MySQL 數據源 `demo_dw` 與 OpenAPI 數據源 `trade_api`，同步後用 v3 清單建立電商模型、欄位綁定與發布。歷史版本 `demo-v1` 沿用原映射清單。[v3 演示清單](scripts/demo/metamodel-v3.yaml) · [簡化建模](docs/14-simplified-modeling.md)

管理員可在「數據源」頁新增或編輯連線，也可以使用 REST。下例假設已將唯讀帳號密碼以 `SALES_DB_PASSWORD` 注入 Compose 的 `core` 與 `sync` 服務。

```bash
# 註冊 MySQL 並指定要同步的 Schema
curl -s localhost:8000/api/v1/datasources -H 'Authorization: Bearer dev-admin-key' -H 'Content-Type: application/json' \
  -d '{"code":"sales","name":"銷售庫","kind":"sql","config":{"driver":"mysql","host":"db.example.com","port":3306,"database":"sales","schema":"sales","username":"sales_reader","password_ref":"env:SALES_DB_PASSWORD"},"sync_interval_minutes":60}'
```

```bash
curl -s -X POST 'localhost:8000/api/v1/datasources/sales:sync' -H 'Authorization: Bearer dev-admin-key'
```

```bash
# 導入映射清單（先 dry_run 校驗）
curl -s -X POST 'localhost:8000/api/v1/bindings:import?dry_run=true' -H 'Authorization: Bearer dev-admin-key' \
  -H 'Content-Type: application/yaml' --data-binary @my_bindings.yaml
```

在「數據源 → 新建數據源 → API 接口」填入 Base URL，便可配置多個取數接口。選擇 HTTP 方法並填寫路徑，例如用 `GET /orders/{id}` 取得訂單詳情，或用 `POST /orders/search` 提交搜尋條件。接口可共用 Header、固定 Bearer Token 或先取證再認證。已有 OpenAPI 文件的來源也可直接匯入。[接口設定與取證範例](docs/08-data-binding.md)

## 測試與檢查

```bash
make test               # Python 引擎單元測試
make contract           # 經網關驗收公開 API，使用獨立資料庫與 MySQL 測試數倉
make contract CONTRACT_WAREHOUSE=oracle      # 數據綁定用例換成 Oracle（starrocks 同理）
make go-check           # Go 格式、vet、單元測試
make go-gen             # 重新生成 Go gRPC 代碼
make web-dev            # Vite 熱更新，宿主機 5173
make web-check          # TypeScript 檢查與前端構建
make auth-check         # 經兩層網關驗證帳號、角色、停用與完整 OIDC 登入
make proto              # 修改 engine.proto 後重新生成 Python gRPC 代碼
make lint               # ruff + import-linter（分層與包依賴約束）
```

## 接入 Agent（MCP + Skill）

MCP Server 是單個 Go 二進制 `semnexus-mcp`，默認 stdio。安裝後在 Agent 中配置：

```bash
go install github.com/cjw331819353-ux/SemNexus/cmd/semnexus-mcp@latest
```

```json
{
  "mcpServers": {
    "semnexus": {
      "command": "semnexus-mcp",
      "env": {
        "SEMNEXUS_BASE_URL": "http://localhost:8000/api/v1",
        "SEMNEXUS_API_KEY": "dev-reader-key",
        "SEMNEXUS_DEFAULT_DOMAIN": "ecommerce"
      }
    }
  }
}
```

沒有 Go 環境時可執行 `make mcp-stdio`，以容器連到宿主機網關。使用根目錄 `.env` 的遠程部署可執行 `docker compose --env-file .env -f deploy/docker-compose.yml --profile mcp up -d mcp`，Streamable HTTP 端點為 `http://localhost:8001/mcp`。

`make plugin` 生成 `dist/semnexus-plugin`（入口 Skill + `.mcp.json`）。其中 `.mcp.json` 直接調用 PATH 上的 `semnexus-mcp`。

**修改 Agent 的用法**（流程、參數說明、錯誤處理）只需改 `internal/mcp/guides/*.md` 或 `internal/mcp/tools.go` 中的工具描述，Skill 不用改；`internal/mcp/mcp_test.go` 會校驗指南引用的工具都存在、Skill 保持精簡。

## 使用真實 Embedding 模型

默認的 `hash` 向量只用於開發，只具備字面相似能力。生產環境請部署 bge-m3（TEI / vLLM / Xinference 等提供 OpenAI 兼容 `/embeddings` 的服務）：

```bash
SEMNEXUS_EMBEDDING_PROVIDER=openai
SEMNEXUS_EMBEDDING_BASE_URL=http://embedding:8080/v1
SEMNEXUS_EMBEDDING_MODEL=bge-m3
SEMNEXUS_EMBEDDING_DIM=1024
```

切換後使用管理員 Key 執行 `POST /api/v1/admin/reindex` 全量重建向量。使用根目錄 `.env` 時也可執行 `docker compose --env-file .env -f deploy/docker-compose.yml run --rm worker --reindex-all --once`，等待 Go worker 排空積壓後退出。
