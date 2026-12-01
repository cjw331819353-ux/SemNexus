# 08 · 數據綁定層

把「標準術語」落到**物理數據**上：既可以是數據庫的表字段，也可以是 API 的參數 / 響應字段。

```mermaid
flowchart LR
    subgraph Phys[物理數據源]
        DB[(數據庫<br/>MySQL / StarRocks / Oracle)]
        OA[手動接口或 OpenAPI 3 文件]
    end
    subgraph Bind[數據綁定層]
        DS[data_source<br/>配置 + 憑據引用]
        CN[連接器（Go）<br/>SQLConnector / OpenAPIConnector]
        SY[同步<br/>差異比對 · missing 標記]
        MF[映射清單導入<br/>YAML / JSON · dry-run · 冪等]
    end
    subgraph Meta[元數據]
        D[dataset<br/>table / view / api]
        F[dataset_field<br/>column / query / path / header / cookie / body / response]
    end
    T[term 標準術語]
    DB --> CN
    OA --> CN
    DS --> CN --> SY --> D --> F
    MF -->|field_binding / value_mapping| F
    T --- MF
```

## 1. 核心設計

| 決策 | 說明 |
|------|------|
| **API 也是數據集** | 每個 OpenAPI operation 是一個 `kind=api` 的 dataset（`props` 存 method / path / base_url）；參數和響應字段是它的 field，用 `location` 區分。術語綁定因此對錶和 API 一視同仁，不需要另一套模型。 |
| **字段命名** | 表：列名。API：`<location>.<路徑>`，如 `query.customer_level`、`body.filters.level`、`response.data.items[].gmv`，`json_path` 給出 `$.data.items[*].gmv`。 |
| **全局引用** | `source:schema.table`（表）、`source:operationId`（API）。跨數據源同名表靠 source 前綴區分，不唯一時報錯並列出候選。 |
| **憑據只存引用** | SQL 密碼使用 `config.password_ref`，驗證用 Header 的值使用 `env:VAR`。完整 SQL URL 與 Bearer Token 也可透過 `credential_ref` 引用。測試及同步時從執行進程讀取，錯誤與同步記錄會遮蔽憑據值。 |
| **同步不刪除** | 源中消失的表 / 接口 / 字段標記 `sync_state=missing`，綁定保留以便修復；但 `missing` 字段上的綁定**不再對外提供**（normalize / search / lookup 都排除），並在同步結果和健康檢查裡列出。恢復後自動重新生效。 |
| **映射即代碼** | 術語 → 字段的映射用 YAML 清單維護，可放進 Git 評審；導入冪等、原子，支持 dry-run 供 CI 校驗。 |

## 2. 數據模型（遷移 `0002_data_binding`）

```
data_source   code, name, kind(sql|openapi), domain_id, config JSONB, credential_ref,
              sync_interval_minutes, status, last_sync_at, last_sync_status
sync_run      data_source_id, status(running|success|failed), dry_run, stats JSONB, error, triggered_by
dataset    +  data_source_id, kind(table|view|api), props JSONB, sync_state, synced_at
              唯一鍵改為 (data_source_id, schema_name, table_name)
dataset_field + location, json_path, required, ordinal, props JSONB(primary_key/enum/format/default), sync_state
```

## 3. 連接器

### SQL（`internal/connectors/sql.go`、`mysql.go`、`oracle.go`）

SQL 數據源的 `kind` 為 `sql`。在管理端的「連線欄位」選擇資料庫類型，填入主機、使用者名稱與所需的連線參數。以下是 Oracle 數據源的 `config` 範例。

```json
{"driver":"oracle","host":"ora.internal","port":1521,"database":"FREEPDB1","schema":"SALES","username":"report_reader","password_ref":"env:SALES_DB_PASSWORD"}
```

Oracle 的 `database` 填服務名，`schema` 填要讀取的 owner。多個 Schema 可用 `schemas` 陣列。埠號留空時使用下表的預設值。完整連線字串模式仍使用頂層 `credential_ref`，可指定驅動查詢參數。

| 數據庫 | 連接 URL | 默認端口 | 元數據來源 | schema 含義 |
|--------|----------|---------|-----------|-------------|
| MySQL | `mysql://user:pass@host:3306/db?tls=true` | 3306 | `information_schema.TABLES / COLUMNS` | 庫（database） |
| StarRocks | `starrocks://user:pass@fe-host:9030/db` | 9030 | FE 的 `information_schema`（MySQL 協議） | 庫（database） |
| Oracle | `oracle://user:pass@host:1521/SERVICE_NAME` | 1521 | `ALL_TABLES / ALL_VIEWS / ALL_TAB_COLUMNS / ALL_COL_COMMENTS / ALL_CONSTRAINTS` | 用戶（自動轉大寫） |

