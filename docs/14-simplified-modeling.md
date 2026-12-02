# 14 · 簡化建模：五類核心術語 + 自動推導

> 狀態：S1–S6 已實作，涵蓋五類建模表單、v3 清單、批次審核與發布查詢。基線為 M6 完成後的 `dev`（`1529548`）。實作與計畫的差異見 [§13](#13-實作紀錄)。
> 前置文件：[11 · 統一語義元模型層](11-semantic-metamodel.md)、[12 · 元模型差距分析與 M6 改造計畫](12-metamodel-gap-analysis.md)。

## 1. 問題

M5 / M6 讓元模型能精確表達口徑，但建模成本落在使用者身上。

| 現象 | 例子 |
|------|------|
| 計算管線被當成術語 | 演示清單 7 個實體需要約 30 個屬性，其中 `order.buyer_id`、`store.region`、`order.product` 等關聯鍵沒有人會以名稱查詢 |
| 已知資訊要求手填 | 屬性的 `data_type` 已在同步的欄位類型中；主鍵已在 `dataset_field.props.primary_key` 中 |
| 一個可查指標要建很多對象 | 「按會員等級看支付金額」需要：訂單、買家兩個實體，三個鍵屬性，一條實體關係，一個度量屬性，一個指標，一個維度，以及各自的字段綁定，約 9 個對象、9 次審核 |
| 檢索與審核範圍過大 | 全部 10 種術語類型一律進入檢索與詞典（`indexer` 只以 `status='published'` 過濾），每個都要走審核 |
| 清單冗長 | 演示的元模型清單 163 行，綁定清單 98 行 |

使用者查詢時實際說出口的詞分兩部分：

- **五類需要配置的詞彙**：業務對象、指標、維度、維度值、限定條件（有效訂單、已支付訂單）。
- **內建的時間口徑**（近 30 天、上月）：已由 normalize 的內建規則處理，使用者只需補別名或自訂期間。

### 1.1 三種過濾條件

查詢執行時，維度值、限定條件、時間口徑都會編譯為 `WHERE` 條件，但三者作用的對象和配置者不同，因此不合併為一個類型：

| 來源 | 例子 | 作用在 | 配置者 | 實作 |
|------|------|--------|--------|------|
| 維度值 | 華東、金卡會員 | 單一維度 = 某值 | 從欄位取值勾選 | `dim_value` + 值映射 |
| 限定條件 | 有效訂單、已支付訂單 | 多欄位組合，業務口徑固定 | 業務方定義一次 | `rule`（`kind=filter`，`execution_mode=compile_to_filter`），支援參數 |
| 時間口徑 | 近 30 天、上月 | 不綁欄位，套用到各指標的時間錨點 | 內建為主 | 引擎規則解析為 `start / end / grain`；進入查詢的 `time_range`，或派生指標的 `time_period` |

- 時間口徑不能存成固定條件：同一個「近 30 天」，支付金額按支付時間，訂單數可能按下單時間；只有指標知道自己的時間錨點。
- 維度值本身也是使用者會直接說的詞，例如「華東」，所以獨立成類。
- 限定條件帶業務口徑，例如「有效訂單」要過了退款觀察期，需要獨立的版本與審核。
- 分類規則（`classification`，例如客戶等級）的輸出是維度值，查詢時仍是維度值過濾，因此留在進階。

## 2. 目標與原則

**目標**：從零建立一個可查詢指標（例：按會員等級看支付金額）只需 **3–4 次選擇、1 次審核**；建立一個限定條件只需 1 次提交；檢索與詞典只包含使用者會說出口的詞。

**原則**

1. **後端模型不變**：M5 / M6 的表、校驗、版本、發布、證據、查詢編譯全部保留。簡化是在其上加「推導層」與「可見性」，不是砍掉元模型。
2. **推導結果是普通的元模型對象**：自動產生的屬性、關係、值映射與手建的完全相同，同樣進入快照、發布與 `explain_metric`。這樣執行層不需要分兩套邏輯。
3. **能從物理元數據得到的不問人**：類型、主鍵、可空、樣本值一律取自同步結果。
4. **有歧義才問，問題要具體**：例如有兩個時間欄位時，只問「支付金額按哪個時間統計：支付時間 / 下單時間」。
5. **推測必須有證據**：關係建議經 M6.3 的抽樣驗證後才能一鍵採用；不能驗證的數據源（OpenAPI）只給建議、需人工確認。
6. **專家路徑保留**：完整表單與 v2 清單繼續可用，收在「進階」。

## 3. 使用者模型

### 3.1 五類核心術語

| 類型 | 使用者填寫 | 系統推導 |
|------|-----------|---------|
| **業務對象**（entity） | 名稱、別名、選一張表 | 主鍵屬性；時間錨點；實體種類；與其他對象的關係建議 |
| **指標**（metric） | 名稱、別名、「欄位 + 聚合」或公式；可選限定條件 | 度量屬性；所屬對象；可加性；除零策略；時間錨點；可用維度 |
| **維度**（dimension） | 名稱、別名、選一個欄位 | 所屬對象；數據類型；可用操作；到指標主體的關聯路徑 |
| **維度值**（dim_value） | 從欄位取值清單中勾選，補名稱與別名 | `value_of` 關係；值映射；維度的枚舉值域 |
| **限定條件**（rule，`kind=filter`） | 名稱、別名、條件（維度 = 值，或欄位比較）；可選參數 | 作用對象；條件屬性；可達性；`execution_mode=compile_to_filter` |

管理端顯示名稱為「限定條件」，API 與存儲仍為 `rule`，不新增術語類型。

### 3.2 時間口徑（內建）

- 常用口徑（今天、昨天、近 N 天、本週 / 上週、本月 / 上月、本季、今年 / 去年、同比區間）由引擎規則內建，不需建立術語。
- 使用者只做兩件事：為內建口徑補別名（例如「最近一個月」），或建立自訂期間（財年、促銷季），在「進階」中以 `time_expr` 建立。
- 查詢時口徑套用到指標的時間錨點（見 4.3）；派生指標固定的時間週期仍以 `time_period` 引用。

### 3.3 進階類型（預設收合）

時間口徑（自訂期間）、其他規則（`constraint` 數據校驗、`classification` 決策表）、概念（concept）、層級（hierarchy）、分析模型（model）、屬性（attribute）。它們的功能不變，只是不出現在預設的「新建」選單中。

### 3.4 可見性

新增術語屬性 `visibility`：

| 值 | 含義 |
|----|------|
| `public` | 使用者詞彙：進入檢索、詞典、resolve；需要別名與審核 |
| `internal` | 計算管線：不進檢索與詞典，不要求別名；跟隨生成它的術語一起審核；在 `explain_metric`、實體模型、版本快照中照常出現 |

- 預設規則：五類核心術語、其他規則、時間口徑、概念為 `public`；系統生成的屬性（鍵、關聯鍵、度量欄位、時間錨點）為 `internal`。
- 手建 attribute 的預設：有別名，或 `spec.kind` 為 `dimension`／`time` 時為 `public`，其餘為 `internal`（S1 實作時調整，避免演示庫的維度屬性被隱藏）。
- 使用者可把 internal 屬性「提升」為 public，例如要支持「查訂單號 123」這類明細查詢；也可把手建屬性降為 internal。

## 4. 推導規則

物理推導在 `internal/app/infer.go` 與 `internal/domain/infer.go`。五類詞彙與 v3 清單共用 `internal/app/modeling*.go` 的展開邏輯。每條推導結果都帶 `source`（`metadata` / `heuristic` / `profile` / `user`）與 `confidence`，在預覽中顯示。

### 4.1 數據類型

| 物理類型（MySQL / StarRocks / Oracle） | 邏輯類型 |
|------|------|
| tinyint(1)、boolean、bool | boolean |
| tinyint、smallint、int、bigint、largeint；Oracle `NUMBER(p,0)` | integer |
| decimal、numeric、float、double；Oracle `NUMBER(p,s>0)`、`NUMBER` | decimal |
| char、varchar、string、text、clob、json | string |
| date | date |
| datetime、timestamp；Oracle `DATE`、`TIMESTAMP*` | datetime（Oracle DATE 含時間） |

無法識別時記為 `string` 並標 `confidence=low`，提交校驗給出 warning 而非錯誤。

### 4.2 主鍵

1. `dataset_field.props.primary_key=true` 的欄位（MySQL `COLUMN_KEY=PRI`、Oracle 約束）。
2. 沒有約束時（常見於數倉、StarRocks duplicate key 表），依名稱候選：`id`、`<表名去前綴>_id`、`<表名>_key`；再以抽樣檢查唯一性（`COUNT(*) = COUNT(DISTINCT col)`，沿用 M6.3 的方言統計與上限）。
3. 仍無法確定時，在建立業務對象的表單中要求使用者選一個欄位，這是唯一的必問項。

主鍵欄位生成 internal 屬性 `<entity>.<column>`，`kind=identifier`、`is_key=true`。

### 4.3 時間錨點與實體種類

- 表中只有一個 date / datetime 欄位：直接作為事件時間。
- 多個：依名稱排序推薦，例如 `pay_time`、`paid_at`、`order_time`、`created_at`、`biz_date`、`dt`、`ds`。在**第一次為該對象建立指標時**詢問，而不是在建立對象時，因為不同指標可能要不同錨點，答案寫入指標的 `time_attr`。
- 沒有時間欄位：`temporal_mode=static`、`entity_kind=master`。
- 有時間欄位且有數值欄位：`entity_kind=transaction`、`temporal_mode=event`。
- 表名或用途含 snapshot / inventory / balance 且有日期欄位：建議 `snapshot`，需使用者確認。

### 4.4 關係建議

在建立業務對象，或為維度選擇不在本表的欄位時觸發。

1. **候選產生**：對象 A 的表中欄位 `x`，與對象 B 的主鍵 `k` 數據類型相容，且名稱匹配下列之一：
   - `x` 等於 `<B 編碼>_<k>`，例如 `buyer_id` ↔ buyer.id；
   - `x` 等於 B 表名去前綴後加 `_id`，例如 `dim_customer` → `customer_id`；
   - `x == k` 且 `k ≠ id`；
   - 欄位註解中出現 B 的名稱或別名。
2. **驗證**：對每個候選執行 M6.3 的 `ProfileRelation`，得到實測基數、孤立鍵比例。結果寫入 `semantic_evidence`。
3. **呈現**：`many_to_one` 且孤立鍵比例低於門檻（預設 5%）標為「建議採用」；其餘標為「需確認」。OpenAPI 數據集只給名稱匹配結果。
4. **採用**：一鍵生成 `entity_relation`（關係名 `<x 去 _id>`，例如 `buyer`）、關聯鍵 internal 屬性，`verification_state=data_verified`。

不自動採用任何關係：基數錯誤會造成重複聚合，代價高於多點一下。

### 4.5 指標

輸入為 `{column, aggregation}` 或 `{formula}`，可選 `filters`（規則）與 `time_period`。

| 輸入 | 推導 |
|------|------|
| `sum / avg / min / max(表.欄位)` | 欄位所屬對象（該表是某對象的主表）；生成 internal 度量屬性（`kind=measure`）；原子指標 |
| `count(*)` 或 `count(表)` | 對主鍵屬性做 `count` |
| `count_distinct(表.欄位)` | 欄位為 identifier 時直接使用；生成 internal 屬性 |
| `last / first(表.欄位)` | `semi_additive`，不可加維度自動包含時間錨點 |
| 公式 `{支付金額} / {支付買家數}` | 複合指標，引用按名稱或編碼解析；含除法時 `zero_division=null` |
| 指標 + `time_period` / `filters` | 派生指標；`filters` 中的規則必須是 `compile_to_filter` |
| `comparison: yoy` | 比較指標，`output=ratio` 時 `zero_division=null` |

- 表不是任何對象的主表時，預覽中提示「先將 `dw.xxx` 建為業務對象」，並提供一鍵建立。
- **可用維度**不需要列：預設為「指標主體可沿 many_to_one 到達的全部 public 維度」，與 M5 的推導規則一致。使用者只在需要收窄時編輯。

### 4.6 維度

輸入為 `{column}`。

- 欄位所在表是某對象的主表：所屬對象即該對象。
- 不是：提示將該表建為對象，或選一條已存在的關係。
- `data_type` 依 4.1；date / datetime 欄位生成 `kind=time` 並預設 `time_grains=[day, week, month, quarter, year]`。
- `capabilities` 預設 filter / group / sort 全開；欄位類型為大文本時關閉 group。
- 到各指標主體的路徑：唯一時自動；多條時（M6.3 路徑歧義）在預覽中列出路徑，讓使用者選一條或「兩條都要，建兩個維度」，例如收貨區域與門店區域。

### 4.7 維度值

輸入為 `{dimension, from_column: true, top_n: 50}` 或明確列表。

- 取值清單使用 M6.6 `value-mappings:verify` 的高頻值抽樣；顯示每個值的出現次數。
- 勾選的值生成 dim_value：編碼取原值的安全化形式，名稱預設為原值，值映射 `eq [原值]`。
- 同時把維度的 `value_domain` 設為 `enumeration`。
- 多個原值對應一個業務值（`PAID`、`SHIPPED` → 已付款）：合併時生成 `in` 值映射。

### 4.8 限定條件

輸入為 `{name, aliases, conditions, parameters?}`。`conditions` 是 AND 關係的條件列表，每項是下列兩種之一；需要 OR / NOT 時改用進階表單編輯完整條件樹。

| 條件寫法 | 例子 | 推導 |
|---------|------|------|
| 維度 = 值 | `{dimension: 訂單狀態, values: [已付款, 已發貨]}` | 重用現有維度值；值在該維度下不存在時，按 4.7 從欄位取值生成並列入預覽 |
| 欄位比較 | `{column: v_order_detail.refund_days, op: ge, value: {param: refund_window_days}}` | 欄位對應的屬性不存在時生成 internal 屬性；`op` 與值按數據類型校驗 |

- **作用對象**：取全部條件屬性所屬對象中，能沿 many_to_one 到達其餘對象的那一個，通常是事實對象，例如訂單。不存在這樣的對象時，預覽列出無法到達的條件，要求拆分或先採用關係建議。
- **參數**：條件中引用的參數自動列入 `parameters`；類型取自比較欄位，預設值必填。
- **執行方式**：固定為 `compile_to_filter`，因此可直接作為派生指標的 `filters` 或查詢時的限定條件。
- **與指標搭配**：查詢或派生指標使用限定條件時，校驗其作用對象能從指標主體到達（沿用 M5 的修飾規則校驗）。

## 5. 接口

新增 `/modeling` 路由組。全部支援 `dry_run=true`，回傳將要建立或修改的完整對象清單、每項的推導來源，以及需要使用者回答的問題。

| 方法 | 路徑 | 說明 |
|------|------|------|
| POST | `/modeling/entities` | `{domain, name, aliases, dataset, key?}` → 對象 + 主鍵屬性 + 時間候選 + 關係建議 |
| GET | `/modeling/entities/{ref}/relation-suggestions` | 重新計算關係建議（含抽樣證據） |
| POST | `/modeling/relation-suggestions:accept` | 批量採用建議 |
| POST | `/modeling/metrics` | `{domain, name, aliases, column+aggregation \| formula, filters?, time_period?, time_attr?, comparison?}` |
| POST | `/modeling/dimensions` | `{domain, name, aliases, column, via?}` |
| POST | `/modeling/dimension-values` | `{dimension, values: [...] \| from_column, top_n?}` |
| POST | `/modeling/qualifiers` | `{domain, name, aliases, conditions, parameters?}` → 限定條件（rule，`kind=filter`） |
| PATCH | `/terms/{ref}` | 增加 `visibility` |

**回傳結構（dry-run 與正式相同）**

```json
{
  "applied": false,
  "change_set": "model-20261202-001",
  "objects": [
    {"action": "create", "term_type": "metric", "code": "pay_amount", "name": "支付金額", "visibility": "public"},
    {"action": "create", "term_type": "attribute", "code": "order.pay_amt", "visibility": "internal",
     "source": "metadata", "spec": {"kind": "measure", "data_type": "decimal"}},
    {"action": "reuse", "term_type": "entity", "code": "order"}
  ],
  "questions": [
    {"field": "time_attr", "prompt": "支付金額按哪個時間統計？",
     "options": [{"value": "order.pay_time", "label": "支付時間"}, {"value": "order.created_at", "label": "下單時間"}]}
  ],
  "issues": []
}
```

- `questions` 不為空時不寫入；前端把答案放回請求後重送。
- 正式建立時，所有對象放進**同一個變更集**（M6.7）。public 術語為主項，internal 對象掛在其下；審核者一次審批。
- 推導結果重複時重用：同一欄位只會有一個 internal 屬性，同一對實體與鍵只會有一條關係。

## 6. 存儲變更（遷移 0016）

```sql
ALTER TABLE term ADD COLUMN visibility VARCHAR(16) NOT NULL DEFAULT 'public',  -- public | internal
                 ADD COLUMN origin VARCHAR(16) NOT NULL DEFAULT 'manual',       -- manual | generated
                 ADD COLUMN generated_by BIGINT REFERENCES term(id) ON DELETE SET NULL;
ALTER TABLE change_set_item ADD COLUMN parent_term_id BIGINT REFERENCES term(id);
CREATE INDEX ix_term_visibility ON term(domain_id, visibility, term_type);

-- 既有數據：沒有已發布別名的 attribute 術語降為 internal（維度、指標等不受影響）
UPDATE term t SET visibility='internal'
 WHERE term_type='attribute'
   AND NOT EXISTS (SELECT 1 FROM alias_binding b WHERE b.term_id=t.id AND b.status='published');
```

- 遷移後重建詞典與檢索索引，移除 internal 術語的文件。
- 版本快照與發布清單加入 `visibility`；舊快照缺此欄時按上述規則推導，`release_term` 視圖同步調整。

## 7. 消費側調整

| 位置 | 變更 |
|------|------|
| `indexer`、`store/lexicon.go`、`release_term` | 只索引 `visibility='public'` |
| `/search`、`/resolve`、`/normalize` | 不返回 internal 術語；`spec` 摘要中的度量屬性以「表.欄位」呈現 |
| `explain_metric`、`get_entity_model`、`/metrics:query` | 不變，照常使用 internal 對象 |
| 完整性校驗 | internal 屬性不要求別名；public 術語無別名時給 warning |
| 審核 | internal 對象不能單獨提交或審批，必須隨主項的變更集；手動編輯 internal 對象會讓主項的審核失效 |
| MCP | 工具不變；`metamodel` 指南加一句「內部屬性只在解釋口徑中出現，不要以其名稱回答使用者」 |

## 8. 管理端

1. **新建選單**：業務對象 / 指標 / 維度 / 維度值 / 限定條件；「進階」子選單放其餘類型（自訂時間口徑、數據校驗與決策表規則、概念、層級、分析模型、屬性）。
2. **限定條件表單**：條件列表逐行選「維度 = 值」或「欄位 比較 值」，值可切換為參數；右側預覽顯示推導出的作用對象與生成的 SQL 片段。
3. **欄位選擇器**（共用元件）：數據源 → 數據集 → 欄位，顯示物理類型、是否主鍵、可空、樣本值；只列出同步過的數據集。
4. **表單**：每類最多四個必填項。右側「將會建立」面板即時呼叫 dry-run，列出 public 與 internal 對象、推導來源和待回答的問題。
5. **業務對象頁**：增加「關係建議」卡片，顯示實測基數與孤立鍵比例，可單筆或批量採用。
6. **維度值**：在維度詳情中「從欄位取值」，勾選、合併、命名後一次提交。
7. **術語列表**：預設篩選為五類核心術語；開關「顯示系統生成」。
8. **術語詳情**：
   - 「基本」：名稱、別名、描述、綁定欄位。
   - 「口徑」：推導結果的唯讀摘要，可點「修改」進入完整表單。
   - 「進階」：治理欄位（負責人、範圍、生效期、敏感等級等），預設收合。
9. **審核頁**：變更集按主項分組，internal 對象收合在主項下。

## 9. 簡化清單（v3）

在 v2 之外支援精簡格式。導入時展開為 v2 結構，再走現有的 `metamodel:import`；dry-run 同時回傳展開結果，便於核對。

```yaml
version: 3
domain: ecommerce
objects:
  - {name: 訂單, code: order, table: demo_dw:dw.v_order_detail, time: pay_time}
  - {name: 買家, code: buyer, table: demo_dw:dw.dim_customer}
relations: auto                 # 採用全部「建議採用」的關係；也可列出 [order.buyer_id -> buyer]
metrics:
  - {name: 支付金額, code: pay_amount, aliases: [GMV, 成交額], sum: v_order_detail.pay_amt}
  - {name: 支付買家數, code: pay_buyers, count_distinct: v_order_detail.buyer_id}
  - {name: 客單價, code: avg_order_value, formula: "{pay_amount} / {pay_buyers}"}
  - {name: 近30天支付金額, code: pay_amount_30d, base: pay_amount, period: last_30_days, filters: [paid_order]}
dimensions:
  - {name: 會員等級, code: buyer_level, column: dim_customer.level, values: auto}
  - {name: 訂單狀態, code: order_status, column: v_order_detail.status, values: auto}
qualifiers:
  - name: 已支付訂單
    code: paid_order
    conditions: [{dimension: order_status, values: [PAID, SHIPPED, DONE]}]
  - name: 有效訂單
    code: valid_order
    parameters: [{code: refund_window_days, default: 7}]
    conditions: [{column: v_order_detail.refund_days, op: ge, value: {param: refund_window_days}}]
```

內建時間口徑（如 `last_30_days`）在清單中直接以編碼引用，不需宣告；自訂期間仍寫在 v2 的 `time_expressions` 段。

`relations: auto` 在無法抽樣驗證時失敗，並列出需要明確指定的關係。這樣清單在不同環境導入的結果一致。

## 10. 實施步驟

| 步驟 | 內容 | 驗收 |
|------|------|------|
| S1 可見性 | 遷移 0016；indexer、詞典、`release_term`、search / resolve 過濾；快照與清單帶 `visibility`；遷移後重建索引 | 契約測試：internal 屬性不在搜尋與 resolve 結果中，但在 `explain_metric` 中；舊發布讀取正常 |
| S2 推導核心 | `domain/infer.go`：類型映射、主鍵候選、時間候選、關係名稱匹配；`app/infer.go`：結合抽樣驗證 | Go 單元測試覆蓋三種方言的類型映射與各條名稱規則；對演示庫推導出的關係與現有清單一致 |
| S3 建模接口 | `/modeling/*` 六個接口、dry-run、questions、重用判斷、變更集組裝 | 契約測試：從空庫只用建模接口建出「按會員等級看支付金額」，共 4 次請求、1 次審批，且 `/metrics:query` 結果與手建模型相同；以 `/modeling/qualifiers` 建立「有效訂單」，作用對象推導為訂單，帶參數查詢結果與手建規則相同 |
| S4 v3 清單 | 展開器 + 導入；dry-run 返回展開結果 | 將演示清單改寫為 v3，展開並發布後與現有 `ecommerce@demo-v2` 做發布差異比對，除生成對象的編碼外沒有差異 |
| S5 管理端 | 欄位選擇器、五類表單與預覽、關係建議、取值勾選、列表與詳情分層、審核分組 | 手動走通：新建對象 → 採用關係 → 建指標（回答時間問題）→ 建維度 → 勾選維度值 → 建限定條件 → 一次審批 → 以「近 30 天 + 有效訂單 + 華東」試查詢 |
| S6 文檔與演示 | 更新 02 / 05 / 10 / 11；`make seed` 改用 v3 清單；MCP 指南 | 演示清單行數降至約 60 行（現 163 + 98） |

S1 與 S2 互不依賴，可並行；S3 依賴兩者；S4、S5 依賴 S3。

## 11. 相容性

- v2 清單、完整術語表單、全部 M5 / M6 接口不變。
- 已存在的 public 術語行為不變；只有無別名的 attribute 術語降為 internal，遷移前可用 `SELECT` 預覽受影響清單，遷移說明附查詢語句。
- 外部調用方若依賴「搜尋能找到 attribute 術語」，可把該術語提升為 public。

## 12. 風險

| 風險 | 應對 |
|------|------|
| 名稱匹配產生錯誤關係 | 只建議不自動採用；有抽樣證據才標為建議採用；v3 的 `relations: auto` 無證據即失敗 |
| 數倉表沒有主鍵約束 | 名稱候選 + 唯一性抽樣；仍不確定時要求選擇（唯一必問項） |
| 大表抽樣成本 | 沿用 M6.3 / M6.6 的行數上限、超時與只讀事務；結果寫入證據，有效期內不重複抽樣 |
| 推導覆蓋手動修改 | 推導只在建立時執行；已存在對象一律重用，不覆寫使用者改過的欄位（`origin=manual` 或已被編輯者不動） |
| internal 對象被單獨改動而繞過審核 | 編輯 internal 對象使所屬變更集的審核失效，並要求隨主項重新提交 |

## 13. 實作紀錄

### S1 可見性

- 遷移 `0016_term_visibility.sql`：`term.visibility`／`origin`／`generated_by`、`change_set_item.parent_term_id`、索引 `ix_term_visibility`。
- 存量降級規則比 §6 的草案更窄：只有**沒有已發布別名、且 `attribute_def.kind` 不是 `dimension`／`time`** 的 attribute 降為 internal。降級的術語寫入 outbox 重建事件，並刪除其 `release_search_doc`。
- `release_term` 視圖增加 `visibility`：快照帶此欄時直接使用，舊快照按同一規則（`spec.kind` 與 `aliases` 長度）推導。
- 過濾點：indexer 重建、`LexiconSnapshot`／`ReleaseLexicon`、`IndexRelease`、檢索 `predicates`。實體模型、版本快照、`explain_metric` 照常包含 internal 術語。
- 接口：`POST/PATCH /terms` 接受 `visibility`；`GET /terms?visibility=` 過濾；`TermOut` 增加 `visibility`、`origin`、`generated_by`。`origin`、`generated_by` 不進版本快照，只能由建模接口寫入。
- 已發布術語改 `visibility` 與其他欄位一樣走待審修訂，審批後才影響檢索；舊發布保持原值。
- PATCH 改變術語類型離開 attribute，或把 `spec.kind` 改為 `dimension`／`time` 且未明確送出 `visibility` 時，自動提升為 public。

### S2 推導核心

- `internal/domain/infer.go`（純函數，附單元測試）：`LogicalTypeFor`（MySQL／StarRocks／Oracle／OpenAPI）、`TableStem`、`KeyCandidates`、`TimeCandidates`、`GuessEntityShape`、`RelationCandidates`、`RelationName`、`ValueCode`。
- `internal/app/infer.go`：結合來源連接器抽樣。主鍵候選只來自命名規則時，以自連接檢查唯一性；關係建議以正向最大匹配數 ≤ 1、至少一筆匹配、孤兒率 ≤ 5% 判為 `recommended`，否則 `needs_review`；無法抽樣（OpenAPI、跨數據源、未綁定）為 `unverified`。
- 先提供兩個只讀端點（writer，`profile` 預設 `true`，`profile=false` 跳過抽樣）：
  - `GET /modeling/datasets/{ref}/inference`：欄位邏輯類型、主鍵候選、時間候選、實體形態；沒有高信心主鍵時回傳 `key` 問題。時間候選只列出不提問，留給建指標時的 `time_attr` 問題。
  - `GET /modeling/entities/{ref}/relation-suggestions`：雙向建議，已存在的關係標記 `existing_relation`。只讀，不建立關係、不寫證據；證據在 S3 的採用接口（`relation-suggestions:accept`）寫入。
- 契約測試 `tests/contract/test_simplified_modeling.py` 在 MySQL、Oracle、StarRocks 三種倉庫下通過。`test_model_consumers.py` 的度量屬性 `amt` 需要被搜尋到，因此在清單中明確標為 `public`。

### S3 建模、證據與一次審核

- 六個 POST 共用推導和事務。連續建立業務對象、指標、維度時，系統以作者與業務域選擇開放批次。也可將前一次回傳的 `change_set` 傳給下一次請求。預演與待回答的問題都會回滾。
- 「訂單、會員、支付金額、會員等級」可用四次正式寫入完成。第三次送出指標時附選定的 `time_attr`，第四次在維度請求的 `suggestions` 帶入已核對的關係。限定條件、維度值可接著加入同一批次。生成項的 `parent_term_id` 可供審核頁分組。
- 生成的分析模型把公開維度的可達路徑和操作權限寫入發布快照。不同路徑可用 `via` 選擇，或在 `routes` 分別指定 `{name, code?, via}`，為不同含義建立獨立維度。進階表單明確維護的分析模型或指標維度保留人工設定。
- 預覽在同一次來源同步下可重用五分鐘內的關係統計。採用時重新取證。已發布實體的關係與證據一併進入待審修訂，原發布仍可重現。公開 `rule` 的 `compile_to_filter` 及公開維度值可在 `metrics:query` 與 MCP `query_metric` 直接指定。

### S4 清單與發布比對

- `POST /metamodel:import` 接受 JSON 或 YAML 的 `version: 3`。處理順序是預留術語引用、建立對象與欄位、採用關係、建立維度值與限定條件、展開指標、校驗整批。公式可前向引用同一清單的指標。
- `dry_run=true` 會回傳可重送的 v2 `expanded` 清單。它使用術語編碼與數據集引用，並列出 `bindings`。正式匯入需要回答的問題時回傳 422。手動表單可用 `from_column: true` 勾選樣本，清單中的 `values: auto` 明確選用該次抽樣值。
- 既有具名業務欄位可寫在 `objects[].fields` 中，將原欄位編碼、單位、角色與綁定放在一起。舊角色路徑、有意保留的錯誤基數反例、層級及決策表使用完整段落。
- 在隔離電商庫用 v3 產生 `demo-v2`，再套用原 v2 清單並建立對照發布。`releases/{tag}/diff` 的新增、移除、變更與關係變更都是零。原映射清單 38 筆均相同。

### S5 管理端與查詢

- 術語頁提供五個簡化入口及進階完整表單。欄位選擇器使用同步過的目錄，`GET /modeling/datasets/{ref}/samples?column=` 提供樣本。預覽會列出推導來源、待確認項與限定條件的 SQL 比較式。缺少主表對象時，可以在目前表單內建立並返回。
- 對象詳情可勾選實測關係。維度詳情可取得頻次、勾選或合併原值。審核頁依主項收合內部項目。語義調試的「指標試查詢」可在指定發布上組合分組、近 30 天、限定條件、參數與維度值。
- 人工修訂已發布的生成欄位會連同主項加入審核。詳情頁可直接開啟所屬批次。若主項已送審，新增子項修訂會撤銷原送審摘要。
- Chromium 驗收走通五類表單和一次批次核准。使用驗收資料查「近 30 天＋有效訂單＋華東」，得到華東 12。將退款觀察期從 7 天改為 99 天後沒有符合的分組。修改現行指標名稱後仍能用發布時的名稱試查詢，390px 寬度下也可操作。

### S6 演示與使用說明

- `scripts/demo/metamodel-v3.yaml` 用 68 行表示電商演示模型及其欄位綁定。`make seed` 保留歷史 `demo-v1` 並使用 v3 建立 `demo-v2`。再次執行會沿用已發布的定義。
- 領域模型、REST／MCP 接口、控制台、元模型及 MCP 的 `metamodel` 指南均已更新。跨數倉契約測試位於 `tests/contract/test_simplified_modeling.py`。
- 在各自的隔離數倉執行完整契約套件，MySQL、StarRocks、Oracle 各通過 38 項。Go 靜態檢查與單元測試、26 項 Python 引擎測試、前端型別檢查及建置均通過。
- 2026-12-02 複核：重跑 `make go-check`、`make lint`、`make web-check` 及三種數倉的完整契約套件，結果同上。複核時修正兩處：事件或快照對象找不到時間欄位時，改為提示以 `time` 指定錨點或改為 `static`（原先回報空欄位名）；本文件由 `13-` 改編號為 `14-`，避免與 [13 · 分析執行層](13-analysis-execution.md) 重號。
