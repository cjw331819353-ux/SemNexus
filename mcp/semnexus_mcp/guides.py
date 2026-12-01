"""SemNexus 用法指南 —— 「怎麼調用、怎麼用、怎麼傳參」的唯一事實來源。

薄 Skills + 厚 MCP：Skill 只告訴下游 Agent「有 SemNexus、先調 get_usage_guide」，
其餘所有工作流、參數約定、結果處理規則都在這裡維護，並通過以下渠道暴露：

- MCP server instructions（初始化時下發的摘要）
- 工具 `get_usage_guide(topic)`
- 資源 `semnexus://guide/{topic}`
- prompts（各工作流模板）

修改用法時只改本文件；tests/test_guides.py 會校驗其中引用的工具名都真實存在。
"""

from dataclasses import dataclass

GUIDE_VERSION = "2026-12-01"


@dataclass(frozen=True)
class Guide:
    topic: str
    title: str
    summary: str
    body: str
    related: tuple[str, ...] = ()


_OVERVIEW = """\
SemNexus 是企業語義管理平台，維護「業務黑話 / 口語 → 標準術語 → 數據字段 / 字段值」的映射，
按「業務域 → 主題域」組織。同一個詞在不同業務域可能含義不同（例：「大客」在電商 = VIP3+ 會員，
在 B2B = 年合同 500 萬以上的企業），所以**不要憑常識解釋企業內部說法，一律先查 SemNexus**。

## 必須遵守的規則
1. 用戶問題含業務指標、客戶 / 商品分層、內部縮寫、相對時間時，回答 / 查數 / 寫 SQL 之前先調用 `normalize_text`。
2. `status = needs_confirmation` 的項必須向用戶確認後才能繼續；確認後調用 `submit_feedback`。
3. `unmatched` 中的詞不要臆測含義，請用戶解釋。
4. 寫 SQL / 調 API 只使用工具返回的綁定（表字段或 API 參數 / 響應字段）、表達式、過濾條件和值映射，不要自己猜字段名或接口。
5. `suggest_alias` 只產生待審建議，不會立即生效，要如實告訴用戶。

## 工具地圖
| 場景 | 工具 |
|------|------|
| 第一次使用 / 不確定怎麼用 | `get_usage_guide` |
| 確定業務域、主題域 | `list_domains` |
| 把一句話裡的黑話轉成標準術語 + 字段 + 時間範圍 | `normalize_text` |
| 查某個詞是什麼意思、口徑是什麼 | `search_terms` → `get_term` |
| 已有詞語列表，批量解析 | `resolve_terms` |
| 寫 SQL / 調 API 前取某數據集上的綁定 | `get_field_mapping` |
| 查看表結構或 API 的方法、路徑、參數、響應字段 | `get_dataset` |
| 用戶確認 / 糾正了解析結果 | `submit_feedback` |
| 用戶解釋了一個新黑話 | `suggest_alias` |
| 從文檔 / 紀要中挖掘未登記黑話 | `extract_glossary_candidates` |

## 按任務閱讀詳細指南
- `normalize`：業務問題歸一化的完整流程與結果處理
- `sql`：查數 / 寫 SQL 的口徑約束與 SQL 約定
- `api`：通過 API 綁定組裝接口調用（參數填充、讀取響應字段）
- `lookup`：解釋術語的檢索方法與回答格式
- `curation`：詞庫整理（挖掘黑話、去重、提交建議、導入模板）
- `parameters`：所有參數的取值約定、默認值與錯誤處理
"""

_NORMALIZE = """\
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
→ 全部 accepted，若要查數：綁定是表字段看 `sql` 指南，是 API 字段看 `api` 指南。
"""

_SQL = """\
## 前置
先按 `normalize` 指南完成歸一化，並解決所有 `needs_confirmation`。**有未確認歧義時不允許寫 SQL。**

## 流程
1. 收集所有 accepted entity 的 `term.id`。只使用 `kind` 為 `table` / `view` 的綁定；`kind = api` 的按 `api` 指南處理。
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
"""

_API = """\
## 適用
`normalize_text` / `get_field_mapping` 返回的綁定中 `kind = api` 時，數據來自接口而不是表。
綁定附帶：`api{method, path, base_url}`、`location`（參數位置或 `response`）、`json_path`。

## 流程
1. 先按 `normalize` 指南完成歸一化並解決所有 `needs_confirmation`。
2. 按接口分組綁定（同一 `dataset` 即同一接口），調用 `get_dataset(dataset=<綁定中的 dataset>)`
   查看完整的參數列表（含 `required`、`enum`）與響應字段。
3. 組裝請求：
   - **參數**：`location` 為 `query` / `path` / `header` / `body` 的綁定與值映射是輸入。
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
"""

