# 05 · 對外接口：Service · MCP · Skills

術語建立、局部修改與模型清單都接受治理欄位。清單使用 `concepts` 登記概念，`resolve` 結果的 `need_confirm` 和 `clarification` 提供多義詞的澄清問題。搜尋結果可從 `term.validity` 讀取生效期提示。版本與發布回應的 `content_hash` 是 SHA-256 內容摘要。

實體 `spec` 的 `event_time_attr` 等時間角色接受術語引用，`alternate_keys` 以 `key_name` 和有序 `attrs` 描述備用鍵。屬性 `value_domain.kind` 支援 `free`、`enumeration`、`range`、`pattern`。清單的 `dim_values`、`term_relations` 可一起匯入枚舉成員。

`POST /entity-relations/{id}:verify` 由 writer 觸發，同一 SQL 來源的關聯鍵會接受雙向抽樣。`GET /evidence?subject_kind=entity_relation&subject_id=…` 回傳驗證歷史。對已發布來源實體編輯關係，回應 `pending=true`，審批該實體後生效。

採用**薄 Skill + 厚 MCP**：

```
Skill（薄）  只是入口：告訴下游 Agent「有 SemNexus、遇到什麼問題用它、先調 get_usage_guide」
   └─ MCP（厚）  用法的唯一事實來源：工作流、參數約定、結果處理規則、錯誤處理建議、工具描述
        └─ Service  全部業務邏輯、權限、審計（REST）
```

- **怎麼調、怎麼用、怎麼傳參全部定義在 MCP**（`internal/mcp/guides/*.md` + 工具描述），Skill 不重複任何參數或流程，兩邊不會不一致。
- **業務規則仍只在 Service**：MCP 可以編排多次調用、裁剪返回、給出處理建議，但不做歸一化 / 消歧 / 打分等業務判斷。
- 非 Agent 的系統（BI、NL2SQL 引擎、搜索框）直接調 REST API。

---

## 1. Service · REST API（`/api/v1`）

### 1.1 管理類

