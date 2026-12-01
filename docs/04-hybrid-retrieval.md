# 04 · 混合檢索

## 1. 為什麼要混合

| 查詢類型 | 例子 | 詞典 | BM25 | 向量 |
|---------|------|:---:|:---:|:---:|
| 已登記黑話 / 縮寫 | 「GMV」「DAU」「拉新」 | ✅ 確定命中 | ✅ | ⚠️ 短詞向量不穩 |
| 字面相近 | 「客戶等級」查「客戶等級代碼」 | — | ✅ | ✅ |
| 語義相近、字面不同 | 「賣了多少錢」→「銷售額」 | — | ❌ | ✅ |
| 描述性查詢 | 「退貨後還算不算業績」 | — | ⚠️ | ✅ 匹配定義 |
| 錯別字 / 同音 | 「毛力率」 | 拼音 ✅ | ❌ | ⚠️ |

三路互補：**詞典保精確、BM25 保字面、向量保語義**。

## 2. 檢索流程

```mermaid
flowchart LR
    Q[query + filters] --> PRE[預處理<br/>繁簡/半角/小寫]
    PRE --> C1[詞典召回<br/>AC 精確 + 拼音]
    PRE --> C2[BM25 召回<br/>jieba + tsvector]
    PRE --> C3[向量召回<br/>bge-m3 + HNSW]
    C1 & C2 & C3 --> AGG[按 term_id 聚合<br/>同術語多文檔取最佳]
    AGG --> FUSE[RRF 融合 + 域加權]
    FUSE --> RR{rerank?}
    RR -->|是| CE[Cross-Encoder<br/>bge-reranker]
    RR -->|否| OUT
    CE --> OUT[Top-K 術語 + 綁定 + 解釋]
```

### 2.1 索引文檔（search_doc）

每個術語生成多條檢索文檔（multi-representation），召回後按 `term_id` 聚合：

| doc_kind | content | 用途 |
|----------|---------|------|
| `term_name` | 標準名稱 + 英文名 | 名稱匹配 |
| `alias` | 單條別名文本 | 黑話匹配（每條別名獨立向量，避免被長定義稀釋） |
| `definition` | `術語名：定義 + 口徑說明 + 主題域路徑` | 描述性查詢 |

### 2.2 三路召回

**詞典召回**：AC 自動機對整個 query 做匹配 + 整 query 拼音精確查找；命中即給予固定高分（rank=1）。

**BM25 召回**：
- 寫入時用 jieba（加載術語詞典）分詞，以 `to_tsvector('simple', '詞1 詞2 ...')` 存入 `tsv`；
- 查詢同樣分詞，`websearch_to_tsquery('simple', ...)` + `ts_rank_cd` 排序；
- PG 的 `ts_rank_cd` 不是嚴格 BM25，但對短文本術語庫效果足夠；需要嚴格 BM25 時可換 `pg_search`（ParadeDB）擴展或 OpenSearch。

**向量召回**：
- bge-m3 dense 1024 維，cosine，HNSW（`m=16, ef_construction=200`，查詢 `ef_search=64`）；
- 查詢 embedding 用 Redis 緩存（key = 模型版本 + 歸一化 query）；
- pgvector 0.8+ 支持帶過濾的迭代掃描（`hnsw.iterative_scan`），域過濾不會導致召回不足。

每路默認召回 Top-50 文檔。

### 2.3 融合：RRF + 域加權

```
score(term) = Σ_channel  w_c / (k + rank_c(term))        k = 60
            × domain_boost(term)
```

- 通道權重默認 `w_dict=1.5, w_bm25=1.0, w_vec=1.0`，可按查詢長度自適應（短 query 提高詞典 / BM25 權重，長 query 提高向量權重）；
- `domain_boost`：請求域內 1.0，`common` 公共域 0.9，其他域 0.6（當未嚴格過濾時）；
- 選 RRF 的原因：三路分數量綱不同（BM25 無上界、cosine ∈ [-1,1]），RRF 只看排名，無需歸一化調參，魯棒。
- 最終分數再線性映射到 [0,1] 作為對外 `score`，便於調用方設置閾值。

