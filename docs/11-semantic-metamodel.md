# 11 · 統一語義元模型層（M5–M6）

> **M6.1 至 M6.8 已實作**。第 15 節說明當前口徑、資料驗證、批次發布及分析模型。第 11 至 14 節保留 M5 的設計與實作記錄。
> M6 逐項驗收見[元模型差距與改造計畫](12-metamodel-gap-analysis.md)。概念 `spec` 可保存類別、納入與排除條件、正反例及定義來源，`denotes` 表示它指稱的對象，`equivalent_in_scope` 的等價只適用於 `props.scope`。
> 上承「統一語義服務層 / 分析語義引擎」，下接「數據綁定與適配層」（[08](08-data-binding.md)）。
> 已確定的三個決策：
> 1. **以術語為統一語義對象，按類型掛詳情表**（不另起一套平行的對象表）；
> 2. **指標支援原子、派生、複合與比較四類**，並記錄可用維度、時間粒度、可加性；
> 3. **對象級版本快照 + 業務域級語義模型發布（release）**。

實體可宣告事件、快照或有效期屬性與備用鍵。屬性可指定值域、操作能力、敏感等級及衍生公式。枚舉成員由 `dim_value` 的 `value_of` 關係提供，條件校驗與實體模型共用這些定義。

關係變更隨來源實體的修訂與版本保存。可用維度接受 `{"attr":"buyer.region","via":["placed_by"]}`。規則葉節點接受相同的 `via` 陣列，校驗時排除已被資料證據否決的關係。

## 1. 目標

元模型是後續「分析語義引擎」（指標計算、維度聚合、SQL 編譯）和「本體語義引擎」（概念繼承、關係查詢、推理）共同的底座。它要回答三件事：

1. **業務在說什麼**：概念、實體、屬性、指標、規則各是什麼，彼此什麼關係；
2. **怎麼算**：指標由哪個度量、什麼聚合、哪些限定條件、哪個時間週期組成；
3. **落在哪**：每個語義對象綁定到哪些表 / API 字段與枚舉值（已有，複用綁定層）。

## 2. 八個組成部分與現狀

| 組成 | 現狀 | M5 做什麼 |
|------|------|-----------|
| 業務概念 | `term`（`concept` 類型），有名稱、定義、別名、生命週期 | 保持；新增概念層級（`is_a`）的遍歷與一致性校驗 |
| 業務實體 | `term_type=entity`，只有文字定義 | 新增 `entity_def`：主鍵屬性、粒度說明、主數據集 |
| 實體屬性 | `dimension` 術語，未歸屬實體 | 新增 `attribute_def`：所屬實體、屬性種類、數據類型、單位、枚舉來源 |
| 語義關係 | `term_relation` 表已建但未對外使用 | 對外開放通用語義關係；新增 `entity_relation`（基數 + 關聯鍵） |
| 度量指標 | `metric` 術語 + 文字口徑 `formula` + 綁定表達式 | 新增 `metric_def`：原子 / 派生 / 複合，可用維度、時間粒度、可加性 |
| 業務規則 | 只有綁定上的 `filter_expr` 文本 | 新增 `rule` 類型與 `rule_def`：結構化條件樹，供派生指標與查詢複用 |
| 語義映射 | `alias_binding` / `field_binding` / `value_mapping`（已完成） | 增加與元模型的一致性校驗（屬性只能綁到其實體的數據集等） |
| 版本與治理 | `status` 生命週期、`version` 整數、`audit_log` | 新增 `term_version` 快照、`semantic_release` 發布、依賴圖與影響分析 |

## 3. 總體模型

```mermaid
erDiagram
    TERM ||--o| ENTITY_DEF : "type=entity"
    TERM ||--o| ATTRIBUTE_DEF : "type=attribute/dimension"
    TERM ||--o| METRIC_DEF : "type=metric"
    TERM ||--o| RULE_DEF : "type=rule"
    ENTITY_DEF ||--o{ ATTRIBUTE_DEF : owns
    ENTITY_DEF ||--o{ ENTITY_RELATION : "from / to"
    METRIC_DEF }o--o{ ATTRIBUTE_DEF : "allowed dimensions"
    METRIC_DEF }o--o{ RULE_DEF : "modifiers"
    TERM ||--o{ TERM_DEPENDENCY : "depends on"
    TERM ||--o{ TERM_VERSION : snapshots
    SEMANTIC_RELEASE ||--o{ RELEASE_ITEM : freezes
    RELEASE_ITEM }o--|| TERM_VERSION : pins
```

