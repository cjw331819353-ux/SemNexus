從 `search_terms` 或 `normalize_text` 取得術語 id。查歷史報表時，將同一個 `release`（例如 `ecommerce@demo-v1`）傳給後續的術語、指標、模型與綁定查詢。

- 命中模型內指標時，依 `resolve_terms` 的 `models` 用 `get_semantic_model` 查看角色及矩陣。同一區域有收貨與門店兩種角色時，先確認使用者所指的區域，依允許的指標、維度與操作查詢。
- 分類或客戶分級先用 `explain_rule` 取得決策表，依行順序、命中策略和預設輸出解釋門檻。需調整門檻時，將規則已宣告的參數放入 `parameters`，回應的 `parameter_values` 是此次解釋採用的值。
- `explain_metric` 返回根指標與按 id 去重的依賴節點。原子指標讀取度量與聚合，派生指標沿 base 讀取基礎指標、修飾規則與時間週期，複合指標依公式中的引用查找運算元。規則節點包含條件樹，屬性與取值節點帶有字段綁定或值映射。
- 檢索結果的 `spec.dimensions` 是可用的分組維度。派生指標繼承基礎指標的維度，複合指標預設取各運算元可用維度的交集。用 `get_term` 讀完整 spec。
- 讀取 `temporal_mode` 決定使用事件、快照或業務有效期屬性。屬性可宣告 `value_domain` 和 `capabilities`。`restricted` 屬性的物理綁定僅對 reviewer 及以上可見。
- 維度或規則屬性的 `via` 按從事實實體出發的順序列出關係。相同目的實體有多個路徑時須明確選擇。`rejected` 關係的抽樣證據已發現基數反例。
- 用 `get_entity_model` 讀取粒度、主鍵、屬性、關聯基數與 join_keys。舊發布回傳 `relations_recorded=false` 時，表示當時未記錄關聯鍵。
- `modeled=false` 表示尚未登記結構化口徑。回答時可引用已發布的定義與綁定，計算細節需由術語負責人補齊。

- 回答使用者時使用業務名稱；內部鍵、度量屬性及生成的分析模型用於解釋口徑。需要說明數據出處時，可從指標摘要的 `measure_columns` 讀取有權查看的表與欄位。
- 將「近 30 天」解析為指標時間錨點上的 `time_range`，將「有效訂單」等限定條件填入 `query_metric.qualifiers`，將「華東」等已發布維度值填入 `dimension_values`。規則參數放在 `parameters[規則編碼]`。
