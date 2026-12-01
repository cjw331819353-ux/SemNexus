# 03 · 語義歸一化（黑話 / 口語 → 標準語義 → 數據字段）

## 1. 目標

輸入一段自然語言（或一個詞），輸出：
1. 其中出現了哪些業務概念（片段位置）；
2. 每個概念對應的**標準術語**；
3. 該術語綁定的**數據字段 / 字段值**；
4. 置信度，以及**需要向用戶確認的歧義項**。

### 示例

輸入：`上個月大客的GMV掉了多少`，`domain=ecommerce`

```json
{
  "normalized_text": "上月 高價值客戶 的 成交總額 環比變化",
  "entities": [
    {
      "span": [0, 3], "text": "上個月",
      "term": {"code": "last_month", "name": "上月", "type": "time_expr"},
      "resolved": {"start": "2026-11-01", "end": "2026-11-30"},
      "confidence": 0.99, "method": "rule"
    },
    {
      "span": [3, 5], "text": "大客",
      "term": {"code": "high_value_customer", "name": "高價值客戶", "type": "dim_value"},
      "value_mappings": [
        {"dataset": "dim_customer", "field": "customer_level", "operator": "in", "values": ["VIP3", "VIP4"]}
      ],
      "confidence": 0.93, "method": "alias_exact",
      "alternatives": [{"code": "key_account", "name": "大客戶(KA)", "domain": "b2b", "score": 0.41}]
    },
    {
      "span": [6, 9], "text": "GMV",
      "term": {"code": "gmv", "name": "成交總額", "type": "metric"},
      "field_bindings": [
        {"dataset": "dws_trade_d", "field": "gmv_amt", "expression": "SUM(gmv_amt)", "filter": "order_status <> 'CANCEL'"}
      ],
      "confidence": 0.98, "method": "alias_exact"
    },
    {
      "span": [9, 12], "text": "掉了多少",
      "term": {"code": "mom_change", "name": "環比變化", "type": "concept"},
      "confidence": 0.72, "method": "hybrid_search"
    }
  ],
  "needs_confirmation": [],
  "unmatched": []
}
```

## 2. 處理管線

```mermaid
flowchart LR
    I[輸入文本 + 域上下文] --> P[1 預處理]
    P --> R[2 規則識別<br/>時間/數值/代碼]
    R --> D[3 詞典最長匹配<br/>AC 自動機]
    D --> F[4 模糊匹配<br/>拼音/編輯距離]
    F --> H[5 混合召回<br/>未覆蓋片段]
    H --> X[6 消歧與打分]
    X --> B[7 綁定展開<br/>字段/值]
    B --> O[輸出 + 記錄 query_log]
```

### 步驟 1 · 預處理
- OpenCC 繁→簡（索引與匹配統一用簡體，輸出保留原文 span）；全角→半角；英文小寫；去多餘空白與標點。
- 保留原文到歸一化文本的**偏移映射表**，保證 span 能映射回原文。

### 步驟 2 · 規則識別（確定性）
- 時間表達式：本月 / 上個月 / 上季度 / 近 7 天 / 財年 Q3 → 標準時間範圍（支持按業務域配置財年起始月）。
- 數值與單位：「3 個 w」「1.2 億」→ 數值。
- 代碼模式：SKU 編號、訂單號等正則。
- 規則以配置文件（YAML）存放於 `service/semnexus/normalize/rules/`，可按業務域覆蓋。

### 步驟 3 · 詞典最長匹配（核心、確定性）
- 啟動時把所有 `published` 的 `alias.text_norm` 與 `term.name` 構建為 **Aho-Corasick 自動機**（`pyahocorasick`），常駐內存。
- 正向最長匹配，重疊時取最長；一個片段可能命中多個術語（多綁定），全部作為候選交給步驟 6。
- 詞典版本號存 Redis，outbox 處理完別名變更後遞增；各實例後台線程發現版本變化即重建（10 萬級別名重建 < 1s）。
- 同一套詞典同時注入 jieba 自定義詞典，保證 BM25 分詞不會把「拉新」「動銷」切碎。