**原則：`term` 是唯一的語義對象。** 名稱、別名、業務域 / 主題域、負責人、生命週期、檢索都沿用現有實現；類型相關的結構放在詳情表，API 中以 `spec` 字段出現。這樣檢索、別名、MCP、管理端不需要重寫，只是多讀一塊 `spec`。

### 3.1 術語類型調整

| term_type | 含義 | 詳情表 | 備註 |
|-----------|------|--------|------|
| `concept` | 純業務概念 | — | 不變 |
| `entity` | 業務實體（訂單、買家、商品） | `entity_def` | 原有，補結構 |
| `attribute` | 實體屬性（新增） | `attribute_def` | 標識、描述、度量來源、時間等屬性 |
| `dimension` | 可分組的屬性 | `attribute_def` | 原有類型保留，等價於 `kind=dimension` 的屬性，避免破壞現有調用方 |
| `dim_value` | 維度取值 | — | 不變；新增關係 `value_of` 指向所屬屬性 |
| `metric` | 指標 | `metric_def` | 原有，補結構 |
| `rule` | 業務規則（新增） | `rule_def` | 限定條件 / 校驗約束 |
| `time_expr` | 時間口徑（近 30 天、本財年） | — | 不變；作為派生指標的時間週期 |

## 4. 表結構（遷移 `0005_semantic_metamodel`）

以下所有引用都存 `term.id`；API 的輸入輸出用術語編碼（`domain:code` 或同域內的 `code`），由 Go 解析。

