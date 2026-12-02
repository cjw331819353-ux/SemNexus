# 02 · 領域模型

術語共用治理負責人 `steward`、標籤 `tags`、適用與排除範圍 `scope`、業務生效日 `valid_from`／`valid_to` 及外部 `external_iri`。可見性 `visibility` 區分使用者詞彙（`public`，進入檢索與詞典）與計算管線（`internal`，只在模型、快照與口徑解釋中出現）；`origin`（`manual`／`generated`）與 `generated_by` 記錄由建模接口生成的術語及其主項，見 [14 · 簡化建模](14-simplified-modeling.md)。`concept_def` 保存概念類別、納入與排除條件、正反例和定義來源。別名可登記語言和多義澄清問題。

`entity_def` 記錄時間角色，`entity_key` 保存備用組合鍵。`attribute_def` 保存敏感等級、允許的操作、值域與衍生公式。衍生引用以 `term_dependency.kind=derived_from` 參與血緣與循環檢查。

`entity_relation` 區分正反向標籤、角色與可選性，`semantic_evidence` 追加基數驗證結果。`semantic_edge` 匯總依賴、語義及實體關係。指標維度與規則葉節點使用 `via` 選擇至多四跳的路徑。

## 1. 概念關係

```mermaid
erDiagram
    BUSINESS_DOMAIN ||--o{ SUBJECT_AREA : contains
    SUBJECT_AREA ||--o{ SUBJECT_AREA : "parent of"
    BUSINESS_DOMAIN ||--o{ TERM : owns
    SUBJECT_AREA ||--o{ TERM : classifies
    TERM ||--o{ ALIAS_BINDING : "referred by"
    ALIAS ||--o{ ALIAS_BINDING : binds
    TERM ||--o{ FIELD_BINDING : "maps to"
    DATASET ||--o{ DATASET_FIELD : has
    DATASET_FIELD ||--o{ FIELD_BINDING : "bound by"
    TERM ||--o{ VALUE_MAPPING : "enum values"
    TERM ||--o{ TERM_RELATION : relates
```

| 概念 | 說明 | 例子 |
|------|------|------|
| **業務域** BusinessDomain | 一級分類，相對穩定，通常對應部門 / 業務線，由平台管理員維護 | 電商、金融、供應鏈、人力 |
| **主題域** SubjectArea | 掛在業務域下的可選分類，支持多級樹，業務方可按實際場景**隨時新增** | 電商 › 交易、電商 › 用戶 › 會員 |
| **術語** Term | 標準概念（唯一的「正式說法」），帶定義、類型、負責人 | 「成交總額」「高價值客戶」 |
| **別名** Alias | 黑話、縮寫、口語、英文、錯別字等非正式說法 | 「GMV」「大客」「流水」 |
| **別名綁定** AliasBinding | 別名 → 術語的多對多映射，**帶作用域與權重** | 「大客」在電商域 → 高價值客戶；在 B2B 域 → 大客戶（KA） |
| **數據源** DataSource | 物理數據源（SQL 庫 / OpenAPI），只存配置與憑據引用，見 [08](08-data-binding.md) | `demo_dw`、`trade_api` |
| **數據集 / 字段** Dataset / DatasetField | 表、視圖或 API 接口；字段為列或 API 參數 / 響應字段（`location` 區分），由數據源同步或手工登記 | `demo_dw:dw.dws_trade_d.gmv_amt`、`trade_api:getTradeStats.response.data.gmv` |
| **字段綁定** FieldBinding | 術語 → 字段（指標 / 維度），可帶表達式與過濾 | 成交總額 → `SUM(gmv_amt)` where `order_status<>'CANCEL'` |
| **值映射** ValueMapping | 術語（或別名）→ 某字段的具體枚舉值 | 「白金卡」→ `card_level='P'`；「大客」→ `customer_level IN ('VIP3','VIP4')` |
| **術語關係** TermRelation | 上下位、相關、反義、替代（廢棄術語指向新術語） | 「淨利潤」is_a「利潤」 |

> 「黑話 → 數據集字段值」由 **Alias → Term → ValueMapping** 兩跳完成：別名只負責「說的是哪個概念」，值映射負責「這個概念在哪個字段取什麼值」。這樣同一概念換了數據集只需改映射，別名不用動。

## 2. 術語類型（term_type）