### 步驟 4 · 模糊匹配（容錯）
- 對未被覆蓋、長度 ≥ 2 的分詞片段：
  - 拼音完全相同（同音錯字：「毛力」→「毛利」）；
  - `pg_trgm` 相似度 / 編輯距離 ≤ 1（長度 ≥ 4 時）；
- 模糊命中置信度上限 0.8，默認進入 `needs_confirmation`。

### 步驟 5 · 混合召回（語義泛化）
- 對仍未覆蓋的實詞片段（名詞 / 動詞短語）調用 [混合檢索](04-hybrid-retrieval.md)，取 Top-3。
- 得分低於閾值（默認融合分 < 0.5）放入 `unmatched`，並寫入 `query_log` 供挖掘。

### 步驟 6 · 消歧與打分
同一片段多個候選時，按以下特徵計算得分（線性加權，權重可配置、可用標註數據擬合）：

| 特徵 | 說明 |
|------|------|
| 匹配方式 | rule > alias_exact > term_name > fuzzy > hybrid |
| 域匹配 | 綁定作用域 = 請求域（+）/ 子主題命中（+）/ 全局（0）/ 其他域（−） |
| 綁定權重 | `alias_binding.weight` |
| 共現一致性 | 同句其他已確定術語所屬域與候選一致（+）；例如已識別「GMV」屬電商，則「大客」偏向電商域含義 |
| 歷史採納率 | 該 (alias, term) 在 `feedback` 中被確認的比例 |

決策：
- Top-1 得分 ≥ `auto_threshold`（默認 0.85）且與 Top-2 差距 ≥ 0.15 → 自動採納；
- 否則放入 `needs_confirmation`，附候選列表，交給調用方（Agent 按 MCP 指南 `normalize` 主題向用戶追問）；
- 可選 **LLM 兜底**（配置開啟）：把句子 + 候選術語定義交給 LLM 選擇，輸出仍需在候選集合內，防止幻覺。

### 步驟 7 · 綁定展開
- 根據術語類型取 `field_binding` / `value_mapping`；請求可指定 `dataset` 限定只返回某數據集的綁定，方便 NL2SQL 使用。
- 對 `replaced_by` 不為空的廢棄術語，自動跳轉新術語並在結果中標記 `deprecated_from`。

## 3. 閉環：黑話挖掘與沉澱

```mermaid
flowchart LR
    Q[query_log<br/>unmatched / 低置信] --> M[離線挖掘任務<br/>高頻 n-gram + 向量聚類]
    FB[feedback<br/>用戶糾正] --> M
    MCP[MCP suggest_alias] --> S
    M --> S[alias_suggestion 待審]
    S --> RV[管理端審核<br/>域負責人]
    RV -->|通過| AB[alias_binding published]
    AB --> IDX[outbox → 詞典/索引刷新]
```

- 挖掘任務每日運行：統計 `unmatched` 片段頻次，對高頻片段做混合檢索給出「最可能的術語」作為建議；
- 用戶在 Agent 中確認歧義（如「這裡的大客指的是 VIP3/VIP4」）後，Agent 按 MCP 指南調用 `submit_feedback`，正反饋提升歷史採納率，反饋糾正生成新建議；
- **任何來源的新別名都不會直接生效**，必須審核，防止 Agent 幻覺污染詞庫。

## 4. 批量導入

- 支持 Excel / CSV 模板：`業務域, 主題域路徑, 術語名, 類型, 定義, 別名(以|分隔), 數據集.字段, 取值`。
- 導入先進入 draft，生成差異報告（新增 / 衝突 / 重複），確認後批量提交審核。
- 衝突檢測：同一別名在同一作用域綁定到不同術語時告警。