```sql
-- 實體
CREATE TABLE entity_def (
  term_id            BIGINT PRIMARY KEY REFERENCES term(id) ON DELETE CASCADE,
  grain              TEXT,                       -- 粒度說明：「一行 = 一筆訂單」
  primary_dataset_id BIGINT REFERENCES dataset(id) ON DELETE SET NULL
);

-- 屬性（attribute / dimension 術語）
CREATE TABLE attribute_def (
  term_id        BIGINT PRIMARY KEY REFERENCES term(id) ON DELETE CASCADE,
  entity_term_id BIGINT NOT NULL REFERENCES term(id),
  kind           VARCHAR(16) NOT NULL,   -- identifier | dimension | measure | time | descriptive
  data_type      VARCHAR(16) NOT NULL,   -- string | integer | decimal | boolean | date | datetime
  is_key         BOOLEAN NOT NULL DEFAULT false,
  unit           VARCHAR(32),            -- 元、件、%
  time_grains    VARCHAR(16)[]           -- kind=time 時可用的粒度：day/week/month/quarter/year
);

-- 實體關係（結構性關係，供後續關聯查詢與 SQL 編譯）
CREATE TABLE entity_relation (
  id             BIGSERIAL PRIMARY KEY,
  from_entity_id BIGINT NOT NULL REFERENCES term(id) ON DELETE CASCADE,
  to_entity_id   BIGINT NOT NULL REFERENCES term(id) ON DELETE CASCADE,
  name           VARCHAR(64) NOT NULL,   -- placed_by（訂單 → 買家）
  cardinality    VARCHAR(16) NOT NULL,   -- one_to_one | one_to_many | many_to_one | many_to_many
  join_keys      JSONB NOT NULL,         -- [{"from":"order.buyer_id","to":"buyer.id"}]（屬性 term_id）
  description    TEXT,
  UNIQUE (from_entity_id, to_entity_id, name)
);

-- 指標
CREATE TABLE metric_def (
  term_id            BIGINT PRIMARY KEY REFERENCES term(id) ON DELETE CASCADE,
  metric_kind        VARCHAR(16) NOT NULL,  -- atomic | derived | composite
  -- 原子：度量屬性 + 聚合
  measure_attr_id    BIGINT REFERENCES term(id),
  aggregation        VARCHAR(16),           -- sum | count | count_distinct | avg | min | max
  -- 派生：原子指標 + 時間週期 + 修飾規則（metric_modifier）
  base_metric_id     BIGINT REFERENCES term(id),
  time_period_id     BIGINT REFERENCES term(id),   -- time_expr 術語
  -- 複合：其他指標的四則運算，佔位符為指標編碼，如 {pay_amount} / {pay_buyers}
  formula_expr       TEXT,
  -- 通用
  additivity         VARCHAR(16) NOT NULL DEFAULT 'additive', -- additive | semi_additive | non_additive
  default_time_grain VARCHAR(16),
  unit               VARCHAR(32),
  format             VARCHAR(32),          -- 0.00 / 0.0% / ¥#,##0
  direction          VARCHAR(16)           -- higher_better | lower_better | neutral
);
CREATE TABLE metric_modifier (            -- 派生指標的限定規則（AND 關係）
  metric_term_id BIGINT REFERENCES term(id) ON DELETE CASCADE,
  rule_term_id   BIGINT REFERENCES term(id),
  PRIMARY KEY (metric_term_id, rule_term_id)
);
CREATE TABLE metric_dimension (           -- 可用維度；派生 / 複合默認取上游的交集
  metric_term_id BIGINT REFERENCES term(id) ON DELETE CASCADE,
  attr_term_id   BIGINT REFERENCES term(id),
  PRIMARY KEY (metric_term_id, attr_term_id)
);

-- 業務規則
CREATE TABLE rule_def (
  term_id        BIGINT PRIMARY KEY REFERENCES term(id) ON DELETE CASCADE,
  rule_kind      VARCHAR(16) NOT NULL,   -- filter（限定條件） | constraint（校驗約束）
  entity_term_id BIGINT NOT NULL REFERENCES term(id),
  condition      JSONB NOT NULL,         -- 結構化條件樹，見 §5.3
  severity       VARCHAR(16)             -- constraint 專用：error | warning
);

-- 依賴圖：由各 spec 推導並在保存時重建，用於循環檢測、影響分析、發布閉包
CREATE TABLE term_dependency (
  term_id    BIGINT REFERENCES term(id) ON DELETE CASCADE,
  depends_on BIGINT REFERENCES term(id) ON DELETE CASCADE,
  kind       VARCHAR(24) NOT NULL,       -- owner_entity | measure | base_metric | time_period | modifier
                                         -- | formula | dimension | rule_attr | is_a | value_of ...
  PRIMARY KEY (term_id, depends_on, kind)
);

-- 對象版本快照：每次審批通過寫一行
CREATE TABLE term_version (
  term_id     BIGINT REFERENCES term(id) ON DELETE CASCADE,
  version     INT NOT NULL,
  snapshot    JSONB NOT NULL,            -- term + spec + 關係 + 綁定 + 別名，自包含
  change_note TEXT,
  approved_by VARCHAR(128),
  approved_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (term_id, version)
);

-- 語義模型發布：凍結一個業務域在某一時刻的全部已發布對象版本
CREATE TABLE semantic_release (
  id          BIGSERIAL PRIMARY KEY,
  domain_id   BIGINT NOT NULL REFERENCES business_domain(id),
  tag         VARCHAR(64) NOT NULL,      -- 2026.12.1
  notes       TEXT,
  status      VARCHAR(16) NOT NULL DEFAULT 'active', -- active | retired
  created_by  VARCHAR(128),
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE (domain_id, tag)
);
CREATE TABLE release_item (
  release_id BIGINT REFERENCES semantic_release(id) ON DELETE CASCADE,
  term_id    BIGINT NOT NULL,
  version    INT NOT NULL,
  PRIMARY KEY (release_id, term_id),
  FOREIGN KEY (term_id, version) REFERENCES term_version(term_id, version)
);
```

`term_relation` 增加 `id`、`props JSONB`，`rel_type` 擴充為 `is_a | part_of | related | antonym | replaced_by | value_of`。

## 5. 各部分的規則

### 5.1 實體與屬性

- 屬性必須歸屬一個實體；`is_key` 屬性即實體標識，一個實體至少一個 key 才能發布。
- 屬性的字段綁定只能落在其實體的數據集上：實體的 `primary_dataset`，或通過 `field_binding(role=key)` 登記了該實體 key 的數據集。
- **身份映射**：同一實體在不同數據集 / API 中的標識字段，以實體 key 屬性的多條 `field_binding(role=key)` 表示，不另建表。
- `dim_value` 用 `value_of` 關係指向所屬屬性，其 `value_mapping` 必須落在該屬性綁定的字段上。