- 讀取表 / 視圖 → 列（類型、可空、默認值、註釋）、主鍵、表註釋；不讀業務數據，只讀賬號即可（MySQL 給 `SELECT`，Oracle 能看到 `ALL_*` 中的目標對象即可）。
- 兼容 SQLAlchemy 風格的 `mysql+pymysql://`、`oracle+oracledb://`；PostgreSQL 等其他 scheme 直接拒絕（「SQL 數據源只支持 Oracle / MySQL / StarRocks」）。
- 省略 `schema` 與 `schemas` 時，MySQL / StarRocks 讀取連線選定的資料庫，Oracle 讀取登入使用者的 Schema。
- Oracle 未加引號的標識符是大寫，同步後的表名 / 列名也是大寫（如 `DW.ORDERS.AMOUNT`），映射清單需按此書寫；`include` / `exclude` 不區分大小寫。
- 連接超時 15 秒，整次讀取上限 5 分鐘。
- config：`schemas`、`include` / `exclude`（通配）、`include_views`（默認 true）、`max_tables`（默認 2000，超出報錯）。

### 手動配置取數接口

管理員在「數據源 → 新建數據源 → API 接口」選擇「手動配置」，填入共用 Base URL，再為每個取數接口選擇 HTTP 方法、填寫路徑與識別碼。識別碼用於同步與術語綁定，日後調整方法或路徑時可沿用。

| 欄位 | 可設定的內容 |
|------|------|
| HTTP 方法 | GET、POST、PUT、PATCH、DELETE、HEAD、OPTIONS |
| 路徑與參數 | 路徑以 `/` 開頭，接在 Base URL 的路徑之後。用 `{id}` 宣告必填路徑參數，預設為字串。可設定 path、query、header、cookie 各位置的型別與必要性 |
| 請求主體 | 可選 JSON、URL 編碼表單、multipart、文字、二進位或自訂媒體類型。可填寫 JSON Schema 展開字段。GET 與 HEAD 使用參數傳值 |
| 回應 | 可登錄多個狀態碼與媒體類型。同步會展開優先成功回應的字段，依明確的 2xx 狀態碼、2XX、default 的順序選取。可只登記 204 等無主體的狀態 |
| 接口認證 | 每個接口可沿用來源認證或設為公開。對應 OpenAPI 的 operation `security: []` |

REST 建立數據源時沿用 `kind: "openapi"`，手動定義寫入 `config.endpoints`。以下設定讓同一來源同時提供詳情與搜尋。

```json
{
  "base_url": "https://api.example.com/v1",
  "headers": {"X-Tenant": "sales"},
  "endpoints": [
    {"operation_id": "getOrder", "method": "GET", "path": "/orders/{id}"},
    {
      "operation_id": "searchOrders", "method": "POST", "path": "/orders/search",
      "parameters": [{"name": "page", "in": "query", "type": "integer"}],
      "request": {"content_type": "application/json", "schema": {"type": "object", "properties": {"status": {"type": "string"}}}},
      "responses": [{"status": "200", "content_type": "application/json", "schema": {"type": "object", "properties": {"total": {"type": "integer"}}}}, {"status": "204"}]
    }
  ]
}
```

「驗證設定」會檢查接口定義，若有先取證設定，也會向取證端點驗證。同步將接口與字段寫入字典，供客戶端依方法、路徑與參數獲取數據。舊版已配置用途的來源可直接編輯與同步。

### 先取得憑證

在「認證方式」選擇「先取得憑證」。例如 OAuth client credentials 可以用以下 `config.auth` 取得 Token。請將範例中的環境變數配置於實際執行取證的服務。

```json
{
  "type": "token_request",
  "url": "https://login.example.com/oauth/token",
  "method": "POST",
  "format": "form",
  "params": {"grant_type": "client_credentials", "client_id": "sales-reader", "client_secret": "env:SALES_CLIENT_SECRET"},
  "token_path": "access_token",
  "header": "Authorization",
  "scheme": "Bearer",
  "use_for_spec": true
}
```

取證支援 GET 查詢參數、POST 表單及 POST JSON。可另設取證專用 `headers`。巢狀 JSON 回應可用 `data.tokens.0.value` 取值。若供應商要求 `X-Session` 直接傳送 Token，可將 `header` 設為 `X-Session`，並將 `scheme` 設為空字串。從網址匯入受保護的規格時，啟用 `use_for_spec` 會在每次下載前取得新憑證。元數據中的 `props.auth` 提供呼叫方式，憑證值只在請求期間使用。

### 從 OpenAPI 文件匯入