### 2.4 重排（可選）

- 對融合後 Top-20 用 `bge-reranker-v2-m3` 打分，輸入 `(query, 術語名 + 別名 + 定義)`；
- 延遲約 +100~250ms（GPU 更低），通過請求參數 `rerank=true` 或域級配置開啟。

### 2.5 過濾

所有通道都在 SQL 層應用同一過濾條件：
- `domain`（可多選）、`subject`（ltree 子樹）、`term_type`、`status`（默認 published）、`dataset`（只要有綁定到該數據集的術語）；
- 權限過濾：只返回調用方有讀權限的業務域。

## 3. 接口

```http
POST /api/v1/search
{
  "query": "賣了多少錢",
  "domains": ["ecommerce"],
  "subject": "ecommerce.trade",
  "term_types": ["metric"],
  "top_k": 5,
  "rerank": false,
  "include": ["bindings", "aliases", "explain"]
}
```

```json
{
  "hits": [
    {
      "term": {"id": 101, "code": "sales_amount", "name": "銷售額", "type": "metric",
               "domain": "ecommerce", "subject": "ecommerce.trade"},
      "score": 0.91,
      "matched": [{"channel": "vector", "doc_kind": "definition", "rank": 1},
                  {"channel": "bm25", "doc_kind": "alias", "text": "賣了多少", "rank": 2}],
      "bindings": [{"dataset": "dws_trade_d", "field": "pay_amt", "expression": "SUM(pay_amt)"}]
    }
  ],
  "took_ms": 42
}
```

`explain` 返回各通道排名，便於調參與排查。

## 4. 實現接口（可插拔）

```python
class Retriever(Protocol):
    name: str

    def retrieve(self, session, q: PreparedQuery, f: SearchFilter, k: int) -> list[DocHit]: ...


class HybridSearcher:
    def __init__(self, retrievers, weights, rrf_k=60, per_channel_k=50, reranker=None): ...
    def search(self, session, q, f, boost_fn=None, rerank=False) -> list[FusedHit]:
        results = {r.name: r.retrieve(session, q, f, self.per_channel_k) for r in self.retrievers}
        return rrf_fuse(results, self.weights, self.rrf_k, boosts)
```

上例為 Python 基線。M2 的搜尋入口由 Go 編排，`internal/retrieval/` 執行 PostgreSQL 召回、加權 RRF 及純向量校準，詞典通道使用引擎的 `DictSearch`。`rerank=true` 會調用引擎的直通重排實作。引擎停機時，Go 改用字面與全文通道並在響應標記 `degraded: true`。

## 5. 評測體系

- **M2 回歸評測**　`make eval` 比對 Python 與 Go 各自重建的索引和查詢結果。演示標註見 `tests/acceptance/search_cases.json`，Recall@5 和 Top-1 各允許一個百分點差異。實測數據見 [09 第 12 節](09-go-core-python-engine.md)。
- **試點標註規劃**　每個業務域整理 100~300 條真實查詢 → 期望術語（可多個），存於 `service/tests/eval/<domain>.jsonl`。
- **指標**：Recall@5、MRR@10、Top-1 準確率；歸一化另測實體級 Precision / Recall / F1 與「需確認比例」。
- **後續試點流程**　按詞典、全文、向量及重排的組合比較各通道的貢獻，再將試點 Recall@5 的回歸門檻納入 CI。
- **線上**：`query_log` + `feedback` 統計採納率，週報觀察未命中 Top 詞。

## 6. 擴容路徑

| 規模 | 方案 |
|------|------|
| ≤ 100 萬檢索文檔、QPS ≤ 200 | PostgreSQL 單庫 + 只讀副本 |
| 更大或需要更強全文能力 | OpenSearch（IK / jieba 分詞插件 + kNN），PG 仍是真相源，outbox 同步 |
| 向量超千萬 | Milvus / Qdrant |