| 資源 | 方法 | 路徑 | 說明 |
|------|------|------|------|
| 業務域 | GET/POST | `/domains` | 列表 / 新建 |
| | GET/PATCH/DELETE | `/domains/{code}` | |
| 主題域 | GET | `/domains/{code}/subjects?tree=true` | 返回樹 |
| | POST | `/domains/{code}/subjects` | 新增（`parent_code` 可選） |
| | PATCH/DELETE | `/subjects/{id}` | 改名、移動、停用 |
| 術語 | GET/POST | `/terms` | 支持按域、主題、類型、狀態、可見性（`visibility=public\|internal`）分頁過濾 |
| | GET/PATCH | `/terms/{id}` | 請求與響應可帶 `spec`（結構化定義，見 [11](11-semantic-metamodel.md)）；已發布術語的修改存為待審修訂；`?release=domain@tag` 讀發布快照 |
| | POST | `/terms/{id}:submit` / `:approve` / `:reject` / `:deprecate` | 生命週期；提交與審批時強制運行元模型校驗 |
| | POST | `/terms/{id}:validate` | 只運行元模型完整性校驗，返回 `{valid, issues[], warnings[], modeled}` |
| 語義關係 | GET/POST | `/terms/{id}/relations` | `is_a` / `part_of` / `related` / `antonym` / `value_of` / `denotes` / `equivalent_in_scope`；`replaced_by` 由廢棄動作寫入 |
| | DELETE | `/term-relations/{id}` | |
| 實體關係 | GET/POST | `/entity-relations?entity=` | 基數 + 關聯鍵；`entity` 為術語 id 或 `domain:code` |
| | PATCH/DELETE | `/entity-relations/{id}` | 兩端實體不可改 |
| 實體模型 | GET | `/entities/{ref}/model` | 實體 + 屬性 + 關係 + 以它為主體的指標與規則 |
| 待審修訂 | GET/DELETE | `/terms/{id}/revision` | 已發布術語的修改先存為修訂：差異、預覽、丟棄 |
| 版本 | GET | `/terms/{id}/versions`、`/versions/{v}`、`/versions/{v}/diff?to=` | 每次審批的快照與逐欄差異，可在管理端的「版本」頁簽查看 |
| 依賴追溯 | GET | `/terms/{id}/lineage?direction=&depth=` | 上游 / 下游依賴圖 |
| 語義模型發布 | GET/POST | `/domains/{code}/releases` | 凍結業務域全部已發布術語（reviewer） |
| | GET | `/domains/{code}/releases/{tag}`、`/diff?from=`、`/manifest?format=` | 詳情、發布差異、清單導出 |
| | POST | `/domains/{code}/releases/{tag}:retire` | 停用 |
| 別名 | GET/POST | `/terms/{id}/aliases` | 含作用域、類型、權重 |
| | DELETE | `/alias-bindings/{id}` | |
| 綁定 | GET/POST | `/terms/{id}/field-bindings`、`/terms/{id}/value-mappings` | |
| 數據集 | GET/POST | `/datasets?source=&kind=`、`/datasets/{ref}`、`/datasets/{id}/fields` | `ref` 形如 `source:schema.table` / `source:operationId` |
| 數據源 | GET/POST/PATCH/DELETE | `/datasources`、`/datasources/{code}` | SQL / OpenAPI，憑據只存引用 |
| | POST | `/datasources/{code}:test`、`:sync?dry_run=` | 連通性測試、元數據同步 |
| | GET | `/datasources/{code}/sync-runs`、`/health` | 同步記錄、失效綁定 |
| 元模型清單 | POST | `/metamodel:import?dry_run=` | 批量建立或修訂術語及實體關係，支援 YAML 和 JSON |
| 映射清單 | POST | `/bindings:import?dry_run=` | YAML / JSON 批量導入術語 → 字段映射，詳見 [08](08-data-binding.md) |
| 導入導出 | POST | `/import`（Excel/CSV）、GET `/export` | |
| 建模推導 | GET | `/modeling/datasets/{ref}/inference?profile=` | writer；欄位邏輯類型、主鍵與時間候選、實體形態，缺少高信心主鍵時返回 `questions` |
| | GET | `/modeling/entities/{ref}/relation-suggestions?profile=` | writer；雙向關係建議與抽樣佐證（`recommended`／`needs_review`／`unverified`），只讀 |
| | GET | `/modeling/datasets/{ref}/samples?column=` | 選取欄位的五個高頻樣本與次數，受限欄位需 reviewer |
| 簡化建模 | POST | `/modeling/entities`、`/modeling/metrics`、`/modeling/dimensions` | 由表、欄位或公式建立業務詞彙及相依對象 |
| | POST | `/modeling/dimension-values`、`/modeling/qualifiers` | 勾選或合併原值，建立可帶參數的限定條件 |
| | POST | `/modeling/relation-suggestions:accept` | 提交已選兩端及欄位，服務端取證並保存關係 |
| 建議審核 | GET | `/suggestions?status=pending` | |
| | POST | `/suggestions/{id}:accept` / `:reject` | |

指標的 `spec.additivity_inferred=true` 表示可加性由口徑推導。整份回寫會保留推導行為，要明確指定可加性可以省略此旗標並送出 `additivity`。

術語的 `visibility` 預設為 `public`；未帶別名、`spec.kind` 不是 `dimension`／`time` 的 attribute 預設為 `internal`，不進入 search、resolve 與詞典。

發布差異的 `added`、`removed`、`changed` 列出術語版本變更。`relation_changes` 比較凍結的實體關係與關聯鍵，各項包含 `path`、`from`、`to`。當任一側的歷史發布缺少關係快照時，響應會省略此欄位。

### 簡化建模與查詢

六個寫入端點均需 writer。以 `?dry_run=true` 取得 `objects`、`questions` 與 `issues`。回答問題後傳回相同請求，正式寫入會回傳 `change_set`。同一作者在同一業務域的連續操作會沿用開放中的建模批次，也可明確指定批次。將勾選的關係放入另一個建模請求的 `suggestions` 可同批採用。維度取值的 `from_column: true` 回傳帶次數的原值，勾選後再送 `values`。