### 5.2 指標

| 類型 | 必填 | 例子 |
|------|------|------|
| 原子 `atomic` | `measure_attr`（kind=measure 或 identifier）、`aggregation` | 支付金額 = `SUM(訂單.支付金額)`；支付買家數 = `COUNT_DISTINCT(訂單.買家ID)` |
| 派生 `derived` | `base_metric`（原子），`time_period` 與 `modifiers` 至少一項 | 近 30 天 · 已支付訂單 · 支付金額 |
| 複合 `composite` | `formula_expr`，只引用其他指標 | 客單價 = `{pay_amount} / {pay_buyers}` |

- 公式語法：`{指標編碼}`、數字常量、`+ - * /`、括號；由 Go 解析，引用寫入 `term_dependency(kind=formula)`。
- 可用維度：原子指標顯式列出（必須是度量所屬實體或其 `many_to_one` 可達實體的屬性）；派生 / 複合未列時取上游交集，列了則必須是交集的子集。
- `count_distinct` 與比率類複合指標默認 `non_additive`；聚合為 `sum` 的原子指標默認 `additive`。
- 原有 `formula` 文本字段保留為「業務口徑說明」，給人看；`metric_def` 是給機器算的。

### 5.3 業務規則

條件樹只引用屬性術語，不寫 SQL，這樣同一規則可以編譯到不同數據源（MySQL / StarRocks / Oracle / API 參數）：

```json
{"and": [
  {"attr": "order.status", "op": "in", "values": ["PAID", "SHIPPED", "DONE"]},
  {"not": {"attr": "order.is_test", "op": "eq", "values": [true]}}
]}
```

- 運算符沿用 `value_mapping`：`eq | ne | in | not_in | between | like`，另加 `is_null | not_null`；值類型按屬性 `data_type` 校驗。
- 也允許 `{"term": "vip_buyer"}` 引用 `dim_value` 術語，複用其值映射。
- 條件中的屬性必須屬於規則的實體，或其 `many_to_one` 可達實體。
- `filter` 規則用作派生指標的修飾和查詢時的限定條件；`constraint` 規則描述數據應滿足的約束（後續數據質量檢查使用），本期只存儲和校驗。

### 5.4 語義關係

- 通用關係（`term_relation`）：`is_a` 必須同類型且無環；`replaced_by` 只能由 deprecate 動作寫入。
- 結構關係（`entity_relation`）：兩端都是實體；`join_keys` 兩側都是對應實體的屬性，數據類型一致。
- 「可達實體」= 沿 `many_to_one` / `one_to_one` 方向可以到達的實體，用於維度與規則的合法性判斷（避免指標被扇出重複計算）。

## 6. 版本與治理

### 6.1 生命週期

沿用 `draft → in_review → published → deprecated`，增加：

1. **提交校驗**：`submit` 前運行 §5 的全部規則，失敗返回 422 並列出每條問題；`POST /terms/{ref}:validate` 可單獨運行。
2. **依賴就緒**：`approve` 時其依賴必須已發布（或在同一批審批中）。
3. **修改已發布對象**：在草稿副本上編輯，當前發布版繼續對外；審批後版本號 +1，寫 `term_version` 快照。
4. **廢棄保護**：有已發布的下游依賴時不能直接 deprecate，必須指定 `replaced_by` 或先處理下游；返回下游清單。

### 6.2 影響分析

`GET /terms/{ref}/lineage?direction=up|down&depth=n` 基於 `term_dependency` 返回上游 / 下游。管理端在編輯、廢棄前展示「將影響 N 個指標 / 規則」。

### 6.3 語義模型發布

- `POST /domains/{code}/releases {tag, notes}`：凍結該域當前全部 published 對象的版本；跨域依賴（如 `common` 域的時間口徑）按閉包一併寫入。
- 讀取接口（`/terms/{ref}`、`/search`、`/resolve`、`/normalize`、`/bindings/lookup`、MCP）增加可選參數 `release=ecommerce@2026.12.1`：指定時從快照讀，不指定時讀最新發布版。
- `GET /domains/{code}/releases/{tag}/diff?from=<tag>`：兩次發布之間新增 / 修改 / 廢棄的對象。
- `GET /domains/{code}/releases/{tag}/manifest`：導出 YAML，可放進 Git，也作為下游分析引擎的輸入。

