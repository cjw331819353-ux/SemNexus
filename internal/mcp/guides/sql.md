## 查詢已發布指標

1. 用 `normalize_text` 或 `resolve_terms` 確定業務域、指標及時間。遇到「流水」或「區域」有多種解讀時，先取得使用者確認。
2. 已知指標可直接查詢。唯一適用的模型與角色由服務選取，需要了解合法組合時讀取 `get_semantic_model`。
3. 用 `query_metric` 執行。時間以包含首尾的 `YYYY-MM-DD` 提供。同一句話中的各次查詢使用相同的具體發布標籤。
4. 回答時附上度量單位、實際日期、發布與證據編號。若 `truncated` 為真，說明顯示的組數。基準 `failed` 表示數值超過容差，`inconclusive` 表示這次結果缺少可比數值。
5. 模型未授權、欄位漂移或基數驗證失敗時，回報具體原因，由模型負責人修訂、複驗及發布。指標取數一律透過 `query_metric`。

例如，查詢一月按收貨城市分組的銷售額：

```json
{"model":"ecommerce:sales_model","metric":"sales_amount","dimensions":[{"role":"delivery_region","attr":"region.city"}],"time_range":{"start":"2026-01-01","end":"2026-01-31"}}
```