- 支持 OpenAPI 3.0 / 3.1。可使用內聯 `spec`、完整 `spec_url`，或以 `base_url` 搭配文件路徑。以 `https://api.example.com/v1` 為例，`spec_url: "schema.json"` 讀取 `/v1/schema.json`，`"/schema.json"` 從站點根目錄讀取，留空則讀取 `/v1/openapi.json`。
- `base_url` 同時指定同步後接口的基底網址，省略時沿用文件的 `servers[0].url`。`headers` 用於讀取規格文件，例如 `{"Accept":"application/json","X-API-Key":"env:SALES_KEY"}`。使用 `Authorization` 時，引用值須包含完整驗證方式（例如 `Bearer …`），也可單獨以既有的 `credential_ref` 引用 Token。轉向其他來源時會移除自訂 Header。
- 解析：path 級 + operation 級參數（後者覆蓋）、本地 `$ref`（含循環保護）、`allOf` 合併、`oneOf/anyOf` 取首個分支、數組元素展開、3.1 的 type 數組。
- config：`base_url`、`include_tags`、`include_paths`、`max_depth`（默認 6）。

## 4. 同步

| 入口 | 說明 |
|------|------|
| `POST /datasources/{code}:sync?dry_run=` | 手動同步；dry_run 只算差異 |
| `semnexus-sync <code> [--dry-run]` / `--due` | Go 命令行；同步失敗時退出碼非零 |
| Compose `sync`（`semnexus-sync --watch`） | Go 常駐進程，每分鐘檢查 `sync_interval_minutes` 到期的數據源並同步 |

同步先完成網絡讀取（連接器），再開短事務寫入元數據，避免慢數據源長時間佔用平台庫連接。數據源憑據的環境變量只需要配置在 Go 核心（`core`）與同步進程（`sync`）上。

`stats` 包含：`datasets_added/updated/missing/restored`、`fields_added/updated/missing/restored`、`datasets_total`、`broken_bindings`。狀態變化的字段所綁定的術語會自動重建索引。

## 5. 映射清單

```yaml
version: 1
bindings:
  # 字段綁定：給 role
  - term: ecommerce/gmv                # domain/code 或術語 id
    source: demo_dw
    dataset: dw.dws_trade_d
    field: gmv_amt
    role: metric                       # metric / dimension / filter / key
    expression: SUM(gmv_amt)
    filter: order_status <> 'CANCEL'
    is_primary: true
  # 值映射：給 values
  - term: ecommerce/high_value_customer
    source: trade_api
    dataset: getTradeStats
    field: query.customer_level
    operator: in
    values: [VIP3, VIP4]
```

- `POST /bindings:import`（`Content-Type: application/yaml` 或 JSON），`?dry_run=true` 只返回計劃。
- 匹配鍵：字段綁定 `(術語, 字段, role)`，值映射 `(術語, 字段)`；已存在則更新，相同則 `unchanged`。
- 任意一條出錯 → 整批不落庫，返回 422 與逐條結果。
- 校驗規則：不能綁到 `missing` 字段；API 的 `metric` / `dimension` 必須是 `response.*`，`filter` 必須是請求參數。

完整示例：[`scripts/demo/bindings.yaml`](../scripts/demo/bindings.yaml)。

## 6. 對外輸出

綁定輸出（`field_bindings[]` / `value_mappings[]`）統一帶物理位置：

| 字段 | 說明 |
|------|------|
| `dataset` / `dataset_ref` | `schema.table` / `source:schema.table` |
| `dataset_kind` | `table` / `view` / `api` |
| `field`、`location`、`json_path`、`data_type` | 字段位置 |
| `api` | `{method, path, base_url}`（僅 API） |

MCP 側：
- 綁定裁剪後帶 `kind`，API 綁定額外帶 `location` / `json_path` / `api`；
- 新工具 `get_dataset`：查看表結構或 API 的方法、路徑、參數（必填、枚舉）與響應字段；
- 新指南主題 `api`：如何用 API 綁定組裝接口調用（SemNexus 只提供映射，不代為調用接口）。

## 7. REST 接口

| 方法 | 路徑 | 權限 |
|------|------|------|
| GET / POST | `/datasources` | reader / admin |
| GET / PATCH / DELETE | `/datasources/{code}` | reader / admin / admin（有綁定時 409） |
| POST | `/datasources/{code}:test` | writer |
| POST | `/datasources/{code}:sync` | writer |
| GET | `/datasources/{code}/sync-runs` | reader |
| GET | `/datasources/{code}/health` | reader |
| GET | `/datasets?source=&kind=`、`/datasets/{ref}?include_missing=` | reader |
| POST | `/bindings:import?dry_run=` | writer |

編輯數據源時，`PATCH /datasources/{code}` 的 `config_patch` 可更新個別頂層設定。例如 `{"config_patch":{"base_url":"https://api.example.com/v2","headers":null}}` 會更新 Base URL、清除文件請求標頭，並保留已儲存的內聯規格。既有的 `config` 參數仍表示替換整份設定。

## 8. 後續

- 憑據引用擴展 `vault:`、`file:`；按數據源授權。
- 對接企業數據目錄（DataHub / OpenMetadata）作為第三類連接器，直接繼承其血緣與負責人。
- 字段相似度推薦綁定：同步後根據列名 / 註釋 / 樣例值與術語的向量相似度，生成「待確認綁定」建議。
- 清單支持 `prune`：刪除清單中已不存在的綁定，實現完全聲明式管理。
