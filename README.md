# SemNexus 語義管理平台

把業務黑話 / 口語（「大客」「GMV」「掉了多少」）轉換為**標準術語 → 數據字段 / 字段值**，按**業務域 / 主題域**組織，通過**混合檢索**對外提供服務，並以 **Service + MCP + Skill** 交付：**薄 Skill + 厚 MCP**——Skill 只是入口，怎麼調用、怎麼傳參、怎麼處理結果全部定義在 MCP 中。

設計文檔見 [docs/](docs/README.md)。

## 目錄

| 目錄 | 內容 |
|------|------|
| `service/` | 核心服務（FastAPI + PostgreSQL/pgvector）：術語管理、歸一化、混合檢索、索引 worker |
| `mcp/` | MCP Server（厚）：工具 + 用法指南（`get_usage_guide`）+ resources + prompts，只通過 `sdk` 調 REST |
| `sdk/` | Python 客戶端 |
| `skills/` | 唯一的入口 Skill `semnexus`（薄，只指向 `get_usage_guide`） |
| `plugin/` | 插件清單，`make plugin` 組裝 skills + MCP 配置 |
| `deploy/` | Docker Compose、Dockerfile |

## 快速開始（只需 Docker）

```bash
make up      # 啟動 postgres + service + worker，自動執行遷移
make seed    # 寫入演示數據（公共 / 電商 / B2B 三個業務域）
```

- API 文檔：http://localhost:8000/docs
- 開發 API Key：`dev-admin-key`（admin）、`dev-reader-key`（reader），配置見 `deploy/docker-compose.yml`

```bash
curl -s localhost:8000/api/v1/normalize \
  -H 'Authorization: Bearer dev-reader-key' -H 'Content-Type: application/json' \
  -d '{"text":"上個月大客的GMV掉了多少","domain":"ecommerce"}'
```

返回：`上月 / 高價值客戶（customer_level IN VIP3,VIP4）/ 成交總額（SUM(gmv_amt)）/ 環比變化`，以及時間範圍、置信度、待確認項。

## 測試與檢查

```bash
make test               # 單元 + MCP 契約測試
make test-integration   # 真實 PostgreSQL 端到端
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
