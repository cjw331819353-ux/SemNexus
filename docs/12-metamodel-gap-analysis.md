# 12 · 元模型差距分析與 M6 改造計畫

> 對照文件：《SemNexus 統一語義元模型詳細設計 V1.0》（下稱「設計稿」）。
> 分析基線為 [11 · 統一語義元模型層](11-semantic-metamodel.md) 的 M5.1–M5.4 實作（`44f1484`）。各項 M6 實作與驗收位置見[第 6 節](#6-實作與驗收對照)。
> 結論先行：**M5 的骨架方向與設計稿一致，校驗與發布機制已經可執行，部分做法比設計稿更具體；主要差距在「口徑細節」與「可信證據」，而不在存儲形態。** 改造採增量遷移，不重寫 `term` 為 `semantic_asset`。

## 1. 總體評價

### 1.1 已經做得好的地方（保留，不為對齊設計稿而重寫）

| 能力 | 現狀 | 與設計稿對照 |
|------|------|-------------|
| 統一語義對象 | `term` + 按類型掛詳情表，API 以 `spec` 讀寫 | 等價於設計稿「關聯型核心欄位 + 類型化定義 + 結構化投影」，只是投影直接是權威存儲，快照在 `term_version` |
| 兩級校驗 | 保存時結構校驗（422），提交 / 審批時完整性校驗 | 與設計稿「草稿可暫缺、發布時必填」完全一致 |
| 計算依賴無環 | `term_dependency` + 公式解析 + 循環檢測 | 設計稿 §6.3「計算依賴必須無環」已滿足 |
| 扇出防護 | 維度、規則屬性必須沿 `many_to_one` 可達 | 設計稿交給 AnalysisContract，現實作已在元模型層強制，**比設計稿更早攔截重複聚合** |
| 已發布對象不可改 | 待審修訂 + 保存點試應用 + 版本快照 | 對應 AssetRevision 的 draft / in_review / published，且修訂與現行版本並存 |
| 依賴鎖 | 發布按依賴閉包跨域凍結，實體關係一併凍結 | 對應 release_dependency，「每個發布對同一資產只固定一個修訂」已滿足 |
| 按版本讀取 | `release=domain@tag` 貫穿 REST / MCP / 檢索索引 | 對應「固定 product_release_id 查詢」 |
| Agent 解釋口徑 | `explain_metric`、`get_entity_model` | 對應驗收項「Agent 可查詢並解釋指標計算口徑」 |

### 1.2 設計稿與現實作的定位差異

設計稿以 R4/V3.1 為基線，假設了多租戶、UUID 修訂引用、Cube Core 執行、Ossie 交換、產品 / 語義包 / 部署三層發布與 RBAC+ABAC 策略引擎。SemNexus 目前是單租戶、PostgreSQL 權威存儲、Go 編排、直連 MySQL / StarRocks / Oracle / OpenAPI 的語義中台。設計稿 §13.1 也明言「應合併至現有程式碼庫，不為匹配目錄而重寫有效模組」。因此本計畫**借鑑其語義內容，不照搬其存儲與部署形態**。

### 1.3 覆蓋度總表

圖例：✅ 已具備 · 🟡 部分具備 · ❌ 缺失 · ⏸ 暫不採納

| 板塊 | 覆蓋 | 主要差距 |
|------|:---:|---------|
| 公共元模型 | 🟡 | 缺治理負責人、適用 / 排除範圍、生效期、外部 IRI、內容摘要 |
| 業務概念 | 🟡 | 概念只有文字定義；缺概念類別、納入 / 排除條件、正反例；別名缺語言與歧義澄清；缺業務場景 |
| 業務實體 | 🟡 | 缺實體類別、時間語義（事件時間是哪個屬性）、展示屬性、備用鍵 |
| 實體屬性 | 🟡 | 缺值域、可空、敏感等級、衍生屬性運算式、可篩選 / 分組能力標記 |
| 語義關係 | 🟡 | 業務含義與執行映射混在一起；缺角色（同一實體扮演兩種角色）、正反向名稱、可選性、數據驗證狀態；實體關係未進入對象版本 |
| 度量指標 | 🟡 | 時間週期沒有錨定時間屬性；缺空值 / 除零策略、半可加的不可加維度、同比環比、層級 |
| 業務規則 | 🟡 | 只有 filter / constraint；缺決策表（分級分類）、參數、執行方式、解釋模板 |
| 語義映射 | 🟡 | 缺結構快照與漂移複驗、映射驗證狀態、多來源優先順序 |
| 版本與治理 | 🟡 | 缺變更集（多對象一起審批）、審核意見記錄、證據、發布指針與回復、內容摘要 |
| 語義模型組裝 | ❌ | 無 SemanticModel / 分析契約，角色扮演維度無法表達 |
| 執行與交換 | ⏸ | Cube、Ossie、部署路由不在本期範圍 |
| 本體演進 | ⏸ | 只預留 `external_iri`，不建空表 |

## 2. 逐板塊分析與採納建議

### 2.1 公共元模型

| 設計稿欄位 | 現狀 | 建議 |
|-----------|------|------|
| tenant_id / workspace_id / RLS | 無 | ⏸ 單租戶部署，業務域即命名空間；多租戶屬路線圖 P2 |
| asset_id(UUID) / REF `{asset_id, revision_id}` | `term.id` BIGINT + `term_version` | ⏸ 發布閉包已把引用固定到版本，效果等價；不改主鍵 |
| owner_principal / steward_principal | 只有 `owner` | ✅ 採納：新增 `steward` |
| applicable_scope / excluded_scope | 無 | ✅ 採納：`scope JSONB {applicable, excluded}`，文字 + 可選條件樹 |
| tags / external_identifiers / external_iri | `extra JSONB` 可放但無約定 | ✅ 採納：`tags TEXT[]`、`external_iri TEXT` 正式化 |
| valid_from / valid_to | 無 | ✅ 採納：業務生效期，影響檢索結果提示（「該口徑 2027-01-01 起生效」） |
| documentation_refs | 無 | 🟡 以「證據」表承載（見 2.9），不單獨建欄位 |
| content_hash | 無 | ✅ 採納：`term_version.content_hash`、`semantic_release.content_hash`（規範化 JSON 的 SHA-256），用於完整性校驗、去重與清單簽名 |

### 2.2 業務概念

現在的 `concept` 術語只有 `definition` 文本。設計稿最有價值的是**概念的可判定邊界**：納入條件、排除條件、正反例。這些直接提升消歧品質，也能讓 Agent 回答「退款訂單算不算成交」。

- ✅ 新增 `concept_def`：`concept_kind`（object / event / state / classification / quantitative / process / abstract）、`inclusion` / `exclusion`（文字，可選條件樹）、`positive_examples` / `negative_examples`、`definition_source`。
- ✅ 語義關係擴充：`denotes`（概念 → 實體 / 指標 / 規則，取代目前靠名稱猜測的對應）、`equivalent_in_scope`（`props.scope` 指明業務域或場景，**不自動推導為全域等價**）。`is_a` 保留，語義等同 BROADER。
- ✅ 別名：`alias_binding` 增加 `locale`、`ambiguous`、`clarification`（澄清問題）。引擎在多義詞命中且置信度不足時，直接回傳該澄清問題，取代目前的通用提示。
- 🟡 業務場景 BusinessScenario：先以主題域的 `extra.scenarios` 承載典型問題與必要指標，供評測集與 MCP 指南使用；待語義模型（M6.8）落地後再升級為正式對象。
- ⏸ 業務域的 domain_kind、責任部門等：價值低，暫放 `business_domain` 的描述。

### 2.3 業務實體

最關鍵的缺口是**時間語義**：目前派生指標的「近 30 天」不知道按哪個時間屬性計算，例如下單時間或支付時間，SQL 編譯時只能猜。

- ✅ `entity_def` 增加：
  - `entity_kind`：master / transaction / event / reference / snapshot / association / virtual
  - `temporal_mode`：static / event / effective_dated / snapshot
  - `event_time_attr_id`、`snapshot_time_attr_id`、`valid_from_attr_id`、`valid_to_attr_id`：依模式條件必填
  - `display_attr_id`、`timezone`
- ✅ 備用鍵：新增 `entity_key(entity_term_id, key_name, attr_ids BIGINT[], is_primary)`。主鍵仍由 `is_key` 推導，以保持相容；備用鍵用於多來源身分對齊，例如 CRM 客戶號與 ERP 客戶號。
- ✅ `abstract`：抽象實體可發布但不可被原子指標直接度量，配合 `is_a` 表達父類。
- ⏸ identity_mapping 實例級身分映射表屬主數據（MDM）職責。現在以實體 key 屬性的多條 `field_binding(role=key)` 表達來源身分即可；身分合併規則留待 MDM 對接。

### 2.4 實體屬性

- ✅ `attribute_def` 增加：
  - `nullable`、`multi_valued`
  - `sensitivity`：public / internal / confidential / restricted
  - `semantic_role`：amount / quantity / status / category / code / contact / name 等，作為 `kind` 的細分，供 MCP 決定展示方式
  - `capabilities`：filter / group / sort 的布林組
  - `precision` / `scale`、`display_format`
- ✅ `value_domain JSONB`：`{kind: free|enumeration|range|pattern, min, max, pattern, unknown_value}`。**枚舉值不重複維護**：`kind=enumeration` 時合法值即掛在該屬性下、以 `value_of` 關聯的 `dim_value` 術語，校驗器據此檢查規則條件中的取值，以及值映射的覆蓋率。
- ✅ 衍生屬性：`kind=derived` 加 `expression`，沿用公式語法，引用同實體或可達實體的屬性，例如年齡由出生日期與基準日計算。依賴寫入 `term_dependency(kind=derived_from)`，並做循環檢測。
- ✅ 數據類型補 `timestamp`（`datetime` 保留為別名）、`currency`、`percentage`；`enum` 由 `value_domain` 表達，不新增類型。
- 敏感等級的消費：MCP 的 `get_term_context` / `lookup` 對 `restricted` 屬性只回傳語義，不回傳物理字段，除非調用方角色 ≥ reviewer。這是輕量的「欄範圍」控制，完整策略引擎暫不做。

### 2.5 語義關係

設計稿強調「業務含義、關係約束、執行映射三層分離」。現在的 `entity_relation` 把關係名與 `join_keys` 放在同一行，基本可用，但有三個實際問題：

1. **角色扮演無法表達**：「訂單 → 區域（收貨區域）」與「訂單 → 門店 → 區域（銷售區域）」兩條路徑到同一實體時，可達性只回答「能到」。維度引用無法指定走哪條，存在選錯路徑的風險。
2. **基數只是聲明**：沒有數據驗證。聲明 `many_to_one` 但數據實際一對多時，扇出防護形同虛設。
3. **關係不進入對象版本**：實體關係即時生效，只在發布時凍結。修改關聯鍵不經審核。

改造：

- ✅ `entity_relation` 增加：
  - `from_role` / `to_role`、`label` / `inverse_label`
  - `optional`：來源端最小基數為 0，決定 inner 或 left join
  - `verification_state`：unverified / field_mapped / data_verified / stale / rejected，以及 `verified_at`、`evidence_id`
- ✅ **路徑歧義校驗**：可達性計算返回路徑而非集合。到同一實體有多條路徑時，維度、規則必須用 `via`（關係名序列）指定路徑，否則提交時報錯。`metric_dimension` 增加 `via TEXT[]`。
- ✅ **數據驗證**：`POST /entity-relations/{id}:verify` 經連接器對兩端綁定的數據集執行抽樣統計（各方言生成 SQL；OpenAPI 數據源跳過並標記 unsupported），結果寫入證據：
  - 每個來源鍵最多對應幾個目標，即實測基數
  - 孤立鍵比例
  - 空鍵比例
  - 實測基數與聲明不符時 `verification_state=rejected`；扇出防護對 rejected 的 `many_to_one` 關係改按 `many_to_many` 處理並給出警告。
- ✅ 關係納入版本：實體關係的變更隨**來源實體**走待審修訂。來源實體已發布時進入修訂，審批後寫入實體快照。這與 M5.3 已凍結的 `semantic_release.entity_relations` 相容。
- 🟡 semantic_edge：不新建表，以視圖 `semantic_edge` 統一讀取 `term_dependency`、`term_relation`、`entity_relation`，用於 lineage 與管理端關係圖。設計稿的 edge_type 只作為視圖中的分類欄位。
- ⏸ symmetric / transitive / reflexive 等形式化特徵：本體推理期再加。

### 2.6 度量指標

現在的原子指標等同於設計稿的 Measure，維度等同於 kind=dimension 的屬性，這種合併是合理簡化，保留。需要補的是口徑細節：

| 差距 | 建議 |
|------|------|
| 時間週期無錨點 | ✅ `metric_def.time_attr_id`：原子指標缺省取實體的 `event_time_attr_id`，派生沿用基礎指標；`time_period` 存在而無錨點時，完整性校驗報錯 |
| 空值、除零 | ✅ `null_policy`（ignore / as_zero）、`zero_division`（null / zero / error），複合指標必填 `zero_division` |
| 半可加 | ✅ `aggregation` 增加 `last` / `first`，即快照取期末或期初；新增 `metric_non_additive_dim`。`additivity=semi_additive` 時必須至少列一個不可加維度，通常是時間，例如庫存餘額可跨倉庫相加、不可跨日相加 |
| 同比環比 | ✅ `metric_kind` 增加 `comparison`：`{base_metric, offset: yoy\|mom\|wow\|dod\|custom, output: value\|diff\|ratio}`。依賴基礎指標，必須有時間錨點 |
| 比率 | 🟡 保持用 `composite` 表達；新增 `ratio` 標記只影響默認格式與可加性，不另立結構 |
| 公式表達力 | ✅ 公式語法增加白名單函數 `coalesce`、`nullif`、`abs`、`round`、`greatest`、`least`，以及 `case when`。保存時另存解析後的 `formula_ast JSONB`，作為編譯輸入。字串仍是編輯入口，AST 是機器合約 |
| 層級 | ✅ 新增 `hierarchy` 術語類型，`hierarchy_def` 包含有序的 `levels: [{attr, label_attr}]` 與 `strict`。校驗相鄰層級沿 `many_to_one` 可達，或同實體內存在函數依賴（年 → 季 → 月）；指標可用維度可直接引用層級 |
| 分析契約 | 🟡 每個指標的有效維度加上 `via` 路徑，已是指標級契約；跨指標的模型級契約在 M6.8 |
| 數值基準 | ✅ 證據類型 `metric_baseline`：登記「某期某條件下的期望值與容差」。查詢執行層就緒前先人工登記，作為後續自動比對的黃金用例 |
| 結果型別、單位換算、幣別策略 | ⏸ 單位已有；幣別換算待真實需求出現 |

### 2.7 業務規則

現在的條件樹設計（只引用屬性、不寫 SQL）是對的，保留。擴充方向：

- ✅ `rule_kind` 增加 `classification`，即決策表，例如客戶分級：
  ```json
  {"hit_policy": "first",
   "input": {"metric": "spend_12m"},
   "rows": [{"when": {"op": "ge", "values": [100000]}, "output": "tier_diamond"},
            {"when": {"op": "ge", "values": [50000]},  "output": "tier_gold"}],
   "default_output": "tier_unknown"}
  ```
  - 輸入可以是屬性，也可以是**以該實體為粒度**的指標（校驗：指標可用維度包含實體主鍵）。
  - 輸出必須是同一屬性下的 `dim_value`。
  - `hit_policy=unique` 時對數值區間與枚舉集合做重疊檢測。
  - 加 `default_output` 表示要求值域完整覆蓋。
- ✅ 參數：`parameters: [{code, data_type, default, required}]`，條件中以 `{"param": "threshold"}` 引用。查詢時可覆寫參數，MCP 解釋時一併說明。
- ✅ `execution_mode`：documentation_only / compile_to_filter / quality_check。只有 `compile_to_filter` 的規則可作為派生指標修飾，校驗器據此限制。
- ✅ `explanation`：解釋模板，例如「近 12 個月有效消費 {spend_12m} 元，達到 {tier} 門檻」，供 `explain_metric` 與 Agent 回答使用。
- ✅ 生效期沿用公共欄位 `valid_from` / `valid_to`；`priority` 只對決策表行有意義，用行順序表達。
- ⏸ standalone_evaluation、ontology_reasoning：後續規則引擎與本體期。

### 2.8 語義映射

現有的數據源、數據集、字段、`field_binding`、`value_mapping` 已覆蓋設計稿 §9 的主體。M3 的 `brokenBindings` 已能發現欄位消失。差距在**證據與漂移**：

- ✅ 結構快照：新增 `dataset_schema(dataset_id, schema_hash, snapshot JSONB, observed_at)`。同步時只在雜湊變化時追加，不覆寫舊版。新舊結構差異寫入 `sync_run.stats`。
- ✅ 映射驗證狀態：`field_binding`、`value_mapping` 增加 `verification_state`、`verified_at`、`evidence_id`。結構變化時，受影響綁定標記為 `stale`，並經 lineage 列出受影響的指標與規則，發到審核待辦。
- ✅ `POST /field-bindings/{id}:verify`：抽樣統計空值率、去重數、取值範圍，與屬性的 `nullable`、`value_domain` 比對。`POST /terms/{id}/value-mappings:verify`：計算實際取值被映射覆蓋的比例，並列出未映射的高頻值，可直接轉成別名或 `dim_value` 建議。
- ✅ 多來源：同一屬性綁定多個數據集時，`field_binding.priority` 決定查詢優先使用的來源。
- 🟡 `dataset.kind`（table / view / query / api）與 `dataset.grain`：補欄位，供實體主數據集校驗粒度一致。
- ⏸ cube_member_binding、Ossie 交換任務：不引入 Cube 與 Ossie。若日後接入，以發布清單作為編譯輸入，生成物不回寫為權威定義（呼應設計稿「Cube Model 為編譯產物」）。

### 2.9 版本與治理

| 設計稿 | 現狀 | 建議 |
|--------|------|------|
| AssetRevision 狀態機 | 術語狀態 + 單一待審修訂 | ✅ 保留；approved 與 published 不拆分，因為當前沒有獨立部署步驟 |
| ChangeSet / change_set_item | 無；依賴必須先發布，多個新術語要按拓撲順序逐一審批 | ✅ **優先採納**：見 M6.7 |
| ReviewTask（審核人、意見） | 只有 audit_log | ✅ 新增 `review_record`：動作、意見、審核人、內容摘要。內容摘要變化後，舊審核失效 |
| QualityContract / quality_run | 無 | 🟡 先以「驗證動作 + 證據」覆蓋關係基數、映射漂移、值域與指標基準；排程式品質契約稍後再做 |
| Evidence（只追加） | 無 | ✅ 新增 `semantic_evidence`，只追加不覆寫，可設有效期 |
| 依賴鎖 / 每資產一個修訂 | ✅ release_item | 增加 `content_hash` |
| 原子路由切換、可回復 | 無；不帶 release 時讀最新已發布 | ✅ 業務域加 `active_release_id`；`release=current` 解析為它；`POST /domains/{code}/releases/{tag}:activate` 原子切換，回復 = 重新啟用舊標籤。**不帶 release 的默認行為不變**，避免破壞現有調用方；MCP 可由配置改為默認 current |
| ProductRelease / PackageRelease / 部署 | 業務域級 semantic_release | ⏸ 單一發布層級已足夠；「語義產品」待有對外多消費方時再設計 |
| policy_definition / binding（RBAC+ABAC） | 全域四級角色 | 🟡 先做業務域級角色綁定（路線圖 P1 已列）+ 敏感等級欄位控制；ABAC 暫不做 |

### 2.10 語義模型組裝

這是設計稿相對現實作最大的新增概念，也是 SQL 編譯與 Agent 受控查數的前提。它解決兩件事：

1. 角色扮演：同一區域實體在模型中作為「客戶區域」和「銷售區域」。
2. 模型級契約：哪些指標可以和哪些維度角色一起查。

建議以新術語類型 `model` 承載，掛在主題域下，隨術語走審核、版本和發布，沿用全部基礎設施。設計見 M6.8。

### 2.11 不採納清單（明確寫下，避免反覆討論）

| 項目 | 理由 |
|------|------|
| 以 `semantic_asset` / `asset_revision` / `asset_head` 重寫存儲 | 現 `term` + 詳情表 + `term_version` 已等價；重寫會破壞檢索、別名、MCP、管理端，收益低 |
| UUID 主鍵與 `{asset_id, revision_id}` 引用 | 發布閉包已固定版本；全量改主鍵代價極高 |
| 多租戶 / 工作空間 / RLS | 單租戶部署；路線圖 P2 |
| Cube Core、Ossie、cube_member_binding、部署路由 | 不在當前技術棧；執行層另議 |
| 產品 / 語義包 / 產品發布三層 | 業務域級發布已滿足當前消費方 |
| identity_mapping 實例表 | 屬 MDM 職責 |
| 本體表（OntologyAxiom 等）、圖數據庫、推理引擎 | 設計稿本身也建議首期不建空表 |
| 一級選單重組為 12 項 | 管理端按實際功能增量擴充 |

## 3. M6 改造計畫

### 3.0 前置

1. 提交當前工作目錄中的 M5.3 / M5.4（45 個檔案）。以 `make go-check`、`make lint`、`make contract` 確認綠燈，作為 M6 基線。
2. 本文檔經確認後，在 [11](11-semantic-metamodel.md) 的狀態行加連結，並在 [07](07-roadmap.md) 加入 M6 條目。

### 3.1 里程碑總覽

| 里程碑 | 主題 | 遷移 | 依賴 | 估計 |
|--------|------|------|------|------|
| M6.1 | 公共欄位、內容摘要、概念與別名 | 0008 | — | 3–4 天 |
| M6.2 | 實體時間語義、屬性值域與敏感等級 | 0009 | M6.1 | 4–5 天 |
| M6.3 | 關係角色、路徑歧義、數據驗證與證據 | 0010 | M6.2 | 5–6 天 |
| M6.4 | 指標口徑補全與層級 | 0011 | M6.2（時間錨點）、M6.3（via） | 5–6 天 |
| M6.5 | 規則決策表、參數、執行方式 | 0012 | M6.2（值域） | 4–5 天 |
| M6.6 | 結構快照、映射驗證與漂移 | 0013 | M6.3（證據表） | 4 天 |
| M6.7 | 變更集、審核記錄、發布指針與回復 | 0014 | M6.1（摘要） | 4–5 天 |
| M6.8 | 語義模型與分析契約 | 0015 | M6.3、M6.4 | 5–6 天 |

M6.3、M6.5 可在 M6.2 之後並行；M6.6 與 M6.7 互不依賴。每個里程碑結束時同步更新文檔 02 / 05 / 11、OpenAPI、MCP 指南與管理端表單，不集中到最後。

### 3.2 通用約束（所有里程碑）

- **只增不改**：遷移只加表、加可空列、擴枚舉。新必填項只在完整性校驗中要求，**已發布術語不受影響**，下次修訂時才按新規則校驗。這沿用 M5 的相容原則。
- **spec 往返不變**：新欄位全部進入 `spec` 的讀寫與快照，GET 結果仍可原樣寫回。`metamodel:import` 清單格式同步擴充，舊清單仍可導入。
- **枚舉集中在 `internal/domain/metamodel.go`**，Go 單元測試覆蓋每條新校驗規則；每個里程碑至少一個契約測試文件。
- **連接器相關驗證**：只對 MySQL / StarRocks / Oracle 生成統計 SQL，OpenAPI 返回 `unsupported`，不偽造結果。抽樣有行數與超時上限，在只讀事務中執行。
- 程式碼註解遵循全域偏好，每個函數說明用途與實作邏輯。

### 3.3 M6.1 公共欄位、內容摘要、概念與別名

**遷移 0008**

```sql
ALTER TABLE term ADD COLUMN steward VARCHAR(128),
                 ADD COLUMN tags TEXT[] NOT NULL DEFAULT '{}',
                 ADD COLUMN scope JSONB,               -- {applicable: str|cond, excluded: str|cond}
                 ADD COLUMN valid_from DATE, ADD COLUMN valid_to DATE,
                 ADD COLUMN external_iri TEXT;
ALTER TABLE term_version ADD COLUMN content_hash CHAR(64);
ALTER TABLE semantic_release ADD COLUMN content_hash CHAR(64);
CREATE TABLE concept_def (
  term_id BIGINT PRIMARY KEY REFERENCES term(id) ON DELETE CASCADE,
  concept_kind VARCHAR(16),
  inclusion TEXT, exclusion TEXT,
  positive_examples TEXT[] NOT NULL DEFAULT '{}', negative_examples TEXT[] NOT NULL DEFAULT '{}',
  definition_source TEXT
);
ALTER TABLE alias_binding ADD COLUMN locale VARCHAR(16) NOT NULL DEFAULT 'zh',
                          ADD COLUMN ambiguous BOOLEAN NOT NULL DEFAULT false,
                          ADD COLUMN clarification TEXT;
```

**實作要點**

- `domain.CanonicalHash(v any)`：鍵排序後的 JSON 做 SHA-256，忽略版本號與時間戳。`recordVersion`、`CreateRelease` 寫入摘要；`ensureVersion` 為舊快照補算。
- `term_relation` 的 `rel_type` 增加 `denotes`、`equivalent_in_scope`。`denotes` 只能從 concept 指向非 concept；`equivalent_in_scope` 必須帶 `props.scope`。
- 檢索：`valid_from` 在未來或 `valid_to` 已過時，結果附 `validity` 提示，不從結果中移除。
- 引擎：歧義別名命中時，`/resolve` 的 `need_confirm` 回傳 `clarification`。這需要擴充 proto 欄位與詞典快照。

**驗收**：契約測試覆蓋概念 spec 往返、`denotes` 類型限制、版本與發布的 `content_hash` 穩定（同內容同摘要）、歧義別名返回澄清問題。

### 3.4 M6.2 實體時間語義、屬性值域與敏感等級

**遷移 0009**

```sql
ALTER TABLE entity_def ADD COLUMN entity_kind VARCHAR(16), ADD COLUMN abstract BOOLEAN NOT NULL DEFAULT false,
  ADD COLUMN temporal_mode VARCHAR(16), ADD COLUMN event_time_attr_id BIGINT REFERENCES term(id),
  ADD COLUMN snapshot_time_attr_id BIGINT REFERENCES term(id), ADD COLUMN valid_from_attr_id BIGINT REFERENCES term(id),
  ADD COLUMN valid_to_attr_id BIGINT REFERENCES term(id), ADD COLUMN display_attr_id BIGINT REFERENCES term(id),
  ADD COLUMN timezone VARCHAR(64);
CREATE TABLE entity_key (
  entity_term_id BIGINT REFERENCES term(id) ON DELETE CASCADE, key_name VARCHAR(64),
  attr_ids BIGINT[] NOT NULL, PRIMARY KEY (entity_term_id, key_name)
);
ALTER TABLE attribute_def ADD COLUMN nullable BOOLEAN, ADD COLUMN multi_valued BOOLEAN NOT NULL DEFAULT false,
  ADD COLUMN sensitivity VARCHAR(16), ADD COLUMN semantic_role VARCHAR(16),
  ADD COLUMN capabilities VARCHAR(8)[], ADD COLUMN precision INT, ADD COLUMN scale INT,
  ADD COLUMN display_format VARCHAR(32), ADD COLUMN value_domain JSONB, ADD COLUMN expression TEXT;
```

**校驗規則（完整性）**

1. `temporal_mode=event` 時必須有 `event_time_attr`，且它屬於本實體、`kind=time`。snapshot 與 effective_dated 模式同理。
2. `entity_kind=transaction|event` 時 `temporal_mode` 必填。
3. `abstract=true` 的實體不能作為原子指標的度量實體。
4. `value_domain.kind=enumeration` 時，枚舉值取自 `value_of` 該屬性的 `dim_value`，至少一個；`range` 需要 min ≤ max 且與 `data_type` 相符；`pattern` 必須能編譯。
5. 規則條件中的字面值必須落在屬性值域內（M5 只校驗類型）。
6. `kind=derived` 時 `expression` 必填。引用的屬性必須同實體或可達；依賴寫 `derived_from`，循環檢測沿用 `reachesSelf`。
7. `capabilities` 未包含 `group` 的屬性不能作為指標可用維度。

**消費**：`explain_metric`、`get_entity_model` 帶出時間錨點與值域。`restricted` 屬性對 reader 隱藏物理綁定，見 2.4。

**驗收**：Go 單元測試覆蓋全部 7 條規則；契約測試覆蓋時間屬性錯配（422 / 校驗 issue）、敏感屬性對 reader 的遮蔽；演示清單補 `order.pay_time` 作為事件時間。

### 3.5 M6.3 關係角色、路徑歧義、數據驗證與證據

**遷移 0010**

```sql
ALTER TABLE entity_relation ADD COLUMN from_role VARCHAR(64), ADD COLUMN to_role VARCHAR(64),
  ADD COLUMN label VARCHAR(128), ADD COLUMN inverse_label VARCHAR(128),
  ADD COLUMN optional BOOLEAN NOT NULL DEFAULT true,
  ADD COLUMN verification_state VARCHAR(16) NOT NULL DEFAULT 'unverified',
  ADD COLUMN verified_at TIMESTAMPTZ, ADD COLUMN evidence_id BIGINT;
ALTER TABLE metric_dimension ADD COLUMN via TEXT[];       -- 關係名序列；NULL 表示唯一路徑
CREATE TABLE semantic_evidence (                          -- 只追加
  id BIGSERIAL PRIMARY KEY, evidence_type VARCHAR(32) NOT NULL,
  subject_kind VARCHAR(24) NOT NULL, subject_id BIGINT NOT NULL, subject_version INT,
  state VARCHAR(16) NOT NULL,                             -- passed | failed | inconclusive | unsupported
  scope JSONB NOT NULL, result JSONB NOT NULL, content_hash CHAR(64),
  produced_by VARCHAR(128) NOT NULL, produced_at TIMESTAMPTZ NOT NULL DEFAULT now(), expires_at TIMESTAMPTZ
);
CREATE VIEW semantic_edge AS ...  -- 合併 term_dependency / term_relation / entity_relation，附 edge_class
```

**實作要點**

- `checker` 的可達性改為返回 `map[entityID][][]relationName`，即路徑集合，最多 4 跳。維度或規則屬性到達實體的路徑多於一條且未指定 `via` 時，報「路徑歧義，請指定 via」；指定的 `via` 必須是合法路徑。
- `internal/connectors` 新增 `ProfileRelation(ctx, from, to DatasetRef, keys)`，按方言生成兩條統計 SQL：每個來源鍵的目標數最大值，以及孤立鍵與空鍵數。只讀，帶 `LIMIT` / 抽樣與超時。
- `POST /entity-relations/{id}:verify`（writer）寫入證據並更新狀態。實測與聲明不符時狀態為 `rejected`，校驗器把 rejected 的 `many_to_one` 從可達邊中移除，原本依賴它的維度得到 issue。
- 關係納入審核：來源實體已發布時，關係的增刪改寫入該實體的待審修訂，作為修訂 payload 的 `relations` 段；審批時應用並寫快照。未發布實體保持即時生效。
- `GET /evidence?subject_kind=&subject_id=` 查證據歷史。

**驗收**：
- 演示庫中構造一條聲明 `many_to_one`、實際一對多的關係，驗證被拒並影響維度校驗。
- 構造「訂單 → 區域」雙路徑，維度未指定 `via` 時提交失敗，指定後通過。
- 已發布實體改關係時，進入修訂而不即時生效。

### 3.6 M6.4 指標口徑補全與層級

**遷移 0011**

```sql
ALTER TABLE metric_def ADD COLUMN time_attr_id BIGINT REFERENCES term(id),
  ADD COLUMN null_policy VARCHAR(16), ADD COLUMN zero_division VARCHAR(8),
  ADD COLUMN comparison JSONB,              -- {offset: yoy|mom|wow|dod|custom, n, output: value|diff|ratio}
  ADD COLUMN formula_ast JSONB;
CREATE TABLE metric_non_additive_dim (
  metric_term_id BIGINT REFERENCES term(id) ON DELETE CASCADE, attr_term_id BIGINT REFERENCES term(id),
  PRIMARY KEY (metric_term_id, attr_term_id)
);
CREATE TABLE hierarchy_def (
  term_id BIGINT PRIMARY KEY REFERENCES term(id) ON DELETE CASCADE,
  levels JSONB,                             -- [{attr, label_attr}] 由粗到細
  strict BOOLEAN NOT NULL DEFAULT true
);
```

`MetricKinds` 增加 `comparison`，`Aggregations` 增加 `last` / `first`，`TermTypes` 增加 `hierarchy`。

**校驗規則**

1. 時間錨點：原子指標缺省取度量實體的 `event_time_attr`（快照實體取 `snapshot_time_attr`）；派生、同比繼承基礎指標。派生指標有 `time_period` 而推導不出錨點時報錯。顯式指定的錨點必須是 `kind=time` 且可達。
2. `aggregation in (last, first)` 時可加性推導為 `semi_additive`，且 `metric_non_additive_dim` 必須包含時間錨點。
3. `additivity=semi_additive` 至少一個不可加維度；不可加維度必須在有效維度內。
4. 複合指標的公式包含除法時，`zero_division` 必填。
5. `comparison` 指標必須有 `base_metric` 和時間錨點。`output=ratio` 時可加性為 non_additive，且 `zero_division` 必填。
6. 公式解析器擴充白名單函數與 `case when`，輸出 AST 存入 `formula_ast`；不在白名單的函數返回 422。
7. 層級：`levels` 至少兩層。相鄰層的細層屬性到粗層屬性所屬實體必須 `many_to_one` 可達，或同實體；`strict=true` 時在 M6.3 的驗證中檢查一子一父。指標可用維度可引用層級，展開為各層屬性。

**消費**：`explain_metric` 輸出時間錨點、空值與除零策略、對比方式；MCP `sql` 指南更新：時間條件必須套在 `explain_metric` 給出的錨點字段上。

**驗收**：演示補 `gross_profit`、`profit_rate`（除零策略）、`pay_amount_yoy`、庫存快照 `stock_qty`（`last`，不可跨日相加）及「年 → 月 → 日」「省 → 市」兩個層級；契約測試覆蓋規則 1–7。

### 3.7 M6.5 規則決策表、參數與執行方式

**遷移 0012**

```sql
ALTER TABLE rule_def ADD COLUMN execution_mode VARCHAR(24),     -- documentation_only | compile_to_filter | quality_check
  ADD COLUMN parameters JSONB,                                  -- [{code, data_type, default, required}]
  ADD COLUMN decision JSONB,                                    -- classification 專用，見 §2.7
  ADD COLUMN target_attr_id BIGINT REFERENCES term(id),         -- 分類輸出所屬屬性
  ADD COLUMN explanation TEXT;
```

`RuleKinds` 增加 `classification`。`Condition` 增加 `{"param": code}` 取值與 `{"metric": ref, ...}` 左值，後者僅限決策表輸入。

**校驗規則**

1. `filter` 缺省 `execution_mode=compile_to_filter`，`constraint` 缺省 `quality_check`。只有 `compile_to_filter` 可作派生指標修飾。
2. 參數：編碼唯一、類型合法、預設值符合類型；條件引用的參數必須已宣告。
3. 決策表：
   - 輸出必須是 `value_of target_attr` 的 `dim_value`。
   - 輸入為指標時，該指標有效維度必須含規則實體的主鍵。
   - `hit_policy=unique` 時做區間與集合重疊檢測（數值區間、`in` 集合；含 `like` 的條件不檢測，給出 warning）。
   - 未設 `default_output` 且輸入值域可判定時，檢查覆蓋缺口。
4. 解釋模板中的佔位符必須是參數、輸入或輸出。

**消費**：`explain_metric` 對修飾規則輸出參數值與解釋文本；新增 `GET /rules/{ref}/explain`，返回決策表的人類可讀展開。MCP 指南：分類問題（「高價值客戶有哪些」）先取決策表，不得自行定義門檻。

**驗收**：演示補「有效訂單」（filter，含參數 `refund_window_days`）與「客戶等級」（classification，輸入 `spend_12m`）；單元測試覆蓋重疊與缺口檢測。

### 3.8 M6.6 結構快照、映射驗證與漂移

**遷移 0013**

```sql
CREATE TABLE dataset_schema (
  dataset_id BIGINT REFERENCES dataset(id) ON DELETE CASCADE, schema_hash CHAR(64) NOT NULL,
  snapshot JSONB NOT NULL, observed_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (dataset_id, schema_hash)
);
ALTER TABLE dataset ADD COLUMN kind VARCHAR(16), ADD COLUMN grain TEXT;
ALTER TABLE field_binding ADD COLUMN priority INT NOT NULL DEFAULT 0,
  ADD COLUMN verification_state VARCHAR(16) NOT NULL DEFAULT 'field_mapped',
  ADD COLUMN verified_at TIMESTAMPTZ, ADD COLUMN evidence_id BIGINT;
ALTER TABLE value_mapping ADD COLUMN verification_state VARCHAR(16) NOT NULL DEFAULT 'field_mapped',
  ADD COLUMN verified_at TIMESTAMPTZ, ADD COLUMN evidence_id BIGINT;
```

**實作要點**

- `applySpecs` 計算各數據集的結構雜湊，變化時追加快照，並對比新舊：欄位刪除、類型變化、新增。受影響綁定標 `stale`；`SourceHealth` 增加 `stale_bindings` 與受影響術語，後者沿 lineage 向下取。
- `POST /field-bindings/{id}:verify`：空值率、去重數、最小與最大值，與 `nullable` / `value_domain` 比對。
- `POST /terms/{ref}/value-mappings:verify`：字段實際高頻取值的映射覆蓋率，並列出未映射值。這可一鍵生成 `dim_value` 或別名建議，進入現有建議審核流。
- 完整性校驗新增 warning：指標度量或維度的綁定為 `stale` / `rejected`。發布時可選 `strict=true`，有 stale 綁定則拒絕發布。

**驗收**：契約測試在演示 MySQL 上改表結構後重新同步，綁定變為 stale，健康檢查列出受影響指標；值映射覆蓋率計算正確。

### 3.9 M6.7 變更集、審核記錄、發布指針與回復

**遷移 0014**

```sql
CREATE TABLE change_set (
  id BIGSERIAL PRIMARY KEY, code VARCHAR(64) UNIQUE NOT NULL, summary TEXT NOT NULL,
  state VARCHAR(16) NOT NULL DEFAULT 'open',      -- open | in_review | approved | rejected | withdrawn
  manifest_hash CHAR(64), created_by VARCHAR(128), submitted_at TIMESTAMPTZ, decided_at TIMESTAMPTZ
);
CREATE TABLE change_set_item (
  change_set_id BIGINT REFERENCES change_set(id) ON DELETE CASCADE, term_id BIGINT REFERENCES term(id),
  change_kind VARCHAR(16) NOT NULL,               -- create | update | deprecate
  expected_hash CHAR(64), PRIMARY KEY (change_set_id, term_id)
);
CREATE TABLE review_record (
  id BIGSERIAL PRIMARY KEY, subject_kind VARCHAR(16) NOT NULL, subject_id BIGINT NOT NULL,
  action VARCHAR(16) NOT NULL, comment TEXT, content_hash CHAR(64),
  reviewer VARCHAR(128) NOT NULL, created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE business_domain ADD COLUMN active_release_id BIGINT REFERENCES semantic_release(id);
```

**實作要點**

- 變更集：
  - 成員是草稿術語或帶待審修訂的已發布術語。
  - `:submit` 凍結各成員內容摘要並整體跑完整性校驗。
  - `:approve` 在一個事務內按 `term_dependency` 拓撲序應用，「依賴已發布」放寬為「已發布或在同一變更集中」。
  - 任一成員內容在提交後變化（摘要不符），變更集自動退回 open，舊審核失效。
  - 已在變更集中的術語不能單獨審批。
- `metamodel:import` 增加 `change_set=<code>`：導入結果直接組成變更集，解決演示清單要逐個按順序審批的問題。
- reject / approve 支持 `comment`，寫入 `review_record`。`GET /terms/{ref}/reviews` 返回審核歷史。
- 發布指針：
  - `POST /domains/{code}/releases/{tag}:activate`（reviewer）原子切換 `active_release_id`，並寫審計與審核記錄。
  - `release=domain@current` 解析為當前啟用版本。
  - 回復即啟用舊標籤；retired 的發布不可啟用。
  - 配置項 `SEMNEXUS_MCP_DEFAULT_RELEASE=current` 讓 MCP 默認讀啟用版本；REST 默認行為不變。
- 發布前影響預覽：`POST /domains/{code}/releases?dry_run=true` 返回與當前啟用版本的差異，以及下游受影響對象。

**驗收**：
- 一個變更集內含「實體 + 屬性 + 原子指標 + 派生指標」四個新草稿，一次審批全部發布。
- 提交後修改成員，變更集被退回。
- 啟用 v1 → v2 → 回復 v1 後，MCP 讀到的口徑隨之切換。

### 3.10 M6.8 語義模型與分析契約

**遷移 0015**

```sql
CREATE TABLE model_def (
  term_id BIGINT PRIMARY KEY REFERENCES term(id) ON DELETE CASCADE,
  model_kind VARCHAR(16),                         -- analytical | entity
  fact_entity_id BIGINT REFERENCES term(id)
);
CREATE TABLE model_role (                         -- 角色：同一實體可多次出現
  model_term_id BIGINT REFERENCES term(id) ON DELETE CASCADE, role_code VARCHAR(64),
  role_kind VARCHAR(16) NOT NULL,                 -- fact | dimension | bridge | time
  entity_term_id BIGINT NOT NULL REFERENCES term(id), via TEXT[],    -- 從事實實體出發的關係路徑
  PRIMARY KEY (model_term_id, role_code)
);
CREATE TABLE model_metric (model_term_id BIGINT REFERENCES term(id) ON DELETE CASCADE,
  metric_term_id BIGINT REFERENCES term(id), PRIMARY KEY (model_term_id, metric_term_id));
CREATE TABLE model_dimension (                    -- 分析契約：維度角色 × 允許的指標與操作
  model_term_id BIGINT REFERENCES term(id) ON DELETE CASCADE, role_code VARCHAR(64),
  attr_term_id BIGINT REFERENCES term(id), operations VARCHAR(8)[] NOT NULL,   -- filter | group | sort
  metric_ids BIGINT[],                            -- NULL = 模型內全部可搭配的指標
  PRIMARY KEY (model_term_id, role_code, attr_term_id)
);
```

`TermTypes` 增加 `model`，沿用術語的審核、版本、發布；依賴寫入 `term_dependency(kind=model_member)`。

**校驗規則**

1. 每個維度角色的 `via` 必須是從事實實體出發、只經 `many_to_one` / `one_to_one` 的合法路徑，且不經 rejected 關係。`bridge` 角色允許 `many_to_many`，但必須宣告去重鍵。
2. 模型內指標的度量實體必須是事實實體，或事實實體可達的實體。
3. `model_dimension` 的屬性屬於角色實體；搭配的指標的有效維度必須包含該屬性，可經角色路徑映射。
4. 同一實體出現在多個角色時，各角色 `via` 不同，即角色扮演；角色編碼在模型內唯一。

**消費**：
- 新增 `GET /models/{ref}` 與 MCP `get_semantic_model`，返回角色、路徑、指標 × 維度矩陣。
- `resolve` 命中模型內指標時附模型編碼。
- MCP 指南：查數時先選模型，維度須從模型角色中選擇，例如「華東」要確認是收貨區域還是銷售區域。這對應設計稿 §13.3 的澄清流程。

**驗收**：演示建立「銷售分析模型」：事實為訂單明細，角色包括買家、商品、收貨區域、門店區域與日期，指標包括銷售額、利潤率和同比。`get_semantic_model` 正確給出兩個區域角色；指定未授權的指標 × 維度組合時，契約校驗報錯。

### 3.11 執行層銜接（M6 之後，不在本計畫內）

M6 完成後，元模型具備時間錨點、空值與除零策略、角色路徑、驗證過的基數和模型契約，即可進入「分析語義引擎」：

1. 從 QuerySpec（模型、指標、維度角色、篩選、時間範圍）編譯為 MySQL / StarRocks / Oracle 方言 SQL，並在只讀連接上執行。
2. 對 `metric_baseline` 證據自動比對，結果寫回證據。
3. MCP 提供 `query_metric`，返回結果、口徑、發布版本與證據。從此 Agent 不再自行拼 SQL，達成設計稿 §13.3 與驗收清單「Agent 不得繞過語義資產」的要求。

本節已實作共用的 REST 與 MCP 執行入口，三種 SQL 資料庫以相同契約驗收。[分析語義執行層設計與驗收方式](13-analysis-execution.md)

## 4. 驗收清單對照（設計稿 §16.1）

| 驗收項 | M5 現狀 | M6 後 |
|--------|:---:|:---:|
| 資產具有穩定 ID、版本、所屬域、負責人及定義 | ✅ | ✅（+ steward、摘要） |
| 實體與資料表分離，支援多來源映射 | ✅ | ✅（+ 備用鍵、來源優先序） |
| 屬性具有型別、值域、單位與業務角色 | 🟡 | ✅ M6.2 |
| 關係具有正反向語義、基數及資料驗證證據 | 🟡 | ✅ M6.3 |
| 度量與指標分離，公式採可驗證 AST | 🟡（原子 = 度量；公式字串解析） | ✅ M6.4（存 AST） |
| 維度組合受 AnalysisContract 約束 | 🟡（指標級可達性） | ✅ M6.8 |
| 指標透過執行引擎正確執行，並與獨立數值基準比對 | ❌ | ✅ M6 登記獨立基準，§3.11 執行並自動比對 |
| 多對多及錯誤關係路徑不會造成重複聚合 | ✅ 聲明級 | ✅ 數據驗證級 M6.3 |
| 指標變更自動識別影響範圍 | ✅ lineage | ✅ + 發布前影響預覽 M6.7 |
| 已發布資產與依賴快照不可修改 | ✅ | ✅ + 內容摘要 |
| 可以回復到已驗證的歷史部署 | ❌ | ✅ 發布指針 M6.7 |
| Agent 可查詢並解釋指標計算口徑 | ✅ | ✅ + 時間錨點、規則解釋、模型 |
| 全部資料存取具備目前權限校驗 | 🟡 全域角色 | 🟡 + 敏感等級遮蔽；業務域級權限另排 |
| Ossie 導入 / 導出具備語義損失報告 | ⏸ | ⏸ |
| 完整記錄查詢的資產版本、資料來源及證據 | 🟡 | ✅ §3.11 記錄固定發布、依賴版本、來源與執行證據 |

## 5. 演示數據演進

現有 `ecommerce@demo-v1` 逐里程碑擴充，對應設計稿 §16 的銷售試點：

| 里程碑 | 新增 |
|--------|------|
| M6.1 | 概念「成交」（含納入 / 排除條件、正反例）；歧義別名「流水」帶澄清問題 |
| M6.2 | 訂單事件時間 `pay_time`；屬性「訂單狀態」值域取自 `dim_value`；「手機號」restricted |
| M6.3 | 收貨區域 / 門店區域兩條路徑；一條故意錯誤的基數用於驗證演示 |
| M6.4 | 毛利、利潤率、支付金額同比、庫存快照、日期與地區層級 |
| M6.5 | 有效訂單（參數化）、客戶等級決策表 |
| M6.7 | 以變更集一次發布 `ecommerce@demo-v2`，演示啟用與回復 |
| M6.8 | 銷售分析模型 |

## 6. 實作與驗收對照

| 里程碑 | 可重現的驗收 |
|---|---|
| M6.1 | 概念、別名消歧、待審別名匯入與相同內容的摘要。[契約測試](../tests/contract/test_m61_concepts.py) |
| M6.2 | 時間角色、備用鍵、抽象實體、衍生屬性、值域及不同角色的欄位可見性。[契約測試](../tests/contract/test_m62_attributes.py) |
| M6.3 | 雙路徑必須指定 `via`，抽樣發現一對多後校驗拒絕該路徑，已發布的關係變更進入修訂。[契約測試](../tests/contract/test_m63_relations.py) |
| M6.4 | 時間錨點、庫存期末聚合、除零與同比、公式 AST、層級、數值基準，以及 v1 清單升級提示。[契約測試](../tests/contract/test_m64_metrics.py) |
| M6.5 | 參數覆寫、可編譯規則、決策表輸入粒度、枚舉輸出及分類門檻。[契約測試](../tests/contract/test_m65_rules.py) |
| M6.6 | 三筆來源觀測的覆蓋率為 2/3，嚴格層級識別一子多父，欄位刪除後健康狀態與嚴格發布反映漂移。[契約測試](../tests/contract/test_m66_drift.py) |
| M6.7 | 一次審批相依草稿、編輯使審核失效、預覽變動，以及多個業務域的啟用與回復。[契約測試](../tests/contract/test_m67_changesets.py) |
| M6.8 | 同一區域的兩個角色有獨立路徑和操作權限，解析及凍結模型使用同一發布。[契約測試](../tests/contract/test_m68_analysis.py) |

`make go-check` 執行 Go 靜態檢查與單元測試，`make lint` 與 `make test` 檢查 Python。`make web-check` 檢查前端型別並建置。端對端驗收使用獨立資料庫，可分別執行 `make contract`、`make contract CONTRACT_WAREHOUSE=oracle` 及 `make contract CONTRACT_WAREHOUSE=starrocks`。

`make seed` 在演示 MySQL 上建立兩個發布，驗證錯誤基數、日期與地區層級，以及啟用與回復的版本指針。以 `ecommerce@demo-v2` 讀取銷售模型時應有五個角色，其中收貨區域與門店區域對應不同路徑。[演示清單](../scripts/demo/metamodel.yaml) · [指標與模型讀取](11-semantic-metamodel.md#15-m6-模型證據與發布)

本輪以 MySQL、Oracle、StarRocks 為來源，各通過相同的 30 項 HTTP 契約測試。另以 M5 服務建立術語並發布，再將同一資料庫從 `0007` 升到 `0015`，核對原始快照、舊發布讀取及補算的版本摘要。審核者將啟用版本從 `demo-v1` 切到 `demo-v2` 再回復時，同一個 MCP reader 讀到的支付金額可用維度依序為 2、6、2 個。重跑演示匯入後，69 個模型項目與 38 筆綁定均相同。
