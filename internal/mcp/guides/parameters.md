## 通用參數
| 參數 | 格式 | 來源 / 說明 |
|------|------|------------|
| `release` | `domain@tag`，例如 `ecommerce@demo-v1` | 查同一份歷史報表時，將它傳給每次術語、指標、實體及綁定查詢 |
| `domain` | 業務域 code，小寫，如 `ecommerce` | `list_domains` 返回的 `code`；指定發布時可用來進一步限域。未指定發布時，預設採部署配置的業務域或全域 |
| `subject` | 主題域 path，如 `ecommerce.trade` | `list_domains` 返回的 `subjects[].path`；匹配整棵子樹 |
| `dataset` | `source:schema.table`（推薦）、`schema.table`、`table`；API 為 `source:operationId` | 直接使用綁定返回的 `dataset` 值；不唯一時會報錯並列出候選 |
| `term_type` | `metric` 指標 / `dimension` 維度 / `attribute` 實體屬性 / `dim_value` 維度取值 / `entity` 實體 / `rule` 業務規則 / `time_expr` 時間 / `concept` 概念 | |
| `text` / `query` | 用戶原話 | 原樣傳入，不要改寫；繁體、全角、大小寫由服務端統一 |
| `query_id` | UUID 字符串 | `normalize_text` / `search_terms` / `resolve_terms` 返回 |
| `entity_index` | 整數 | `normalize_text` 返回的 `entities[].index` |
| `term_id` / `correct_term_id` | 整數 | 返回結果中的 `term.id` / `alternatives[].id` |

## 置信度與得分
- `confidence ≥ 0.85` 且與次優候選差距 ≥ 0.15 時服務端標記為 `accepted`，否則為 `needs_confirmation`。
- `search_terms` 返回 `degraded=true` 時，結果只涵蓋字面及全文匹配。依 `hint` 用已知術語或別名查找，待引擎恢復後再確認語義相似的候選。
- `search_terms` 的 `score` ∈ [0,1]，是混合檢索的相對分數；< 0.5 視為弱相關。
- 時間表達式（`term.id` 為空、`code` 以 `time.` 開頭）是規則識別的，置信度固定 0.99。

## 錯誤處理
| 錯誤 | 含義 | 怎麼做 |
|------|------|--------|
| 401 | API Key 缺失或無效 | 告訴用戶檢查 MCP 配置中的 `SEMNEXUS_API_KEY` |
| 403 | 權限不足 | 該操作需要更高權限，告訴用戶 |
| 404 業務域 / 主題域 / 數據集不存在 | 參數取值錯誤 | 先調用 `list_domains` 取正確的 code / path，再重試 |
| 409 已有相同的待審建議 | 重複提交 | 告訴用戶已在審核隊列中 |
| 422 | 參數格式錯誤 | 按本指南修正參數後重試 |
| 無法連接 | SemNexus 服務不可用 | 告訴用戶，不要退回到憑常識回答業務口徑 |
