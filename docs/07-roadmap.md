# 07 · 實施路線、風險與待決事項

M6 的里程碑、遷移與驗收條件見[元模型改造計畫](12-metamodel-gap-analysis.md)。

## 1. 分階段計劃

### P0 · MVP（約 4~5 週，2 名後端）

目標：一個業務域跑通「黑話 → 標準術語 → 字段」並能被 Agent 調用。

| 週 | 交付 |
|----|------|
| W1 | 工程骨架（uv workspace、docker-compose、Alembic）；業務域 / 主題域 / 術語 / 別名 / 綁定 CRUD；API Key 認證 |
| W2 | 預處理 + 詞典 AC 匹配 + jieba 詞典熱加載；outbox + indexer；BM25、向量（bge-m3）兩路召回 |
| W3 | RRF 融合、域過濾、`/search`、`/normalize`（規則：常用時間表達式）；Excel 導入 |
| W4 | `sdk/`、`mcp/`（讀工具 + `submit_feedback`）；MCP 用法指南（`get_usage_guide`）+ 入口 Skill `semnexus`；plugin 打包 |
| W5 | 試點域數據導入（建議 ≥ 300 術語、≥ 1000 別名）；標註評測集；調參；`query_log` |

驗收：試點域 Recall@5 ≥ 90%，Top-1 ≥ 80%；normalize P95 < 200ms；Claude Code 安裝插件後能用口語完成一次查數問答。

### P1 · 可運營（約 4~6 週，+1 前端）

- 審核流（draft → review → published）、版本、審計日誌；
- 管理端 Web：術語樹、別名管理、建議審核、導入差異報告、檢索調試頁（顯示各通道排名）；
- `suggest_alias`、未命中挖掘任務、反饋驅動的採納率特徵；
- 重排模型；完善 MCP 指南中的 `sql`、`curation` 主題，按試點反饋迭代工具描述；
- ~~數據源接入：SQL 表結構與 OpenAPI 接口同步、表字段 / API 映射清單~~（已提前完成，見 [08](08-data-binding.md)）；對接企業數據目錄（DataHub / OpenMetadata）；
- 按業務域的細粒度權限，MCP Streamable HTTP + OAuth。

### P2 · 規模化與智能化

- LLM 兜底消歧（候選約束輸出）；
- 多租戶；OpenSearch / Milvus 檢索後端；
- 術語知識圖譜（上下位推理，如問「利潤」時提示細分口徑）；
- 評測自動化與線上 A/B（通道權重、閾值）；
- 與指標平台 / 語義層（如 dbt Semantic Layer、Cube）雙向同步。

### M5 · 統一語義元模型

M5.1 至 M5.4 已實作。術語可帶結構化定義，審核通過後固定版本。業務域發布會凍結依賴、映射和實體關係，REST、MCP 和管理端都支援讀取同一發布。

`make seed` 建立含四項指標的 `ecommerce@demo-v1`。管理端可從電商清單建立草稿、編輯條件樹、檢視版本差異、發布及匯出 YAML。[管理端操作](10-web-console.md#元模型操作) · [里程碑與驗收](11-semantic-metamodel.md#9-實施步驟與驗收)

### M6 · 口徑、證據與分析模型

M6.1 至 M6.8 已實作，資料庫遷移為 `0008` 至 `0015`。銷售演示涵蓋歧義澄清、事件時間、收貨與門店兩條區域路徑、半可加庫存、同比、客戶分級、來源漂移、批次審批及發布回復。每期的端對端驗收位於 `tests/contract/test_m6*.py`。[改造計畫](12-metamodel-gap-analysis.md) · [模型與演示](11-semantic-metamodel.md#15-m6-模型證據與發布)

### 分析語義執行層

第 3.11 節的 QuerySpec、SQL 執行、基準自動比對與 MCP 查詢共用固定的模型發布。[設計與驗收](13-analysis-execution.md)

## 2. 風險與應對

| 風險 | 影響 | 應對 |
|------|------|------|
| 冷啟動詞庫質量不足 | 效果差、失去業務信任 | 試點只選一個域、找業務專家集中整理；導入模板 + 從歷史 SQL / 報表名 / 數據字典自動抽取候選 |
| 同一黑話跨域歧義 | 錯誤映射導致錯數 | 別名作用域 + 上下文消歧 + 低置信必須確認；MCP 指南與工具描述強制「確認前不查數」 |
| Agent 污染詞庫 | 詞庫被錯誤建議淹沒 | MCP 無直接寫權限，建議必須審核；建議按來源限流 |
| 索引與數據不一致 | 新術語查不到 / 已刪仍可查 | outbox 事務一致；indexer 冪等重試；定時全量校驗任務 |
| 簡繁 / 中英混寫 | 漏召回 | 統一簡體索引；別名中顯式登記英文縮寫；評測集覆蓋混寫 |
| Embedding 模型更換 | 向量需全量重建 | `search_doc` 記錄 `embedding_model` 版本；雙寫新列後切換 |
| 治理流程無人維護 | 詞庫腐化 | 每域指定負責人；週報（未命中 Top 20、待審積壓）推送給負責人 |

## 3. 待決事項（需要你確認）

1. **部署環境**：是否必須私有化 / 離線？決定 Embedding 用本地 bge-m3（需 GPU 或較強 CPU）還是 API 服務。
2. **已有數據資產平台**：是否已有數據目錄 / 指標平台？若有，數據集與字段應同步而非在本平台手工維護。
3. **調用方**：主要是內部 Agent（Claude / 自研）還是也有 BI、搜索框？影響 MCP 部署形態（stdio 分發 vs 遠程 HTTP）。
4. **認證體系**：對接哪種 IAM（LDAP / OIDC / 企業微信 / 釘釘 / 飛書）？
5. **規模預估**：首年預計多少業務域、術語數、日查詢量？決定是否 P0 就引入 OpenSearch。
6. **技術棧偏好**：團隊若以 Java 為主，service 可改 Spring Boot + PG，但中文 NLP / 向量 / MCP 生態上 Python 仍更順手，建議至少檢索與 MCP 部分用 Python。
