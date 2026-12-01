從 `search_terms` 或 `normalize_text` 取得術語 id。查歷史報表時，將同一個 `release`（例如 `ecommerce@demo-v1`）傳給後續的術語、指標、模型與綁定查詢。

- `explain_metric` 返回根指標與按 id 去重的依賴節點。原子指標讀取度量與聚合，派生指標沿 base 讀取基礎指標、修飾規則與時間週期，複合指標依公式中的引用查找運算元。規則節點包含條件樹，屬性與取值節點帶有字段綁定或值映射。
- 檢索結果的 `spec.dimensions` 是可用的分組維度。派生指標繼承基礎指標的維度，複合指標預設取各運算元可用維度的交集。用 `get_term` 讀完整 spec。
- 用 `get_entity_model` 讀取粒度、主鍵、屬性、關聯基數與 join_keys。舊發布回傳 `relations_recorded=false` 時，表示當時未記錄關聯鍵。
- `modeled=false` 表示尚未登記結構化口徑。回答時可引用已發布的定義與綁定，計算細節需由術語負責人補齊。
