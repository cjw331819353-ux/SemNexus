# SemNexus 語義管理平台

把業務黑話 / 口語（「大客」「GMV」「掉了多少」）轉換為**標準術語 → 數據字段 / 字段值**，按**業務域 / 主題域**組織，通過**混合檢索**對外提供服務，並以 **Service + MCP + Skill** 交付：**薄 Skill + 厚 MCP**——Skill 只是入口，怎麼調用、怎麼傳參、怎麼處理結果全部定義在 MCP 中。

設計文檔見 [docs/](docs/README.md)。

> **M1 已完成。** 網關把業務域、主題域、術語生命週期、別名、建議與反饋交給 Go 核心，語義查詢與數據綁定由 Python service 處理。兩者共用 PostgreSQL 和同一個 gRPC 智能引擎。[遷移進度與交付物](docs/09-go-core-python-engine.md)

## 目錄

| 目錄 | 內容 |
|------|------|
| `cmd/semnexus-core/`、`internal/` | Go HTTP 入口、管理用例、pgx 存取與引擎客戶端 |
| `service/` | Python REST 基線、語義查詢、數據綁定、索引與同步、Alembic 遷移 |
| `mcp/` | MCP Server（厚）：工具 + 用法指南（`get_usage_guide`）+ resources + prompts，只通過 `sdk` 調 REST |
| `engine/` | Python 智能語義引擎（gRPC）：分詞、繁簡、拼音、詞典、歸一化與消歧、向量 |
| `proto/`、`gen/` | 引擎契約、Python 與 Go gRPC 生成代碼 |
| `tests/contract/` | 黑盒 HTTP 契約測試（Go 遷移的驗收標準） |
| `sdk/` | Python 客戶端 |
| `skills/` | 唯一的入口 Skill `semnexus`（薄，只指向 `get_usage_guide`） |
| `plugin/` | 插件清單，`make plugin` 組裝 skills + MCP 配置 |
| `web/` | 管理端（React + Ant Design），nginx 同源代理 API |
| `deploy/` | Docker Compose、Dockerfile |

## 快速開始（只需 Docker）

```bash
make up      # 啟動 PostgreSQL、engine、service、worker、core、gateway、web，自動執行遷移
make seed    # 寫入演示數據（公共 / 電商 / B2B 三個業務域）
```

- 管理端：http://localhost:8080（首次打開設置 API Key），說明見 [docs/10-web-console.md](docs/10-web-console.md)
- REST 網關使用宿主機 `8000`，API 文檔見 [Swagger UI](http://localhost:8000/docs)。響應頭 `X-SemNexus-Backend` 顯示請求由 `go` 或 `python` 處理。
- Compose 內網使用 `core:8080`、`service:8000` 和 `engine:50051`。引擎直連 service 的 `/internal/v1/lexicon` 拉取詞典，網關在 `/internal/` 返回 404。宿主機 `5432` 連 PostgreSQL。
- 開發 API Key：`dev-admin-key`（admin）、`dev-reader-key`（reader），配置見 `deploy/docker-compose.yml`

```bash
curl -s localhost:8000/api/v1/normalize \
  -H 'Authorization: Bearer dev-reader-key' -H 'Content-Type: application/json' \
  -d '{"text":"上個月大客的GMV掉了多少","domain":"ecommerce"}'
```

返回：`上月 / 高價值客戶（customer_level IN VIP3,VIP4）/ 成交總額（SUM(gmv_amt)）/ 環比變化`，以及時間範圍、置信度、待確認項。

## 接入物理數據源（數據綁定層）

`make seed` 已演示完整流程：註冊 SQL 數據源 `demo_dw` 與 OpenAPI 數據源 `trade_api` → 同步表結構 / 接口 → 導入映射清單 [`scripts/demo/bindings.yaml`](scripts/demo/bindings.yaml)。接入自己的數據源：

```bash
# 1. 憑據放環境變量（service / worker 進程），平台只存引用
export SEMNEXUS_DS_SALES_URL='mysql+pymysql://user:***@host:3306/sales'
```

```bash
# 2. 註冊並同步（admin key）
curl -s localhost:8000/api/v1/datasources -H 'Authorization: Bearer dev-admin-key' -H 'Content-Type: application/json' \
  -d '{"code":"sales","name":"销售库","kind":"sql","credential_ref":"env:SEMNEXUS_DS_SALES_URL","config":{"schemas":["sales"]},"sync_interval_minutes":60}'
```

```bash
curl -s -X POST 'localhost:8000/api/v1/datasources/sales:sync' -H 'Authorization: Bearer dev-admin-key'
```

```bash
# 3. 導入映射清單（先 dry_run 校驗）
curl -s -X POST 'localhost:8000/api/v1/bindings:import?dry_run=true' -H 'Authorization: Bearer dev-admin-key' \
  -H 'Content-Type: application/yaml' --data-binary @my_bindings.yaml
```

OpenAPI 數據源用 `"kind":"openapi"`，`config` 給 `spec`（內聯文檔）或 `spec_url`。詳見 [docs/08-data-binding.md](docs/08-data-binding.md)。

## 測試與檢查

```bash
make test               # 單元測試：service / mcp / engine
make contract           # Python 基線（獨立臨時環境）
make contract CONTRACT_TARGET=gateway  # 經網關驗收 Go 與 Python 分流
make go-check           # Go 格式、vet、單元測試
make go-gen             # 重新生成 Go gRPC 代碼
make web-dev            # Vite 熱更新，宿主機 5173
make web-check          # TypeScript 檢查與前端構建
make proto              # 修改 engine.proto 後重新生成 Python gRPC 代碼
make lint               # ruff + import-linter（分層與包依賴約束）
```

## 接入 Agent（MCP + Skill）

本地開發直接用倉庫裡的 MCP（需本機安裝 [uv](https://docs.astral.sh/uv/)）：

```json
{
  "mcpServers": {
    "semnexus": {
      "command": "uv",
      "args": ["run", "--directory", "/path/to/SemNexus", "semnexus-mcp"],
      "env": {
        "SEMNEXUS_BASE_URL": "http://localhost:8000/api/v1",
        "SEMNEXUS_API_KEY": "dev-reader-key",
        "SEMNEXUS_DEFAULT_DOMAIN": "ecommerce"
      }
    }
  }
}
```

遠程部署：`docker compose -f deploy/docker-compose.yml --profile mcp up -d mcp`，Streamable HTTP 端點為 `http://localhost:8001/mcp`。

`make plugin` 生成 `dist/semnexus-plugin`（入口 Skill + `.mcp.json`）。其中 `.mcp.json` 使用 `uvx --from semnexus-mcp`，需要先把 `semnexus-mcp`、`semnexus-client` 發布到內部 PyPI。

**修改 Agent 的用法**（流程、參數說明、錯誤處理）只需改 `mcp/semnexus_mcp/guides.py` 或工具描述，Skill 不用改；`mcp/tests/test_guides.py` 會校驗指南引用的工具都存在、Skill 保持精簡。

## 使用真實 Embedding 模型

默認的 `hash` 向量只用於開發，只具備字面相似能力。生產環境請部署 bge-m3（TEI / vLLM / Xinference 等提供 OpenAI 兼容 `/embeddings` 的服務）：

```bash
SEMNEXUS_EMBEDDING_PROVIDER=openai
SEMNEXUS_EMBEDDING_BASE_URL=http://embedding:8080/v1
SEMNEXUS_EMBEDDING_MODEL=bge-m3
SEMNEXUS_EMBEDDING_DIM=1024
```

切換後執行 `POST /api/v1/admin/reindex` 全量重建向量。