_LOOKUP = """\
## 流程
1. `search_terms(query=<用戶提到的詞或描述>, domain=<已知業務域，可空>)`。
   - 可用 `subject="ecommerce.trade"` 限定主題域子樹，`term_type` 限定類型。
2. 取得分最高的結果；前兩名得分接近且屬於不同業務域時，兩個都介紹並說明區別。
3. 需要完整信息（全部別名、綁定）時調用 `get_term(term_id)`。
4. 回答格式：

   **<標準名稱>**（<業務域> / <主題域>）
   - 定義：…
   - 口徑：…
   - 常見叫法：別名列表
   - 數據來源：`schema.table.field`，表達式 / 取值

5. 比較兩個術語（如 GMV 與銷售額）時分別查詢，用表格對比定義、口徑和數據來源。

## 注意
- 沒有結果或最高得分 < 0.5 時，直接說明詞庫中沒有，不要編造定義；建議聯繫該業務域的術語負責人。
"""

_CURATION = """\
## 流程
1. 調用 `extract_glossary_candidates(text=<文檔全文>, domain=<業務域>)`：
   服務按句切分、逐句歸一化，返回未登記片段（含次數、例句）以及每個片段最相近的已有術語。
   再結合上下文補充工具漏掉的縮寫和黑話。
2. 判斷每個候選：
   - `nearest` 得分高且含義一致 → 已有術語的**新別名**；
   - 沒有相近術語 → **新術語**。
3. 用表格向用戶列出：候選、判斷、建議對應術語、依據（例句）。**逐條確認，不要整批默認通過。**
4. 落地：
   - 新別名：用戶確認後 `suggest_alias(alias, term_id, reason=<例句>, domain=<僅在該域成立時填寫>)`；
   - 新術語：MCP 不提供建術語權限，按下方模板生成 CSV 交給術語管理員導入。

## 導入模板（CSV，UTF-8）
列：`domain, subject, code, name, term_type, definition, formula, aliases, binding, values`
- `aliases` 用 `|` 分隔；只在某域成立的寫成 `別名@域code`
- `binding`：`schema.table.field`，指標可加 `=表達式`
- `values`：`schema.table.field in VIP3,VIP4`

```csv
domain,subject,code,name,term_type,definition,formula,aliases,binding,values
ecommerce,trade,gmv,成交总额,metric,统计周期内下单并支付的订单总金额,,GMV|流水@ecommerce,dw.dws_trade_d.gmv_amt=SUM(gmv_amt),
```

## 注意
寧缺毋濫：拿不準的不要提交。
"""

_PARAMETERS = """\
## 通用參數
| 參數 | 格式 | 來源 / 說明 |
|------|------|------------|
| `domain` | 業務域 code，小寫，如 `ecommerce` | `list_domains` 返回的 `code`；為空時用服務端默認域（若配置），否則全域 |
| `subject` | 主題域 path，如 `ecommerce.trade` | `list_domains` 返回的 `subjects[].path`；匹配整棵子樹 |
| `dataset` | `source:schema.table`（推薦）、`schema.table`、`table`；API 為 `source:operationId` | 直接使用綁定返回的 `dataset` 值；不唯一時會報錯並列出候選 |
| `term_type` | `metric` 指標 / `dimension` 維度 / `dim_value` 維度取值 / `entity` 實體 / `time_expr` 時間 / `concept` 概念 | |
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
"""

GUIDES: dict[str, Guide] = {
    g.topic: g
    for g in [
        Guide(
            "overview",
            "SemNexus 使用總覽",
            "是什麼、必須遵守的規則、工具地圖",
            _OVERVIEW,
            ("normalize", "sql", "api", "lookup", "curation", "parameters"),
        ),
        Guide(
            "normalize",
            "業務問題歸一化",
            "黑話 / 口語 → 標準術語 → 字段 / 時間範圍",
            _NORMALIZE,
            ("sql", "api", "parameters"),
        ),
        Guide(
            "sql",
            "查數與寫 SQL",
            "只用平台登記的綁定組裝 SQL",
            _SQL,
            ("normalize", "api", "parameters"),
        ),
        Guide(
            "api",
            "通過 API 查數",
            "用 API 綁定組裝接口調用、讀取響應字段",
            _API,
            ("normalize", "sql", "parameters"),
        ),
        Guide("lookup", "解釋術語", "XX 是什麼意思 / 口徑是什麼", _LOOKUP, ("parameters",)),
        Guide("curation", "詞庫整理", "從文檔挖掘黑話、去重、提交建議", _CURATION, ("lookup",)),
        Guide("parameters", "參數約定與錯誤處理", "所有參數的取值、得分含義、錯誤碼", _PARAMETERS),
    ]
}

TOPICS = tuple(GUIDES)

SERVER_INSTRUCTIONS = (
    "SemNexus：企業業務黑話 / 口語 → 標準術語 → 數據字段的語義服務。\n"
    "首次使用或不確定怎麼調用時，先調用 get_usage_guide（默認 overview），按任務再讀 "
    "normalize / sql / api / lookup / curation / parameters 指南。\n"
    "核心規則：業務口語先 normalize_text；needs_confirmation 必須問用戶；unmatched 不臆測；"
    "寫 SQL / 調 API 只用返回的綁定；suggest_alias 需審核才生效。"
)


def render(topic: str) -> str:
    g = GUIDES[topic]
    tail = ""
    if g.related:
        tail = "\n\n---\n相關指南：" + "、".join(f"`{t}`" for t in g.related)
    return f"# {g.title}\n\n{g.body.rstrip()}{tail}\n"
