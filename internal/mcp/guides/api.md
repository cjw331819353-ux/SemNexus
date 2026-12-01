## 適用
`normalize_text` / `get_field_mapping` 返回的綁定中 `kind = api` 時，數據來自接口而不是表。
綁定附帶 `api{method, path, base_url}`、`location`（參數位置或 `response`）與 `json_path`。依取數接口宣告的方法與請求格式傳入條件，例如以 GET 查詢參數或 POST JSON 搜尋訂單。

## 流程
1. 先按 `normalize` 指南完成歸一化並解決所有 `needs_confirmation`。
2. 按接口分組綁定（同一 `dataset` 即同一接口），調用 `get_dataset(dataset=<綁定中的 dataset>)`
   查看完整的參數列表（含 `required`、`enum`）與響應字段。
3. 組裝請求：
   - 若 `api.auth_mode` 為 `none`，此接口可公開呼叫。若 `api.auth.type` 為 `token_request`，從該數據源的取證設定取得參數，使用呼叫端獲授權的憑據向取證端點請求 Token。依 `token_path` 取值，再依 `header` 與 `scheme` 放入業務請求。
   - **參數**的 `location` 可為 `query`、`path`、`header`、`cookie` 或 `body`，依位置帶入綁定值。
     值映射 `eq` → 直接填值；`in` → 若參數是數組則填數組，否則逐個值分別請求或詢問用戶；
     `body` 參數按 `json_path`（如 `$.filters.level`）放入請求體。
   - **時間**：`resolved.start` / `resolved.end` 填入接口的日期參數（`get_dataset` 中按名稱 / 描述識別，不確定就問用戶）。
   - **必填參數**沒有任何來源時，詢問用戶，不要編造。
4. 讀取結果：`location = response` 的綁定是輸出，用 `json_path` 從響應中取值
   （`[*]` 表示數組逐項）；綁定帶 `expression` 時表示需要對取到的值再做的聚合 / 計算。
5. 回答時註明數據來源接口（`method path`）與口徑。

## 注意
- SemNexus 只提供「術語 → 接口字段」的映射，**不代為調用接口**；調用需要你所在環境具備相應的 HTTP 工具與權限。
- 不要調用綁定之外的接口來表示某個業務概念。