## 7. 接口

| 接口 | 說明 |
|------|------|
| `POST /terms`、`PATCH /terms/{ref}` | 請求體增加 `spec`，結構按 term_type 決定；草稿可不完整，提交時校驗 |
| `GET /terms/{ref}` | 返回 `spec`（引用展開為術語摘要）；依賴摘要隨 lineage 在 M5.2 提供 |
| `POST /terms/{ref}:validate` | 只校驗不保存 |
| `GET /terms/{ref}/lineage` | 上下游依賴 |
| `GET /terms/{ref}/versions`、`/versions/{v}`、`/versions/{v}/diff?to=` | 版本歷史與差異 |
| `GET/POST /terms/{ref}/relations`、`DELETE /term-relations/{id}` | 通用語義關係 |
| `GET/POST /entity-relations`、`PATCH/DELETE /entity-relations/{id}` | 實體關係 |
| `GET /entities/{ref}/model` | 實體 + 屬性 + 關係 + 以它為主體的指標與規則，一次返回 |
| `GET/POST /domains/{code}/releases`、`/{tag}`、`/{tag}/diff`、`/{tag}/manifest` | 語義模型發布 |
| `POST /metamodel:import` | 元模型 YAML 清單導入（dry-run、冪等，與綁定清單同一風格） |

**MCP**：`get_term` 帶出 `spec`；新增 `explain_metric`（逐層展開派生 / 複合指標到原子度量、規則與時間週期）和 `get_entity_model`；`resolve` / `normalize` 的結果附帶指標類型與可用維度。指南新增 `metamodel` 主題，並更新 `sql` 主題：「派生指標的限定條件必須來自 `explain_metric`，不得自行推測」。

**管理端**：術語編輯頁按類型顯示結構化表單（實體屬性表、指標構建器、條件樹編輯器）；新增「實體模型」頁（實體、屬性、關係圖）、「版本」頁簽（快照與差異）、「發布」頁（發布列表、差異、導出）。

## 8. 電商演示模型

`make seed` 在開發環境發布 `ecommerce@demo-v1`。訂單明細以 `order.id` 為主鍵，通過 `order.buyer_id → buyer.id` 取得買家等級。原子指標 `pay_amount` 聚合支付金額，`pay_buyers` 計算去重買家數。派生指標 `pay_amount_30d` 引用基礎指標、近三十天的時間口徑和已支付訂單規則。複合指標 `avg_order_value` 用支付金額除以去重買家數，兩個運算元共同支援按買家等級分組。[v1 YAML 清單](../scripts/demo/metamodel-v1.yaml) · [物理字段綁定](../scripts/demo/bindings.yaml)

## 9. 實施步驟與驗收

| 步驟 | 內容 | 驗收 |
|------|------|------|
| M5.1 結構與校驗 | 遷移 0005；`domain` 中的類型、運算符、公式解析與校驗；`spec` 讀寫；依賴圖；實體 / 語義關係接口；`:validate` | Go 單元測試覆蓋全部校驗規則（循環、可達性、類型、公式）；契約測試覆蓋 CRUD 與 422 |
| M5.2 版本與發布 | 草稿副本編輯、快照、版本差異、廢棄保護、lineage、release 創建 / diff / manifest、`release` 參數 | 契約測試：發布後修改不影響按 release 讀取；跨域閉包；diff 正確 |
| M5.3 消費側 | search / resolve / normalize / lookup 附帶 spec 摘要；MCP `explain_metric`、`get_entity_model` 與 `metamodel` 指南；元模型清單導入；演示數據 | MCP 測試；`make seed` 後示例全部發布並可解釋 |
| M5.4 管理端與文檔 | 結構化表單、實體模型頁、版本、發布頁；更新 02 / 05 / 07 / 10 | 管理端操作走通示例全流程 |

## 10. 兼容性

- 遷移只新增表和列，不改寫現有數據；現有 `entity` / `metric` / `dimension` 術語沒有 `spec` 時視為「未建模」，繼續正常檢索與綁定，管理端提示補齊。
- 未建模的已發布術語不受新校驗影響；一旦補 `spec` 並重新提交，就按新規則校驗。
- 不帶 `release` 參數的現有調用方行為不變。

## 11. M5.1 落地說明

