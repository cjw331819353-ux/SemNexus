# 13 · 分析語義執行層

QuerySpec 以指標為入口，可指定發布、分析模型、角色維度、篩選與日期範圍。REST 和 MCP 共用執行入口與分析契約。

## 發布與查詢契約

`POST /api/v1/metrics:query` 接受以下請求。省略發布時，使用模型所屬業務域的啟用版本。服務在查詢開始時解析一次，回應記錄具體標籤、內容摘要、資產版本及資料來源。

```json
{
  "model": "ecommerce:sales_model",
  "metric": "sales_amount",
  "release": "ecommerce@demo-v2",
  "dimensions": [{"role": "delivery_region", "attr": "region.city"}],
  "time_range": {"start": "2026-01-01", "end": "2026-01-31"},
  "filters": [],
  "limit": 100
}
```

只提供 `{"metric":"ecommerce:sales_amount"}` 時，服務從啟用發布選出唯一收錄該指標的分析模型。指定 `release` 時只查該快照。每項操作只有一種合法角色時也可省略 `role`。如果同一城市同時可依收貨地或門店分組，服務會列出選項，交由呼叫者指定業務口徑。維度、篩選及顯式排序分別核對模型矩陣的 `group`、`filter`、`sort` 能力。日期範圍包含首尾兩個業務日，SQL 以起日（含）和次於迄日的午夜（不含）為界。相對週期以查詢迄日為基準。可同時指定最多 8 個角色維度及 32 個篩選。`filters` 以 AND 連接，支援 `eq`、`ne`、`lt`、`le`、`gt`、`ge`、`in`、`not_in`、`between`、`like`、`is_null`、`not_null`。值必須符合發布時的屬性型別。規則參數用 `parameters` 依規則代碼分組。

## 編譯與執行

Go 從凍結快照讀取指標 AST、規則、實體鍵、角色路徑及欄位綁定。物理目錄用於查驗資料集與欄位仍可用。動態值由驅動綁定。查詢在同一 SQL 來源的限時唯讀交易中完成關係鍵核對與聚合。跨來源資料需先建成同一來源中的已建模資料集。

原子度量依本身粒度聚合。橋接分組依事實鍵與目的組別去重。期初、期末在每組按錨點排名並加總同一時點的記錄。派生指標套用已發布規則，複合指標按 AST 計算，對比指標分別聚合本期及偏移期間。預設讀取 100 組，最多 500 組，多讀一組以回報截斷。列數限制在聚合後生效。

同比、環比等對比按模型指定的日曆偏移重算基礎指標。完整月份對應至比較月的最後一日，包含閏日。`value` 回傳比較期值，`diff` 計算本期減比較期，`ratio` 以比較期值計算增減率。遇到零分母或空值時套用發布時的策略。半可加指標須按不可加維度分組或固定單一值，期初與期末已由時間錨點選定快照。

沿用 Go 連接器可直接編譯三種方言。採用 Cube 會再引入模型轉譯、部署與發布同步，本期所需的依賴鎖與模型矩陣已在 SemNexus 存在。期初及期末採用三種引擎均支援的視窗排名。[MySQL 視窗函數](https://dev.mysql.com/doc/refman/8.4/en/window-function-descriptions.html) · [StarRocks 視窗函數](https://docs.starrocks.io/docs/sql-reference/sql-functions/Window_function) · [Oracle SQL 語法](https://docs.oracle.com/en/database/oracle/oracle-database/19/sqlrf/SELECT.html)

## 基準與證據

`metric_baseline` 是獨立登記的期望值與絕對容差。執行時依指標版本及查詢範圍匹配，按 `|實測值 − 期望值| ≤ 容差` 判定。目標群組缺失、落在截斷範圍外或取不到數值時，證據標記為 `inconclusive` 並列出原因。執行紀錄與比對結果採追加寫入，保留原基準。

writer 可向 `POST /api/v1/metrics/ecommerce:sales_amount/baselines` 登記人工核對的期望值。以下例子固定電商示例的版本與月份。

```json
{
  "scope": {"model": "ecommerce:sales_model", "release": "ecommerce@demo-v2", "period": "2026-01"},
  "expected": 290,
  "tolerance": 0
}
```

查詢的模型、固定發布、期間、篩選、規則參數與登記範圍一致時，自動產生 `metric_baseline_check`。分組基準另登記有序的 `dimensions` 與對應的 `group` 值。早期僅登記 `period` 的基準依指標版本與月份匹配。reader 可用 `POST /api/v1/metrics/{ref}/baselines/{id}:verify` 直接重算已登記的群組。此操作沿用基準條件，可補足早期基準缺少的模型與發布。

查詢回傳 `query_id` 與 `metric_query` 證據，證據保存來源、方言、SQL 摘要、發布內容摘要、資產版本及使用的綁定與關係。每筆比對列出獨立基準 ID、執行證據 ID、實測值、期望值、容差及狀態。

## MCP

`query_metric` 接受相同的 QuerySpec。已知指標可直接查詢，需要了解角色與操作時可用 `get_semantic_model`。回應提供各組維度值、指標值、計算口徑、固定發布與證據編號。Python SDK 的 `SemNexusClient.query_metric` 也使用相同的 REST 契約。

## 重現驗收

在本機啟動後執行 `make seed`。以電商銷售模型查詢 2026 年 1 月，`sales_amount` 的總額為 290。依 `delivery_region` 的 `region.city` 分組得到杭州 190、蘇州 100，依 `store_region` 分組則為杭州 290。利潤為 140，`profit_rate` 為 0.482759。

```sh
make go-check
make contract
make contract CONTRACT_WAREHOUSE=starrocks
make contract CONTRACT_WAREHOUSE=oracle
```

三個契約環境各自建表、匯入已知數值，經真實網關建立與發布模型。測試涵蓋聚合與期間偏移、角色與路徑、橋接去重、固定版本及回復、相符與缺失基準，以及十進位容差。MCP 工具另有 stdio 用法與自動測試。[跨資料庫契約測試](../tests/contract/test_metric_execution.py) · [MCP 查詢測試](../internal/mcp/query_metric_test.go) · [MCP 接入](05-interfaces.md#25-配置示例)
