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