清單端點接受 `version: 3` 的 YAML 或 JSON，試跑的 `expanded` 是可核對及再送入的 v2 清單，包含 `bindings`。需要回答問題的正式匯入回傳 422 並回滾整批。術語列表可用 `core=true`、`visibility=public`、`hide_generated=true` 控制範圍，`modeling_kind=dimension|qualifier` 適用於欄位選擇器。

`POST /metrics:query` 支援同時傳入 `time_range`、`qualifiers`、`dimension_values`，以及以規則編碼分組的 `parameters`。操作權限、規則、值映射和時間錨點都取自所選發布。以下請求使用依本頁簡化表單建立的詞彙。

```json
{"metric":"retail:pay_amount","release":"retail@v1","dimensions":[{"attr":"buyer_level"}],
 "qualifiers":["valid_order"],"parameters":{"valid_order":{"refund_window_days":7}},
 "dimension_values":["east"],"time_range":{"start":"2026-11-02","end":"2026-12-01"}}
```

### 模型驗證與發布治理

| 方法與端點 | 調用方式 |
|---|---|
| `POST /hierarchies/{ref}:verify`、`POST /field-bindings/{id}:verify` | writer 取得一子一父或欄位樣本的驗證證據。範圍、結果與摘要可從 `GET /evidence?subject_kind=…&subject_id=…` 查詢。 |
| `POST /terms/{ref}/value-mappings:verify` | 按來源欄位統計映射覆蓋率、未映射值及出現次數。`suggest=true` 可把候選值送審。 |
| `POST /metrics/{ref}/baselines/{id}:verify` | 依基準登記直接重算並寫回證據。舊登記可補足模型與發布。 |
| `POST /metrics:query` | 依已發布模型與角色矩陣執行指標，返回固定發布、分組值、口徑與基準證據。見[執行層](13-analysis-execution.md)。 |
| `POST /metrics/{ref}/baselines` | 在 `scope` 指定期間或條件，提供 `expected` 和非負的 `tolerance` 登記期望值。 |
| `POST /metamodel:import?change_set=代碼` | 原子匯入清單並把草稿與待審修訂加入同一批次。`dry_run=true` 回傳試跑結果。 |
| `POST /change-sets`、`GET /change-sets/{code}` | 建立或補充批次，讀取成員的變更類型與摘要。writer 可用 `:submit` 或 `:withdraw`，reviewer 可用 `:approve` 或 `:reject`，動作接受 `comment`。 |
| `GET /terms/{ref}/reviews` | 查詢術語審核人、意見、時間及內容摘要。 |
| `POST /domains/{code}/releases` | `dry_run=true` 回傳相對啟用版的差異及受影響術語，`strict=true` 檢查閉包內的失效綁定。 |
| `POST /domains/{code}/releases/{tag}:activate` | reviewer 原子切換業務域的啟用標籤。指定 `release=domain@current` 的呼叫讀取該發布。 |
| `GET /rules/{ref}/explain` | 返回條件、決策表、參數實際值與解釋。查詢參數 `parameters` 接受 JSON 物件。 |
| `GET /models/{ref}` | 返回事實、角色、路徑與分析矩陣。同時提供 `metric`、`role`、`dimension`、`operation` 可驗證組合，未獲授權的組合回應 422。 |

### 1.2 服務類（對外核心）

| 方法 | 路徑 | 說明 |
|------|------|------|
| POST | `/search` | 混合檢索術語。引擎離線時返回 200 與 `degraded: true`，字面及全文匹配沿用原有過濾和響應結構。 |
| POST | `/normalize` | 文本語義歸一化（見 03） |
| POST | `/resolve` | 批量：給定詞列表，逐個返回最佳術語 + 綁定（適合 NL2SQL 已分好詞的場景） |
| GET | `/terms/{id}/context` | 術語定義、完整 spec、已發布別名與綁定 |
| POST | `/bindings/lookup` | 批量讀取字段綁定、值映射和 spec 摘要 |
| GET | `/metrics/{ref}/explain` | 展開指標到度量、規則、時間週期與公式運算元 |
| POST | `/feedback` | 確認 / 糾正某次結果（帶 `query_id`） |
| POST | `/suggestions` | 提交新別名建議（進入待審） |