| 類型 | 含義 | 典型綁定 |
|------|------|---------|
| `metric` | 指標 | FieldBinding（聚合表達式） |
| `dimension` | 維度（可分組的實體屬性） | FieldBinding（字段） |
| `attribute` | 實體屬性（標識、度量、時間、描述；M5 新增） | FieldBinding（字段） |
| `dim_value` | 維度取值 / 枚舉值 | ValueMapping |
| `entity` | 業務實體 | 數據集 |
| `rule` | 篩選、品質約束或分類規則 | 條件樹、參數、決策表與輸出枚舉 |
| `time_expr` | 時間口徑（本月、上季度、財年） | 規則（見 03 文檔） |
| `concept` | 業務定義、判定邊界與正反例 | `denotes` 指向業務對象 |
| `hierarchy` | 有序的粗至細層級 | 層級屬性與可選標籤 |
| `model` | 分析模型或實體模型 | 事實實體、角色路徑、指標及允許的維度操作 |

> entity / attribute / dimension / metric / rule 可帶結構化定義 `spec`（實體主鍵、屬性所屬實體、原子 / 派生 / 複合指標、條件樹等），
> 表結構與規則見 [11-semantic-metamodel.md](11-semantic-metamodel.md)。

## 3. 表結構（PostgreSQL，核心字段）

> 下表記錄基本模型的設計。基礎表與後續元模型、版本、發布的實際結構均以 `internal/store/migrations/` 內的遷移為準。與設計稿的差異：
> 主題域 `path` 用 `VARCHAR + text_pattern_ops` 前綴索引代替 `ltree`（免裝擴展）；`filter`、`values` 是 SQL 保留字，
> 列名改為 `filter_expr`、`match_values`（API 字段名不變）；`alias_binding` 唯一約束使用 `NULLS NOT DISTINCT`（PG15+）。

