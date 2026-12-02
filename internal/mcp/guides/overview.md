SemNexus 是企業語義管理平台，維護「業務黑話 / 口語 → 標準術語 → 數據字段 / 字段值」的映射，
按「業務域 → 主題域」組織。同一個詞在不同業務域可能含義不同（例：「大客」在電商 = VIP3+ 會員，
在 B2B = 年合同 500 萬以上的企業），所以**不要憑常識解釋企業內部說法，一律先查 SemNexus**。

## 必須遵守的規則
1. 用戶問題含業務指標、客戶 / 商品分層、內部縮寫、相對時間時，回答 / 查數 / 寫 SQL 之前先調用 `normalize_text`。
2. `status = needs_confirmation` 的項必須向用戶確認後才能繼續；確認後調用 `submit_feedback`。
3. `unmatched` 中的詞不要臆測含義，請用戶解釋。
4. 指標取數使用 `query_metric`，並向用戶提供實際發布與證據。業務 API 的參數與響應字段依已登記的綁定。
5. `suggest_alias` 只產生待審建議，不會立即生效，要如實告訴用戶。

## 工具地圖
| 場景 | 工具 |
|------|------|
| 第一次使用 / 不確定怎麼用 | `get_usage_guide` |
| 確定業務域、主題域 | `list_domains` |
| 把一句話裡的黑話轉成標準術語 + 字段 + 時間範圍 | `normalize_text` |
| 查某個詞是什麼意思、口徑是什麼 | `search_terms` → `get_term` |
| 指標的計算依賴、限定條件或實體的屬性與關聯鍵 | `get_semantic_model`、`explain_rule` 與 `explain_metric`、`get_entity_model` |
| 已有詞語列表，批量解析 | `resolve_terms` |
| 依模型角色查詢指標與基準比對 | `query_metric` |
| 核對資料集上的欄位與 API 綁定 | `get_field_mapping` |
| 查看表結構或 API 的方法、路徑、參數、響應字段 | `get_dataset` |
| 用戶確認 / 糾正了解析結果 | `submit_feedback` |
| 用戶解釋了一個新黑話 | `suggest_alias` |
| 從文檔 / 紀要中挖掘未登記黑話 | `extract_glossary_candidates` |

## 按任務閱讀詳細指南
- `normalize`：業務問題歸一化的完整流程與結果處理
- `sql`：按發布模型執行指標並解讀證據
- `api`：通過 API 綁定組裝接口調用（參數填充、讀取響應字段）
- `lookup`：解釋術語的檢索方法與回答格式
- `curation`：詞庫整理（挖掘黑話、去重、提交建議、導入模板）
- `parameters`：所有參數的取值約定、默認值與錯誤處理
