## 流程
1. **確定業務域**
   - 用戶說明了就用；否則調用 `list_domains`，根據問題推斷；推斷不出就問用戶。
   - 若服務端配置了默認業務域，可以不傳 `domain`。
2. **調用** `normalize_text(text=<用戶原話>, domain=<業務域 code>)`
   - `text` 原樣傳入，不要改寫、翻譯或拆句（繁簡、全半角由服務端處理）。
   - 已知要查哪個數據集時傳 `dataset="schema.table"`，只返回該表上的綁定。
3. **按每個 entity 的 `status` 處理**
   - `accepted`：直接採用 `term`、`field_bindings`、`value_mappings`、`resolved`（時間範圍）。
   - `needs_confirmation`：列出 `term` 與 `alternatives`（名稱 + 一句話定義）請用戶選。
     **確認前不要繼續查數**。用戶選定後調用
     `submit_feedback(query_id, accepted=<是否就是 term>, entity_index=<index>, correct_term_id=<選中的 id>)`。
4. **處理 `unmatched`**：告訴用戶這些詞不在詞庫中並請其解釋；可用 `search_terms` 找相近術語供參考。
   用戶給出明確含義且能對應已有術語時，調用 `suggest_alias(alias, term_id, reason=<用戶原話>)`。
5. **表述**：後續使用標準術語名，首次出現時註明原話，如「成交總額（你說的 GMV）」。

## 返回結構（默認精簡；`verbose=true` 返回完整結構）
- `query_id`：本次請求 id，反饋時要用
- `normalized_text`：把識別出的片段替換成標準名稱後的句子
- `entities[]`：`index`、`text`（原文片段）、`status`、`confidence`、`term{id,code,name,type,domain}`、
  `resolved{start,end,grain}`（僅時間）、`field_bindings[]`、`value_mappings[]`、`alternatives[]`（僅待確認項）
  - 綁定中的 `kind` 區分目標：`table` / `view` 是表字段，`api` 是接口字段（另帶 `location`、`json_path`、`api{method,path,base_url}`）
- `needs_confirmation`：待確認 entity 的 index 列表
- `unmatched`：未識別片段

## 示例
用戶：「上個月大客的 GMV 掉了多少？」
→ `normalize_text(text="上個月大客的 GMV 掉了多少？", domain="ecommerce")`
→ 上個月 = 2026-11-01~2026-11-30；大客 = 高價值客戶（`dim_customer.customer_level IN ('VIP3','VIP4')`）；
  GMV = 成交總額（`SUM(dws_trade_d.gmv_amt)`，過濾 `order_status <> 'CANCEL'`）；掉了多少 = 環比變化
→ 全部 accepted，若要查數：分析指標依 `sql` 指南使用 `query_metric`，是 API 字段看 `api` 指南。
