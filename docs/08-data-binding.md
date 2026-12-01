# 08 · 數據綁定層

把「標準術語」落到**物理數據**上：既可以是數據庫的表字段，也可以是 API 的參數 / 響應字段。

```mermaid
flowchart LR
    subgraph Phys[物理數據源]
        DB[(數據庫<br/>MySQL / StarRocks / Oracle)]
        OA[OpenAPI 3 文檔<br/>內聯或 URL]
    end
    subgraph Bind[數據綁定層]
        DS[data_source<br/>配置 + 憑據引用]
        CN[連接器（Go）<br/>SQLConnector / OpenAPIConnector]
        SY[同步<br/>差異比對 · missing 標記]
        MF[映射清單導入<br/>YAML / JSON · dry-run · 冪等]
    end
    subgraph Meta[元數據]
        D[dataset<br/>table / view / api]
        F[dataset_field<br/>column / query / path / header / body / response]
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
| **憑據只存引用** | `credential_ref = env:VAR`，運行時才解析；config 頂層出現 password / token / secret 等鍵直接拒絕；錯誤信息與同步記錄統一脫敏（URL 中的密碼、憑據值）。 |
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

數據綁定層只支持三種數據庫與 OpenAPI。`kind` 仍是 `sql`，具體方言由 `credential_ref` 指向的連接 URL 的 scheme 決定：

| 數據庫 | 連接 URL | 默認端口 | 元數據來源 | schema 含義 |
|--------|----------|---------|-----------|-------------|
| MySQL | `mysql://user:pass@host:3306/db?tls=true` | 3306 | `information_schema.TABLES / COLUMNS` | 庫（database） |
| StarRocks | `starrocks://user:pass@fe-host:9030/db` | 9030 | FE 的 `information_schema`（MySQL 協議） | 庫（database） |
| Oracle | `oracle://user:pass@host:1521/SERVICE_NAME` | 1521 | `ALL_TABLES / ALL_VIEWS / ALL_TAB_COLUMNS / ALL_COL_COMMENTS / ALL_CONSTRAINTS` | 用戶（自動轉大寫） |

- 讀取表 / 視圖 → 列（類型、可空、默認值、註釋）、主鍵、表註釋；不讀業務數據，只讀賬號即可（MySQL 給 `SELECT`，Oracle 能看到 `ALL_*` 中的目標對象即可）。
- 兼容 SQLAlchemy 風格的 `mysql+pymysql://`、`oracle+oracledb://`；PostgreSQL 等其他 scheme 直接拒絕（「SQL 數據源只支持 Oracle / MySQL / StarRocks」）。
- 未指定 `config.schemas` 時讀取 URL 中的默認庫（Oracle 為登錄用戶）；MySQL / StarRocks 的 URL 也沒有庫名時報錯，提示在 `config.schemas` 中列出。
- Oracle 未加引號的標識符是大寫，同步後的表名 / 列名也是大寫（如 `DW.ORDERS.AMOUNT`），映射清單需按此書寫；`include` / `exclude` 不區分大小寫。
- 連接超時 15 秒，整次讀取上限 5 分鐘。
- config：`schemas`、`include` / `exclude`（通配）、`include_views`（默認 true）、`max_tables`（默認 2000，超出報錯）。

### OpenAPI（`internal/connectors/openapi.go`）
- 支持 3.0 / 3.1；Swagger 2.0 需先轉換。文檔來源：`config.spec`（內聯）或 `config.spec_url`（`credential_ref` 可提供拉取用的 Bearer Token）。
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

## 8. 後續

- 憑據引用擴展 `vault:`、`file:`；按數據源授權。
- 對接企業數據目錄（DataHub / OpenMetadata）作為第三類連接器，直接繼承其血緣與負責人。
- 字段相似度推薦綁定：同步後根據列名 / 註釋 / 樣例值與術語的向量相似度，生成「待確認綁定」建議。
- 清單支持 `prune`：刪除清單中已不存在的綁定，實現完全聲明式管理。