```sql
-- 業務域
CREATE TABLE business_domain (
  id            BIGSERIAL PRIMARY KEY,
  code          VARCHAR(64) UNIQUE NOT NULL,   -- ecommerce
  name          VARCHAR(128) NOT NULL,         -- 電商
  description   TEXT,
  owner         VARCHAR(128),
  status        VARCHAR(16) NOT NULL DEFAULT 'active',
  created_at    TIMESTAMPTZ DEFAULT now(),
  updated_at    TIMESTAMPTZ DEFAULT now()
);

-- 主題域（樹形，可動態增刪）
CREATE TABLE subject_area (
  id            BIGSERIAL PRIMARY KEY,
  domain_id     BIGINT NOT NULL REFERENCES business_domain(id),
  parent_id     BIGINT REFERENCES subject_area(id),
  code          VARCHAR(64) NOT NULL,
  name          VARCHAR(128) NOT NULL,
  path          LTREE,                          -- ecommerce.trade.order，便於子樹查詢
  description   TEXT,
  sort_order    INT DEFAULT 0,
  status        VARCHAR(16) NOT NULL DEFAULT 'active',
  UNIQUE (domain_id, code)
);

-- 術語
CREATE TABLE term (
  id            BIGSERIAL PRIMARY KEY,
  domain_id     BIGINT NOT NULL REFERENCES business_domain(id),
  subject_id    BIGINT REFERENCES subject_area(id),   -- 主題域可選
  code          VARCHAR(128) NOT NULL,
  name          VARCHAR(256) NOT NULL,                -- 標準名稱
  name_en       VARCHAR(256),
  term_type     VARCHAR(32) NOT NULL,
  definition    TEXT,
  formula       TEXT,                                 -- 業務口徑說明
  owner         VARCHAR(128),
  status        VARCHAR(16) NOT NULL DEFAULT 'draft', -- draft/in_review/published/deprecated
  version       INT NOT NULL DEFAULT 1,
  replaced_by   BIGINT REFERENCES term(id),
  extra         JSONB DEFAULT '{}',
  created_by    VARCHAR(128), created_at TIMESTAMPTZ DEFAULT now(),
  updated_by    VARCHAR(128), updated_at TIMESTAMPTZ DEFAULT now(),
  UNIQUE (domain_id, code)
);

-- 別名文本（去重存儲）
CREATE TABLE alias (
  id            BIGSERIAL PRIMARY KEY,
  text          VARCHAR(256) NOT NULL,
  text_norm     VARCHAR(256) NOT NULL,   -- 歸一化後（簡體/半角/小寫），用於匹配
  pinyin        VARCHAR(512),            -- 拼音，用於同音容錯
  UNIQUE (text_norm)
);

-- 別名 → 術語 綁定（帶作用域）
CREATE TABLE alias_binding (
  id            BIGSERIAL PRIMARY KEY,
  alias_id      BIGINT NOT NULL REFERENCES alias(id),
  term_id       BIGINT NOT NULL REFERENCES term(id),
  alias_type    VARCHAR(32) NOT NULL,    -- slang/abbr/colloquial/english/typo/legacy
  scope_domain_id  BIGINT REFERENCES business_domain(id),  -- NULL = 全局
  scope_subject_id BIGINT REFERENCES subject_area(id),
  weight        REAL NOT NULL DEFAULT 1.0,
  source        VARCHAR(32) DEFAULT 'manual', -- manual/import/mined/mcp_suggest
  status        VARCHAR(16) NOT NULL DEFAULT 'draft',
  UNIQUE (alias_id, term_id, scope_domain_id, scope_subject_id)
);

-- 數據集與字段（可由數據目錄同步）
CREATE TABLE dataset (
  id BIGSERIAL PRIMARY KEY, source VARCHAR(64), catalog VARCHAR(128),
  schema_name VARCHAR(128), table_name VARCHAR(256) NOT NULL,
  description TEXT, domain_id BIGINT REFERENCES business_domain(id)
);
CREATE TABLE dataset_field (
  id BIGSERIAL PRIMARY KEY, dataset_id BIGINT NOT NULL REFERENCES dataset(id),
  name VARCHAR(256) NOT NULL, data_type VARCHAR(64), description TEXT,
  UNIQUE (dataset_id, name)
);

-- 術語 → 字段
CREATE TABLE field_binding (
  id BIGSERIAL PRIMARY KEY,
  term_id    BIGINT NOT NULL REFERENCES term(id),
  field_id   BIGINT NOT NULL REFERENCES dataset_field(id),
  role       VARCHAR(16) NOT NULL,     -- metric/dimension/filter/key
  expression TEXT,                     -- SUM(gmv_amt)
  filter     TEXT,                     -- order_status <> 'CANCEL'
  is_primary BOOLEAN DEFAULT false,
  status     VARCHAR(16) NOT NULL DEFAULT 'draft'
);

-- 術語 → 具體字段值
CREATE TABLE value_mapping (
  id BIGSERIAL PRIMARY KEY,
  term_id    BIGINT NOT NULL REFERENCES term(id),
  field_id   BIGINT NOT NULL REFERENCES dataset_field(id),
  operator   VARCHAR(16) NOT NULL DEFAULT 'eq',  -- eq/in/between/like
  values     JSONB NOT NULL,                     -- ["VIP3","VIP4"]
  display    VARCHAR(256),
  status     VARCHAR(16) NOT NULL DEFAULT 'draft'
);

-- 術語關係
CREATE TABLE term_relation (
  from_term_id BIGINT REFERENCES term(id),
  to_term_id   BIGINT REFERENCES term(id),
  rel_type     VARCHAR(16),            -- is_a/part_of/related/antonym/replaced_by
  PRIMARY KEY (from_term_id, to_term_id, rel_type)
);
```

> 數據綁定層新增的表與字段（`data_source`、`sync_run`，`dataset` / `dataset_field` 的 kind、location、json_path、sync_state 等）見 [08-data-binding.md](08-data-binding.md) 第 2 節。

### 檢索與運營輔助表

```sql
-- 檢索文檔（每個術語、每條別名綁定各一行，多向量表示）
CREATE TABLE search_doc (
  id          BIGSERIAL PRIMARY KEY,
  term_id     BIGINT NOT NULL REFERENCES term(id),
  doc_kind    VARCHAR(16) NOT NULL,   -- term_name/alias/definition
  ref_id      BIGINT,                 -- alias_binding.id 等
  domain_id   BIGINT, subject_path LTREE,
  content     TEXT NOT NULL,
  tsv         TSVECTOR,               -- jieba 分詞後以 simple 配置寫入
  embedding   VECTOR(1024),           -- bge-m3
  status      VARCHAR(16)
);
CREATE INDEX ON search_doc USING GIN (tsv);
CREATE INDEX ON search_doc USING HNSW (embedding vector_cosine_ops);
CREATE INDEX ON search_doc USING GIN (content gin_trgm_ops);

CREATE TABLE alias_suggestion (...);  -- 待審核的新別名（來源：MCP / 反饋 / 挖掘）
CREATE TABLE query_log (...);         -- query、域、命中、得分、是否被採納、耗時
CREATE TABLE feedback (...);          -- 用戶對結果的確認 / 糾正
CREATE TABLE outbox (...);            -- 索引同步事件
CREATE TABLE audit_log (...);         -- 所有寫操作審計
```