已交付：遷移 `0005_semantic_metamodel`、`internal/domain/metamodel.go`（枚舉、公式解析、條件樹、取值類型）、
`internal/app/metamodel*.go`（spec 讀寫、依賴圖、完整性校驗、語義關係、實體關係、實體模型）、
`internal/api/handlers_metamodel.go`，以及單元測試 `internal/domain/metamodel_test.go` 和契約測試 `tests/contract/test_metamodel.py`。

與設計稿的差異和補充：

| 項目 | 落地方式 |
|------|---------|
| 草稿可以不完整 | `attribute_def.entity_term_id / data_type`、`rule_def.entity_term_id / condition` 允許為空；保存時只校驗結構、枚舉、引用存在且類型正確、指標引用無環（422），完整性在 `:validate` / 提交 / 審批時檢查 |
| spec 的輸出 | 只在單個術語的接口（創建、讀取、修改、生命週期動作）返回；未建模時不返回 `spec` 字段；列表接口不帶 spec |
| 引用寫法 | 輸入接受整數 id、`code`（同業務域）、`domain:code`、帶 `id` 的對象；輸出展開為 `{id, domain, code, name, term_type, status}`，因此 GET 的 spec 可原樣寫回 |
| 指標輸出 | `additivity` 未顯式指定時給出推導值（原子按聚合、派生沿用基礎指標、複合不可加）；複合指標附 `formula_refs`；派生指標附 `modifiers` |
| 實體 spec | `keys` 由 `is_key` 屬性推導，只讀；`primary_dataset` 接受數據集 id 或 `source:schema.table` |
| 校驗範圍 | 有 `entity_def` 或有屬性指向的實體才算已建模；`attribute` / `rule` 類型必須有 spec 才能提交；其餘類型沒有 spec 時視為未建模（`modeled: false`），不做元模型校驗 |
| 額外校驗 | 引用了已廢棄術語；屬性的字段綁定不在實體的數據集上；`value_of` 維度取值的值映射不在屬性綁定的字段上 |
| 審批 | 依賴的術語必須已發布，否則 409 並列出未發布的依賴 |
| 類型變更 | 改變 spec 種類時，若被其他術語引用則 409，否則清除舊定義；attribute → dimension 要求屬性種類為 dimension |
| 語義關係 | `is_a` 兩端類型相同且無環；`value_of` 只能從 dim_value 指向屬性；`replaced_by` 由廢棄動作自動登記，不能手工新增或刪除 |
| 實體關係 | 關係名遵循編碼格式，同一對實體下唯一；關聯鍵兩側必須分屬兩端實體且數據類型一致；兩端實體不可修改 |
| 可達性 | 沿 `many_to_one` / `one_to_one`（及反向的 `one_to_many`）可到達的實體；原子指標的維度、派生指標的修飾規則、規則條件中的屬性都必須可達 |

## 12. M5.2 落地說明

已交付：遷移 `0006_versions_releases`（`term_revision`、`term_version`、`semantic_release`、`release_item`）、
`internal/app/versions.go`（待審修訂、快照、版本差異、lineage、廢棄保護）、`internal/app/releases.go`（發布、差異、清單、按發布讀取）、
`internal/domain/diff.go`（JSON 差異），以及契約測試 `tests/contract/test_versions.py`。

