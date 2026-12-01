## 前置
先按 `normalize` 指南完成歸一化，並解決所有 `needs_confirmation`。**有未確認歧義時不允許寫 SQL。**

時間條件使用 `explain_metric` 的 `effective_time_attr`。期初、期末按錨點取值，依 `non_additive_dimensions` 避免跨期累加。按 `null_policy`、`zero_division` 與 `comparison` 解讀公式與週期比較。

## 流程
1. 收集所有 accepted entity 的 `term.id`。只使用 `kind` 為 `table` / `view` 的綁定；`kind = api` 的按 `api` 指南處理。
   對帶有結構化定義的指標，先調用 `explain_metric`。派生指標的限定條件必須來自返回的規則與時間週期；缺少綁定時請用戶補充。
2. 用戶指定了數據集，或綁定分布在多張表時，調用 `get_field_mapping(term_ids=[...], dataset="source:schema.table")`。
   需要表的其他列（關聯鍵、分區字段）時調用 `get_dataset(dataset="source:schema.table")` 查看表結構。
3. 組裝 SQL：
   - 指標（`role = metric`）：SELECT 中使用綁定的 `expression`；綁定帶 `filter` 時**必須**加入 WHERE。
   - 維度（`role = dimension`）：GROUP BY 該字段。
   - 值映射 → WHERE：`eq` → `=`，`ne` → `<>`，`in` → `IN (...)`，`not_in` → `NOT IN (...)`，
     `between` → `BETWEEN v0 AND v1`，`like` → `LIKE`。
   - 時間：`resolved.start` / `resolved.end` 作用在日期分區字段上（見下方約定）。
   - 環比 / 同比（`mom_change` / `yoy_change`）：分別計算本期與對比期；對比期按 `resolved.grain` 向前平移
     一個周期（環比）或一年（同比）。
4. SQL 頂部用註釋寫明口徑：
   ```sql
   -- 成交总额(GMV) = SUM(gmv_amt)，过滤 order_status <> 'CANCEL'
   -- 高价值客户(大客) = customer_level IN ('VIP3','VIP4')
   -- 时间：2026-11-01 ~ 2026-11-30
   ```

## SQL 約定
- 日期分區字段統一為 `dt`（`YYYY-MM-DD` 字符串）；不確定時問用戶。
- 事實表與客戶維表通過 `customer_id` 關聯。
- 變化率 = (本期 - 對比期) / NULLIF(對比期, 0)。

## 禁止
- 用綁定之外的字段表示某個業務概念；某概念沒有綁定時告訴用戶「該術語尚未綁定數據字段」。
- 省略綁定上的 `filter`。