### 元模型與發布快照

`entity_def`、`attribute_def`、`metric_def`、`rule_def` 以術語 id 保存結構化定義。`term_dependency` 記錄度量、基礎指標、規則與公式引用等依賴。`entity_relation` 記錄實體間的基數與關聯鍵。

`semantic_release` 與 `release_item` 固定一個業務域及其跨域依賴的術語版本。新發布同步凍結可見的實體關係。歷史搜尋索引可依快照重建，舊發布的實體關係紀錄狀態可由 `relations_recorded` 查詢。[元模型遷移與設計](11-semantic-metamodel.md)

| M6 結構 | 保存的內容 |
|---|---|
| `metric_def`、`metric_non_additive_dim`、`hierarchy_def` | 錨點、公式 AST、比較與除零策略、不可加維度、層級順序 |
| `rule_def` | 執行方式、參數、決策表、輸出屬性與解釋模板 |
| `dataset_schema`、`semantic_evidence` | 按摘要保留來源結構歷史，按次追加實測結果及人工登記的基準 |
| `change_set`、`change_set_item`、`review_record` | 批次成員、提交時的摘要、審核人、意見及失效歷史 |
| `business_domain.active_release_id` | 該域當前啟用的不可變發布 |
| `model_def`、`model_role`、`model_metric`、`model_dimension` | 事實實體及維度角色，以及每個指標可採用的角色、屬性與操作 |

## 4. 術語生命週期

```mermaid
stateDiagram-v2
    [*] --> draft: 新建 / 導入 / 建議被採納
    draft --> in_review: 提交審核
    in_review --> draft: 駁回
    in_review --> published: 域負責人審批
    published --> published: 建立草稿修訂，審批通過後版本加一
    published --> deprecated: 廢棄（可指定 replaced_by）
    deprecated --> [*]
```

- 修改已發布術語時，修改先存為待審修訂（`term_revision`），當前發布版繼續對外；修訂審批後才生效、版本 +1，並寫版本快照（`term_version`）。未指定發布時檢索目前已發布的術語。指定 `release=domain@tag` 時，詞典、索引、綁定與口徑依賴都來自同一次語義發布。[版本與消費模型](11-semantic-metamodel.md)
- 廢棄術語的別名自動轉綁到 `replaced_by` 術語（審核後生效）。

## 5. 業務域 / 主題域的設計要點

1. **主題域可選**：術語必須屬於某業務域，`subject_id` 可空——業務剛接入時往往說不清主題劃分，不應成為入庫門檻。
2. **動態新增**：主題域增刪是普通 CRUD，無需改代碼或重建索引；`search_doc.subject_path` 冗餘存 `ltree` 路徑，主題域移動時由 outbox 異步刷新。
3. **檢索過濾支持子樹**：`subject=ecommerce.trade` 會匹配其下所有子主題（`subject_path <@ 'ecommerce.trade'`）。
4. **跨域共享術語**：通用術語（如「同比」「環比」）放在名為 `common` 的公共業務域，所有域檢索時默認並入、權重略低。
5. **權限**：按業務域授權（讀 / 寫 / 審核），與企業 IAM 對接；MCP 調用透傳身份，只能看到有權限的域。

## 6. 簡化建模的依賴與審核

業務對象選定主表後，以實體的鍵、事件時間或快照時間連到同步欄位。指標和維度沿用已有的欄位綁定。缺少的度量、關聯鍵或時間屬性會帶有 `origin=generated` 與 `generated_by`。帶歧義的時間或關係路徑需在預覽中選定。

每個簡化指標以內部分析模型記錄可達維度、角色與允許操作。分類維度可依角色分組，長文字維度只開放其可用操作。維度值由 `value_of` 和該欄位的 `eq` 或 `in` 映射共同識別。同一原值可在不同維度各有其業務含義。限定條件保存為 `rule_def`，其參數有型別和預設值。

`change_set_item.parent_term_id` 將生成的內部項目掛到主項。審批會凍結該批次的內容和依賴。已發布對象新增的關係與證據在其修訂通過後生效。使用者手動指定的指標維度或分析模型由進階表單維護。