| 項目 | 落地方式 |
|------|---------|
| 修改已發布術語 | `PATCH /terms/{id}` 不再直接生效，而是累積到該術語唯一的待審修訂（字段 + spec，後一次覆蓋前一次）；保存前在保存點裡試應用一次，結構錯誤立即返回。響應仍是當前發布版，附 `revision` 摘要；請求可帶 `change_note` |
| 修訂審核 | 有修訂時 `:submit` / `:reject` / `:approve` 作用於修訂：submit 試應用並運行完整性校驗；approve 應用修改、版本 +1、校驗、要求依賴已發布、發布草稿別名、寫快照。修訂審核中不能再改（先駁回）。`GET /terms/{id}/revision` 返回差異與生效後的預覽，`DELETE` 丟棄 |
| 修訂範圍 | 只包含術語字段與 spec；別名沿用自身的草稿 / 審核流程，字段綁定、值映射、語義關係仍即時生效（它們會進入下一次快照） |
| 版本快照 | 每次審批寫 `term_version`：術語（含 spec）、已發布別名、字段綁定、值映射、出向語義關係；綁定去掉行 id。M5.2 之前發布的術語沒有歷史快照，首次被發布凍結時補記當前版本 |
| 版本差異 | `GET /terms/{id}/versions/{v}/diff?to=` 按 JSON 路徑列出葉子級差異，版本號不計入；`to` 缺省為最新版本 |
| lineage | `GET /terms/{id}/lineage?direction=up|down|both&depth=1..10`（缺省 both、3），基於 `term_dependency` |
| 廢棄保護 | 不指定 `replaced_by` 時，仍被已發布術語依賴則 409 並列出下游；指定替代術語時允許廢棄，下游在校驗中得到「引用了已廢棄的術語」提示。廢棄時丟棄待審修訂 |
| 發布 | `POST /domains/{code}/releases {tag, notes}`（reviewer）凍結該域全部已發布術語，並沿依賴圖把跨域依賴（已發布或已廢棄的）一併凍結；沒有已發布術語時 409；`{tag}:retire` 停用（仍可讀） |
| 按發布讀取 | 本期支持 `GET /terms/{id}?release=domain@tag`（返回快照中的術語，附 `release`）和清單導出；`/search`、`/resolve`、`/normalize`、`/bindings/lookup` 與 MCP 的 `release` 參數移到 M5.3 |
| 清單 | `GET /domains/{code}/releases/{tag}/manifest?format=yaml|json`（缺省 YAML 下載），內容為凍結的全部快照，每項附 `version` |

## 13. M5.3 消費側

| 入口 | 行為 |
|------|------|
| `POST /search`、`/resolve`、`/normalize` | 已建模術語帶 `term.spec` 摘要。指標包含種類、可加性與有效維度，派生繼承基礎指標，複合取交集。具體公式與規則條件從上下文或指標解釋取得。 |
| `POST /bindings/lookup` | 每個術語返回 `spec` 與綁定，可按數據集過濾。指定發布時，請求中任一術語不在該發布便返回 404。 |
| `GET /terms/{id}/context` | 返回術語的完整 spec、已發布別名、字段綁定與值映射。 |
| `GET /metrics/{ref}/explain` | 返回根指標 `metric`、是否建模 `modeled` 及按術語 id 去重的 `nodes`。沿 base、formula_refs、measure、modifiers 和 time_period 可還原計算依賴，規則節點包含條件樹與引用字段的物理綁定。 |
| `GET /entities/{ref}/model` | `published_only=true` 可限定已發布對象。歷史模型依發布內的屬性推導主鍵。新發布會凍結閉包內的實體關係和關聯鍵，並在發布清單中匯出 `entity_relations`。M5.2 建立的發布以 `relations_recorded=false` 標示缺少的關係歷史。 |
| MCP | `explain_metric` 和 `get_entity_model` 接受 `term_id`。查詢和術語工具都可傳 `release`，工作流見 `get_usage_guide(topic="metamodel")`。 |
| `POST /metamodel:import?dry_run=true` | writer 可試跑 YAML 或 JSON。支援 entities（可巢狀 attributes）、attributes、rules、metrics、time_expressions 與 entity_relations。匯入先登記編碼，再解析清單內的前向引用、關聯鍵及跨域引用，整批校驗成功才寫入。 |

GET 用查詢參數 `release=domain@tag`，POST 也可將 `release` 放進 JSON。歷史查詢的詞典、分詞、候選、物理綁定與規則均取自該發布。首次混合檢索會從凍結文字建立全文與向量索引，後續查詢重用。引擎離線時搜尋可用快照名稱與別名，已有的全文索引也可使用。數據集宜用綁定回傳的完整引用，例如 `demo_dw:dw.dwd_order`。

清單內的術語以業務域與編碼識別，實體關係以兩端與名稱識別。成功套用回傳 `created`、`updated`、`unchanged` 和各項 id。已發布術語的變更進入待審修訂，實體關係沿用即時管理流程。清單試跑或業務校驗失敗時 `applied=false`，失敗項的原因在 `detail`。術語審批快照包含當時的別名與綁定，之後直接改動的映射會在該術語下一次審批時進入快照。

電商示例使用 reader 即可驗證凍結的規則與買家分組維度。