查詢、歸一化、綁定、術語上下文、指標解釋及實體模型均支援選填的 `release=domain@tag`。POST 接受 JSON 字段，GET 使用查詢參數。[消費接口與匯入格式](11-semantic-metamodel.md#13-m53-消費側)

### 1.3 橫切

- 認證：`Authorization: Bearer <api_key | oauth_token>`；權限粒度 = 業務域 × {read, write, review}。
- 每個服務類響應帶 `query_id`，用於反饋關聯與排障。
- 錯誤格式統一 RFC 9457 Problem Details。
- OpenAPI 契約由 Go 核心在 `/openapi.json` 提供（`/docs` 為 Swagger UI），SDK 據此生成客戶端類型。

---

## 2. MCP Server（`cmd/semnexus-mcp`、`internal/mcp/`）—— 厚

Go 實現，基於官方 MCP Go SDK（`modelcontextprotocol/go-sdk`），單個二進制，只通過公開 REST 訪問平台。支持兩種傳輸：
- **stdio**：分發給個人 Agent（Claude Code / Claude Desktop 等），本地進程通過 HTTPS 調網關；
- **Streamable HTTP**：作為遠程 MCP 服務部署，供平台級 Agent 接入。

### 2.1 用法指南：唯一事實來源

`internal/mcp/guides/*.md` 維護全部用法知識（編譯時嵌入二進制），按主題組織：

| topic | 內容 |
|-------|------|
| `overview` | SemNexus 是什麼、5 條必須遵守的規則、工具地圖、主題索引 |
| `normalize` | 業務問題歸一化流程、按 status 處理結果、返回結構、示例 |
| `sql` | 以發布模型選擇角色、執行 `query_metric`、解讀結果與基準證據 |
| `api` | 用 API 綁定組裝接口調用：參數填充、時間參數、按 json_path 讀取響應 |
| `metamodel` | 指標計算依賴、實體模型、有效維度與指定發布 |
| `lookup` | 解釋術語的檢索方法與回答格式 |
| `curation` | 詞庫整理流程、導入 CSV 模板 |
| `parameters` | 所有參數的取值與來源、置信度 / 得分含義、錯誤碼處理 |

同一份內容通過四個渠道暴露，適配不同能力的客戶端：

| 渠道 | 用途 |
|------|------|
| server `instructions` | 初始化時下發的摘要：核心規則 + 「先調 `get_usage_guide`」 |
| 工具 `get_usage_guide(topic)` | **主入口**。所有客戶端都支持工具，Skill 只指向它 |
| 資源 `semnexus://guide/{topic}` | 支持 resources 的客戶端可預加載 |
| prompts | 把工作流包裝成任務模板（見 2.4） |

### 2.2 Tools

每個工具描述統一寫「用途 / 何時調用 / 返回 / 下一步 / 對應指南」，每個參數都有 description（測試強制）。

| Tool | 讀/寫 | 說明 |
|------|------|------|
| `get_usage_guide` | 讀（本地） | 用法指南入口，不訪問後端 |
| `list_domains` | 讀 | 業務域 + 主題域樹 |
| `normalize_text` | 讀 | 黑話 → 標準術語 + 字段 / 值映射 + 時間範圍 + 待確認項 |
| `search_terms` | 讀 | 混合檢索 |
| `resolve_terms` | 讀 | 批量詞語解析 |
| `get_term` | 讀 | 術語、spec、別名與綁定 |
| `explain_metric` | 讀 | 根指標與逐層展開的依賴節點 |
| `explain_rule` | 讀 | 展開門檻與解釋模板，`parameters` 可覆寫聲明的參數 |
| `get_semantic_model` | 讀 | 取得角色路徑與指標、維度、操作矩陣 |
| `get_entity_model` | 讀 | 已發布實體的主鍵、屬性、關係與相關指標、規則 |
| `query_metric` | 讀來源、追加證據 | 依 QuerySpec 執行固定發布的指標，取得分組結果、口徑及基準比對 |
| `get_field_mapping` | 讀 | 核對欄位 / 調 API 用的綁定（帶 `kind`，API 另帶 location / json_path / method / path） |
| `get_dataset` | 讀 | 表結構或 API 的方法、路徑、參數與響應字段 |
| `extract_glossary_candidates` | 讀 | 長文本挖掘未登記黑話，並給出最相近的已有術語（編排多次 normalize + search） |
| `submit_feedback` | 寫（低風險） | 用戶確認 / 糾正 |
| `suggest_alias` | 寫（進審核） | 只產生待審建議，不直接生效 |

管理類寫操作（建術語、改綁定、審批）**不暴露**給 MCP。

**錯誤處理也在 MCP 定義**：service 錯誤轉成 `ToolError`，並附上給模型的處理建議（如 404 → 「先調 `list_domains` 取正確 code」，連接失敗 → 「告知用戶，不要憑常識回答」）。

### 2.3 Resources

| URI | 內容 |
|-----|------|
| `semnexus://guide/{topic}` | 用法指南（Markdown） |
| `semnexus://domains` | 業務域 / 主題域樹 |
| `semnexus://terms/{id}` | 單術語詳情 |

### 2.4 Prompts

| Prompt | 參數 | 內容 |
|--------|------|------|
| `answer_business_question` | question, domain | 問題 + `normalize` 指南 |
| `write_sql` | question, domain, dataset | 經 `normalize` 選擇模型與角色，再由 `query_metric` 執行指標 |
| `query_via_api` | question, domain | 問題 + `normalize` + `api` 指南 |
| `explain_term` | term, domain | `lookup` 指南 |
| `curate_glossary` | source_description, domain | `curation` 指南 |
| `clarify_ambiguity` | entity_text, candidates | 歧義澄清話術 |

### 2.5 配置示例

```json
{
  "mcpServers": {
    "semnexus": {
      "command": "uvx",
      "args": ["--from", "semnexus-mcp", "semnexus-mcp"],
      "env": {
        "SEMNEXUS_BASE_URL": "https://semnexus.internal/api/v1",
        "SEMNEXUS_API_KEY": "${SEMNEXUS_API_KEY}",
        "SEMNEXUS_DEFAULT_DOMAIN": "ecommerce"
      }
    }
  }
}
```

---

## 3. Skills（`skills/`）—— 薄

只有一個入口 Skill：`skills/semnexus/SKILL.md`。它只負責三件事：

1. **觸發**：`description` 寫清楚什麼場景該想到 SemNexus（業務黑話、術語口徑、按業務問題查數 / 寫 SQL、整理詞庫）；
2. **指路**：說明能力由 `semnexus` MCP 提供，第一步調用 `get_usage_guide`，之後以 MCP 指南和工具描述為準；
3. **兜底**：MCP 不可用時告訴用戶先接入，不要憑常識解釋內部術語。

Skill **不包含**：工具參數、工作流步驟、SQL 約定、腳本、參考資料。`internal/mcp/mcp_test.go` 用測試鎖定這一點：

- `skills/` 下只能有 `semnexus/SKILL.md` 一個文件；
- SKILL.md 中引用的工具只能是 `get_usage_guide`；
- SKILL.md 不超過 30 行；
- 指南中出現的每個 `tool(...)` 都必須是真實註冊的工具，所有工具都必須出現在總覽工具地圖中。

使用指南存放在 `internal/mcp/guides/`，註冊的工具定義在 `internal/mcp/tools.go`。兩者隨 MCP 一起發布。

### 3.1 分發

- 作為 Claude Code / Agent SDK 插件（plugin）打包：`skills/` + MCP 配置一起分發，用戶安裝一次即同時獲得工具與用法；
- Skill 不含地址與版本信息，服務地址、API Key、默認業務域都在 MCP 配置的環境變量中。