```bash
curl -s -H 'Authorization: Bearer dev-reader-key' \
  'http://localhost:8000/api/v1/metrics/ecommerce:pay_amount_30d/explain?release=ecommerce@demo-v1'
```

## 14. M5.4 管理端

術語詳情中的編輯器依類型呈現結構化表單。編輯已發布術語會載入待審預覽，並可查看下游影響與逐欄差異。「版本」頁簽可選擇快照及對照版本。

「實體模型」顯示屬性、主鍵、關係圖與相關指標，支援複合關聯鍵與歷史發布。審核者可在「語義發布」建立或退役標籤，讀者可比較版本、讀取凍結術語及下載 YAML。清單導入支援元模型與字段映射兩種清單。[管理端操作](10-web-console.md#元模型操作)


## 15. M6 模型、證據與發布

**計算口徑**　指標的 `effective_time_attr` 展開實際採用的時間錨點。派生指標沿用基礎指標的時間，快照取 `first` 或 `last` 時需把錨點列入不可加維度。複合運算式的除法及同比比率需要 `zero_division`。比率的預設展示格式為 `0.0%`，可依指標覆寫。公式保存為可讀字串與白名單 AST。嚴格層級可用來源資料查證每個子層值的父層數，遇到反例會阻擋該定義送審。

**業務規則**　`classification` 決策表可以用屬性或具有實體主鍵維度的指標做輸入。輸出須屬於目標屬性的枚舉，`unique` 會檢查重疊與可判定的缺口。規則說明列出實際參數及門檻，只有 `compile_to_filter` 可修飾派生指標。

**資料與證據**　同步記錄每個資料集的結構摘要與欄位差異。欄位刪除或型別變更會使相關綁定失效，來源健康頁可追溯受影響的指標及規則。欄位、映射、關係和層級驗證各自保存取樣範圍與結果，SQL 每側最多取樣 1,000 筆，查證有 12 秒上限。OpenAPI 來源的資料驗證回傳 `unsupported`。人工指標基準保存期望值、容差及適用範圍。

**清單與審批**　新元模型清單採 `version: 2`。版本 1 清單，包含省略版本的舊清單，可保留缺少錨點的週期指標和缺少除零策略的複合指標為草稿。`warnings` 列出需補的欄位，送審仍會執行完整校驗。一起匯入實體、屬性與依賴指標時，傳入 `change_set` 可一次提交及審批全部成員。批次固定每個成員的內容摘要，審核期間改動內容會退回重新提交。

**發布與回復**　建立發布可選試跑與嚴格檢查。啟用標籤後，`release=ecommerce@current` 會跟隨該域的指針。指定術語或單一業務域時也可用 `release=current`。指定固定標籤可重現歷史定義，省略發布則沿用讀取現行已發布術語的行為。MCP 設定 `SEMNEXUS_MCP_DEFAULT_RELEASE=current` 和 `SEMNEXUS_DEFAULT_DOMAIN=ecommerce` 可讓讀取工具跟隨演示域。

**銷售模型**　`make seed` 建立 `ecommerce@demo-v1` 與 `ecommerce@demo-v2`。在 v2，`delivery_region` 從訂單直達收貨區域，`store_region` 經門店到達銷售區域。同為城市欄位，前者可依利潤率分組，後者僅開放銷售額分組。可用下列命令讀取凍結的角色與矩陣。

```bash
curl -s -H 'Authorization: Bearer dev-reader-key' \
  'http://localhost:8000/api/v1/models/ecommerce:sales_model?release=ecommerce@demo-v2'
```


## 16. 五類業務詞彙與 v3 清單

同一組實體、屬性、規則、指標與分析模型可由五類建模表單建立。關係採用時保存實際抽樣證據，生成的鍵、度量和計算模型跟隨主項審批。發布後，查詢根據分析角色和已核准的可用維度執行，解釋接口可展開這些依賴。

`make seed` 以 v1 清單保留 `ecommerce@demo-v1`，再用 `scripts/demo/metamodel-v3.yaml` 建立 `ecommerce@demo-v2`。演示中的角色、層級及決策表沿用具名的完整定義。每個對象的 `fields` 同時指定物理欄位與語義屬性，新的清單可直接使用聚合簡寫、`values: auto` 與 `relations: auto`。原 v2 清單保留作為相容性對照。[簡化建模規格](14-simplified-modeling.md)
