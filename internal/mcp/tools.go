package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/google/jsonschema-go/jsonschema"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// MCP 工具。工具描述 = 給模型的調用說明：用途、何時調用、參數、返回、下一步。
// 詳細工作流在 guides/*.md 中維護，這裡的描述只寫該工具自身的契約，並指向對應指南。

// ---------------- 錯誤提示 ----------------

// errorHints 按 HTTP 狀態碼給 Agent 的處理建議。
var errorHints = map[int]string{
	401: "API Key 缺失或無效：請用戶檢查 MCP 配置中的 SEMNEXUS_API_KEY。",
	403: "當前 API Key 權限不足，請告知用戶。",
	404: "參數取值不存在：先調用 list_domains 獲取正確的業務域 code / 主題域 path，數據集用 schema.table。",
	409: "重複或狀態衝突，按錯誤信息告知用戶即可，不要重試。",
	503: "請稍後重試。語義引擎離線期間，可用 search_terms 查找已知名稱或別名。",
	422: "參數格式錯誤：調用 get_usage_guide(topic='parameters') 查看取值約定後重試。",
}

// toolError 把 REST 錯誤轉成帶處理建議的工具錯誤（以 isError 結果返回給模型）。
func (s *server) toolError(err error) error {
	var ae *APIError
	if !errors.As(err, &ae) {
		return err
	}
	if ae.Status == 0 {
		return fmt.Errorf("無法連接 SemNexus（%s）：%s。請告知用戶服務不可用，不要退回到憑常識解釋業務口徑。", s.client.BaseURL(), ae.Detail)
	}
	return fmt.Errorf("SemNexus 返回錯誤 %d：%s。%s", ae.Status, ae.Detail, errorHints[ae.Status])
}

// defaultDomain 未傳 domain 時使用配置的默認業務域。
func (s *server) defaultDomain(domain *string) *string {
	if domain != nil && *domain != "" {
		return domain
	}
	if s.cfg.DefaultDomain != "" {
		d := s.cfg.DefaultDomain
		return &d
	}
	return nil
}

// selectedRelease 優先採用明確的發布，current 依請求的域或預設業務域選擇啟用指針。
func (s *server) selectedRelease(release, domain *string) *string {
	if release != nil || s.cfg.DefaultRelease == "" {
		return release
	}
	ref := s.cfg.DefaultRelease
	if ref == "current" {
		if d := s.defaultDomain(domain); d != nil {
			ref = *d + "@current"
		}
	}
	return &ref
}

// queryDomain 以顯式域為優先。已指定發布時使用其依賴閉包，未固定發布才套用部署的預設域。
func (s *server) queryDomain(domain, release *string) *string {
	if release != nil && *release != "" && (domain == nil || *domain == "") {
		return nil
	}
	return s.defaultDomain(domain)
}

// ---------------- 輸入 schema ----------------

// prop 構造帶描述的屬性 schema；typ 可為 "string"、"integer"、"boolean"、"array"。
func prop(typ, desc string) *jsonschema.Schema {
	return &jsonschema.Schema{Type: typ, Description: desc}
}

// optional 可為 null 的屬性（默認 null），對應 Python 的 `X | None = None`。
func optional(typ, desc string) *jsonschema.Schema {
	return &jsonschema.Schema{Types: []string{typ, "null"}, Description: desc, Default: json.RawMessage("null")}
}

// withDefault 給 schema 設置默認值。
func withDefault(s *jsonschema.Schema, v any) *jsonschema.Schema {
	raw, _ := json.Marshal(v)
	s.Default = raw
	return s
}

// strLen 設置字符串長度約束。
func strLen(s *jsonschema.Schema, lo, hi int) *jsonschema.Schema {
	s.MinLength, s.MaxLength = &lo, &hi
	return s
}

// intRange 設置整數範圍約束（hi < 0 表示無上限）。
func intRange(s *jsonschema.Schema, lo, hi float64) *jsonschema.Schema {
	s.Minimum = &lo
	if hi >= 0 {
		s.Maximum = &hi
	}
	return s
}

// enumOf 設置枚舉取值。
func enumOf(s *jsonschema.Schema, values ...string) *jsonschema.Schema {
	for _, v := range values {
		s.Enum = append(s.Enum, v)
	}
	return s
}

// arrayOf 數組屬性，限定元素類型與項數。
func arrayOf(item, desc string, lo, hi int) *jsonschema.Schema {
	return &jsonschema.Schema{Type: "array", Description: desc, Items: &jsonschema.Schema{Type: item}, MinItems: &lo, MaxItems: &hi}
}

// object 工具的輸入 schema。
func object(props map[string]*jsonschema.Schema, required ...string) *jsonschema.Schema {
	return &jsonschema.Schema{Type: "object", Properties: props, Required: required}
}

const (
	releaseDesc = "語義模型發布引用（如 ecommerce@demo-v1），省略時查目前版本"
	domainDesc  = "業務域 code（如 ecommerce），取自 list_domains。指定發布時可進一步限域，否則省略時用服務端默認域"
	datasetDesc = "數據集 schema.table（如 dw.dws_trade_d）；只返回該表上的綁定"
)

// termTypes 與 domain.TermTypes 保持一致（M5 起新增 attribute / rule）。
var termTypes = []string{"metric", "dimension", "attribute", "dim_value", "entity", "rule", "time_expr", "concept"}

// readOnly / writeSafe 工具註解：只讀；可寫但不破壞、不冪等、封閉世界。
var (
	falseVal  = false
	readOnly  = &sdk.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &falseVal}
	writeSafe = &sdk.ToolAnnotations{DestructiveHint: &falseVal, OpenWorldHint: &falseVal}
)

// ---------------- 工具參數 ----------------

type guideIn struct {
	Topic string `json:"topic"`
}

type normalizeIn struct {
	Release *string `json:"release"`
	Text    string  `json:"text"`
	Domain  *string `json:"domain"`
	Dataset *string `json:"dataset"`
	Verbose bool    `json:"verbose"`
}

type searchIn struct {
	Release  *string `json:"release"`
	Query    string  `json:"query"`
	Domain   *string `json:"domain"`
	Subject  *string `json:"subject"`
	TermType *string `json:"term_type"`
	TopK     int     `json:"top_k"`
}

type resolveIn struct {
	Release *string  `json:"release"`
	Phrases []string `json:"phrases"`
	Domain  *string  `json:"domain"`
	Dataset *string  `json:"dataset"`
}

type termIn struct {
	Release *string `json:"release"`
	TermID  int64   `json:"term_id"`
}

type mappingIn struct {
	Release *string `json:"release"`
	TermIDs []int64 `json:"term_ids"`
	Dataset *string `json:"dataset"`
}

type datasetIn struct {
	Dataset string `json:"dataset"`
}

type feedbackIn struct {
	QueryID       string  `json:"query_id"`
	Accepted      bool    `json:"accepted"`
	EntityIndex   *int64  `json:"entity_index"`
	CorrectTermID *int64  `json:"correct_term_id"`
	Comment       *string `json:"comment"`
}

type aliasIn struct {
	Alias  string  `json:"alias"`
	TermID int64   `json:"term_id"`
	Reason string  `json:"reason"`
	Domain *string `json:"domain"`
}

type extractIn struct {
	Release     *string `json:"release"`
	Text        string  `json:"text"`
	Domain      *string `json:"domain"`
	MinCount    int     `json:"min_count"`
	MaxSegments int     `json:"max_segments"`
}

// ---------------- 註冊 ----------------

// addTool 註冊工具；所有輸出都是 JSON 對象（列表包成 {"result": [...]}，與 Python 版一致）。
func addTool[In any](srv *sdk.Server, t *sdk.Tool, fn func(context.Context, In) (any, error)) {
	sdk.AddTool(srv, t, func(ctx context.Context, _ *sdk.CallToolRequest, in In) (*sdk.CallToolResult, any, error) {
		out, err := fn(ctx, in)
		if err != nil {
			return nil, nil, err
		}
		if list, ok := out.([]any); ok {
			out = map[string]any{"result": list}
		}
		return nil, out, nil
	})
}

// registerTools 註冊查詢、治理和用法指南工具。
func (s *server) registerTools(srv *sdk.Server) {
	addTool(srv, &sdk.Tool{
		Name: "get_usage_guide", Annotations: readOnly,
		Description: "SemNexus 使用指南（入口）。第一次使用 SemNexus、或不確定該調哪個工具 / 怎麼傳參 / 怎麼處理結果時，\n" +
			"先調用本工具。默認返回總覽（必須遵守的規則 + 工具地圖），再按任務讀取對應主題。",
		InputSchema: object(map[string]*jsonschema.Schema{
			"topic": withDefault(enumOf(prop("string", "overview=總覽與工具地圖；normalize=業務問題歸一化；sql=查數寫 SQL；"+
				"api=通過 API 查數；lookup=解釋術語；metamodel=指標與實體模型；curation=詞庫整理；parameters=參數約定與錯誤處理"), Topics...), "overview"),
		}),
	}, func(_ context.Context, in guideIn) (any, error) {
		g := Guides[in.Topic]
		topics := map[string]any{}
		for _, t := range Topics {
			topics[t] = Guides[t].Summary
		}
		return map[string]any{"topic": in.Topic, "title": g.Title, "version": GuideVersion,
			"content": RenderGuide(in.Topic), "available_topics": topics}, nil
	})

	addTool(srv, &sdk.Tool{
		Name: "list_domains", Annotations: readOnly,
		Description: "列出業務域及其主題域樹。\n\n" +
			"何時調用：不確定用戶問題屬於哪個業務域、需要主題域 path、或其他工具返回 404 時。\n" +
			"返回：[{code, name, description, subjects:[{path, name, children}]}]。\n" +
			"下一步：用 code 作為其他工具的 domain 參數，用 path 作為 subject 參數。",
		InputSchema: object(map[string]*jsonschema.Schema{}),
	}, func(ctx context.Context, _ struct{}) (any, error) {
		r, err := s.client.ListDomains(ctx)
		if err != nil {
			return nil, s.toolError(err)
		}
		return shapeDomains(r), nil
	})

	addTool(srv, &sdk.Tool{
		Name: "normalize_text", Annotations: readOnly,
		Description: "把一句話中的業務黑話、縮寫、口語、相對時間轉換為標準術語，並給出數據字段 / 字段取值 / 時間範圍。\n\n" +
			"何時調用：用戶問題涉及業務指標、客戶或商品分層、內部縮寫、相對時間，且你要據此回答、查數或寫 SQL 之前。\n" +
			"返回：query_id、normalized_text、entities[]（index、text、status、confidence、term、resolved、\n" +
			"field_bindings、value_mappings、alternatives）、needs_confirmation、unmatched。\n" +
			"下一步：status=needs_confirmation 必須先問用戶，確認後 submit_feedback；unmatched 不要臆測，請用戶解釋。\n" +
			"完整流程見 get_usage_guide('normalize')。",
		InputSchema: object(map[string]*jsonschema.Schema{
			"release": optional("string", releaseDesc),
			"text":    strLen(prop("string", "用戶原話，原樣傳入，不要改寫 / 翻譯 / 拆句"), 1, 2000),
			"domain":  optional("string", domainDesc),
			"dataset": optional("string", datasetDesc),
			"verbose": withDefault(prop("boolean", "true 返回未裁剪的完整結構，一般不需要"), false),
		}, "text"),
	}, func(ctx context.Context, in normalizeIn) (any, error) {
		in.Release = s.selectedRelease(in.Release, in.Domain)
		r, err := s.client.Normalize(ctx, in.Text, s.queryDomain(in.Domain, in.Release), in.Dataset, in.Release)
		if err != nil {
			return nil, s.toolError(err)
		}
		if in.Verbose {
			return r, nil
		}
		return shapeNormalize(obj(r)), nil
	})

	addTool(srv, &sdk.Tool{
		Name: "search_terms", Annotations: readOnly,
		Description: "混合檢索（詞典 + 全文 + 向量）業務術語。\n\n" +
			"何時調用：解釋某個詞的含義 / 口徑；normalize_text 返回 unmatched 時找相近術語；比較兩個術語。\n" +
			"返回：query_id、hits[]（id、code、name、type、domain、subject、definition、score、aliases、\n" +
			"field_bindings、value_mappings）。score ∈ [0,1]，< 0.5 視為弱相關。\n" +
			"degraded=true 表示引擎暫時無法使用，請依 hint 用已知名稱或別名搜尋。\n" +
			"下一步：需要完整信息時 get_term。回答格式見 get_usage_guide('lookup')。",
		InputSchema: object(map[string]*jsonschema.Schema{
			"release":   optional("string", releaseDesc),
			"query":     strLen(prop("string", "要查的詞或一段描述，如「GMV」「退貨後還算不算業績」"), 1, 512),
			"domain":    optional("string", domainDesc),
			"subject":   optional("string", "主題域 path（如 ecommerce.trade），匹配整棵子樹"),
			"term_type": enumNullable("限定術語類型", termTypes...),
			"top_k":     withDefault(intRange(prop("integer", "返回條數"), 1, 20), 5),
		}, "query"),
	}, func(ctx context.Context, in searchIn) (any, error) {
		in.Release = s.selectedRelease(in.Release, in.Domain)
		p := SearchParams{Release: in.Release, Query: in.Query, Subject: in.Subject, TopK: in.TopK, Include: []string{"bindings", "aliases"}}
		if d := s.queryDomain(in.Domain, in.Release); d != nil {
			p.Domains = []string{*d}
		}
		if in.TermType != nil {
			p.TermTypes = []string{*in.TermType}
		}
		r, err := s.client.Search(ctx, p)
		if err != nil {
			return nil, s.toolError(err)
		}
		return shapeSearch(obj(r)), nil
	})

	addTool(srv, &sdk.Tool{
		Name: "resolve_terms", Annotations: readOnly,
		Description: "批量把詞語解析為最匹配的一個標準術語及其綁定。\n\n" +
			"何時調用：已經明確知道要用哪些指標 / 維度（例如用戶給出了字段清單），只需逐個確認對應術語。\n" +
			"整句話請用 normalize_text，它能處理歧義和時間。\n" +
			"返回：query_id、results[]（phrase、hit 或 null）。",
		InputSchema: object(map[string]*jsonschema.Schema{
			"release": optional("string", releaseDesc),
			"phrases": arrayOf("string", `已切分好的詞語列表，如 ["GMV", "大客"]`, 1, 50),
			"domain":  optional("string", domainDesc),
			"dataset": optional("string", datasetDesc),
		}, "phrases"),
	}, func(ctx context.Context, in resolveIn) (any, error) {
		in.Release = s.selectedRelease(in.Release, in.Domain)
		r, err := s.client.Resolve(ctx, in.Phrases, s.queryDomain(in.Domain, in.Release), in.Dataset, in.Release)
		if err != nil {
			return nil, s.toolError(err)
		}
		rm := obj(r)
		results := []any{}
		for _, x := range arr(rm["results"]) {
			xm := obj(x)
			var hit any
			if truthy(xm["hit"]) {
				hit = shapeHit(obj(xm["hit"]))
			}
			item := map[string]any{"phrase": xm["phrase"], "hit": hit}
			if len(arr(xm["models"])) > 0 {
				item["models"] = xm["models"]
			}
			if truthy(xm["need_confirm"]) {
				item["need_confirm"] = true
				item["clarification"] = xm["clarification"]
			}
			results = append(results, item)
		}
		return clean(map[string]any{"query_id": rm["query_id"], "release": rm["release"], "results": results}), nil
	})

	addTool(srv, &sdk.Tool{
		Name: "get_term", Annotations: readOnly,
		Description: "獲取術語完整信息：定義、口徑、全部已發布別名、字段綁定和值映射。\n\n" +
			"何時調用：search_terms / normalize_text 返回的摘要不夠回答用戶問題時。",
		InputSchema: object(map[string]*jsonschema.Schema{
			"release": optional("string", releaseDesc),
			"term_id": prop("integer", "術語 id，取自其他工具返回的 term.id"),
		}, "term_id"),
	}, func(ctx context.Context, in termIn) (any, error) {
		in.Release = s.selectedRelease(in.Release, nil)
		r, err := s.client.GetTerm(ctx, in.TermID, in.Release)
		if err != nil {
			return nil, s.toolError(err)
		}
		return r, nil
	})

	addTool(srv, &sdk.Tool{Name: "explain_rule", Description: "讀取決策表、分類門檻與套用參數後的解釋。", Annotations: readOnly,
		InputSchema: object(map[string]*jsonschema.Schema{
			"term_id":    intRange(prop("integer", "規則術語 id"), 1, -1),
			"parameters": prop("object", "本次說明使用的參數覆寫，省略時採用宣告的預設值"),
			"release":    optional("string", releaseDesc)}, "term_id")}, func(ctx context.Context, in struct {
		termIn
		Parameters map[string]any `json:"parameters"`
	}) (any, error) {
		out, err := s.client.ExplainRule(ctx, in.TermID, s.selectedRelease(in.Release, nil), in.Parameters)
		if err != nil {
			return nil, s.toolError(err)
		}
		return out, nil
	})

	for _, tool := range []struct {
		name, description string
		read              func(context.Context, int64, *string) (any, error)
	}{
		{"get_semantic_model", "讀取已發布的角色路徑、事實實體與授權分析矩陣。", s.client.SemanticModel},
		{"explain_metric", "展開指標的計算口徑。節點包含原子度量、聚合、派生規則、時間週期、複合公式與已登記綁定。", s.client.ExplainMetric},
		{"get_entity_model", "讀取已發布實體的粒度、屬性、主鍵、實體關係、指標與規則。", s.client.EntityModel},
	} {
		addTool(srv, &sdk.Tool{Name: tool.name, Description: tool.description, Annotations: readOnly,
			InputSchema: object(map[string]*jsonschema.Schema{"term_id": intRange(prop("integer", "術語 id，來自搜尋或歸一化"), 1, -1),
				"release": optional("string", releaseDesc)}, "term_id")}, func(ctx context.Context, in termIn) (any, error) {
			in.Release = s.selectedRelease(in.Release, nil)
			out, err := tool.read(ctx, in.TermID, in.Release)
			if err != nil {
				return nil, s.toolError(err)
			}
			return out, nil
		})
	}

	addTool(srv, &sdk.Tool{
		Name: "get_field_mapping", Annotations: readOnly,
		Description: "取術語在數據集（表或 API）上的字段綁定與值映射。\n\n" +
			"何時調用：歸一化完成、歧義已確認，準備寫 SQL 或調 API，且需要限定到某個數據集時。\n" +
			"返回：[{term_id, field_bindings[{dataset, field, kind, role, expression, filter, location?,\n" +
			"json_path?, api?}], value_mappings[{dataset, field, kind, operator, values, ...}]}]。\n" +
			"kind=table/view 按 get_usage_guide('sql') 寫 SQL；kind=api 按 get_usage_guide('api') 組裝接口調用。\n" +
			"只能使用這裡返回的表 / 接口、字段、表達式和過濾條件。",
		InputSchema: object(map[string]*jsonschema.Schema{
			"release":  optional("string", releaseDesc),
			"term_ids": arrayOf("integer", "術語 id 列表", 1, 100),
			"dataset":  optional("string", datasetDesc),
		}, "term_ids"),
	}, func(ctx context.Context, in mappingIn) (any, error) {
		in.Release = s.selectedRelease(in.Release, nil)
		r, err := s.client.LookupBindings(ctx, in.TermIDs, in.Dataset, in.Release)
		if err != nil {
			return nil, s.toolError(err)
		}
		rows := []any{}
		for _, x := range arr(r) {
			xm := obj(x)
			rows = append(rows, clean(map[string]any{
				"release": xm["release"], "spec": xm["spec"], "term_id": xm["term_id"],
				"field_bindings": shapeList(xm["field_bindings"], shapeFieldBinding),
				"value_mappings": shapeList(xm["value_mappings"], shapeValueMapping),
			}))
		}
		return rows, nil
	})

	addTool(srv, &sdk.Tool{
		Name: "get_dataset", Annotations: readOnly,
		Description: "查看一個數據集的結構：表的全部列（類型、主鍵、註釋），或 API 的方法、路徑、參數與響應字段。\n\n" +
			"何時調用：寫 SQL 需要綁定之外的關聯鍵 / 分區字段；調 API 前確認必填參數、枚舉值和響應路徑。\n" +
			"返回：{ref, kind, description, api?{method, path, base_url, auth_mode?, auth?,\n" +
			"request_content_type?, response_types?}, fields[{name, type, description,\n" +
			"location?, json_path?, required?, primary_key?, enum?}]}。只包含當前仍存在的字段。\n" +
			"注意：表結構僅用於組裝查詢；業務概念必須通過綁定確定，不要從列名猜測口徑。",
		InputSchema: object(map[string]*jsonschema.Schema{
			"dataset": prop("string", "數據集引用，直接使用綁定返回的 dataset 值，如 demo_dw:dw.dws_trade_d "+
				"或 trade_api:getTradeStats"),
		}, "dataset"),
	}, func(ctx context.Context, in datasetIn) (any, error) {
		r, err := s.client.GetDataset(ctx, in.Dataset)
		if err != nil {
			return nil, s.toolError(err)
		}
		return shapeDataset(obj(r)), nil
	})

	addTool(srv, &sdk.Tool{
		Name: "submit_feedback", Annotations: writeSafe,
		Description: "記錄用戶對解析結果的確認或糾正，用於改進詞庫排序。\n\n" +
			"何時調用：僅在用戶明確確認或糾正之後。不要在用戶沒表態時調用。\n" +
			"效果：糾正時自動生成一條「原話 → 正確術語」的待審別名建議，不會立即改變詞庫。\n" +
			"返回：{id, suggestion_id}。",
		InputSchema: object(map[string]*jsonschema.Schema{
			"query_id":        prop("string", "normalize_text / search_terms / resolve_terms 返回的 query_id"),
			"accepted":        prop("boolean", "true=用戶認可原結果；false=用戶糾正了結果"),
			"entity_index":    optional("integer", "normalize_text 結果中被確認 / 糾正的 entities[].index"),
			"correct_term_id": optional("integer", "糾正時用戶選中的正確術語 id（通常來自 alternatives）"),
			"comment":         optional("string", "用戶的補充說明"),
		}, "query_id", "accepted"),
	}, func(ctx context.Context, in feedbackIn) (any, error) {
		r, err := s.client.Feedback(ctx, in.QueryID, in.Accepted, in.EntityIndex, in.CorrectTermID, in.Comment)
		if err != nil {
			return nil, s.toolError(err)
		}
		return r, nil
	})

	addTool(srv, &sdk.Tool{
		Name: "suggest_alias", Annotations: writeSafe,
		Description: "提交「黑話 → 標準術語」的別名建議，進入人工審核隊列，**審核通過前不生效**。\n\n" +
			"何時調用：用戶明確解釋了某個詞的含義且能對應到已有術語時。不要憑猜測提交。\n" +
			"調用後告訴用戶「已提交審核，通過後生效」。返回建議記錄（含 status=pending）。",
		InputSchema: object(map[string]*jsonschema.Schema{
			"alias":   strLen(prop("string", "用戶使用的黑話 / 口語原文"), 1, 256),
			"term_id": prop("integer", "它對應的已有標準術語 id"),
			"reason":  prop("string", "依據：用戶的原話解釋或文檔例句"),
			"domain":  optional("string", "僅在某業務域內成立時填寫該域 code；通用叫法留空"),
		}, "alias", "term_id", "reason"),
	}, func(ctx context.Context, in aliasIn) (any, error) {
		r, err := s.client.SuggestAlias(ctx, in.Alias, in.TermID, in.Domain, &in.Reason)
		if err != nil {
			return nil, s.toolError(err)
		}
		return r, nil
	})

	addTool(srv, &sdk.Tool{
		Name: "extract_glossary_candidates", Annotations: readOnly,
		Description: "從長文本中挖掘詞庫未登記的黑話 / 術語候選（詞庫整理用）。\n\n" +
			"何時調用：用戶要求「整理這份文檔裡的業務術語 / 黑話」「把這些說法補進詞庫」。\n" +
			"返回：candidates[]（text、count、example、nearest 最相近的已有術語及得分）、segments_analyzed、truncated。\n" +
			"下一步：按 get_usage_guide('curation') 逐條與用戶確認，不要直接批量提交。",
		InputSchema: object(map[string]*jsonschema.Schema{
			"release":      optional("string", releaseDesc),
			"text":         strLen(prop("string", "文檔 / 會議紀要 / 聊天記錄全文"), 2, 200_000),
			"domain":       optional("string", domainDesc),
			"min_count":    withDefault(intRange(prop("integer", "至少出現幾次才作為候選"), 1, -1), 1),
			"max_segments": withDefault(intRange(prop("integer", "最多分析的句子數"), 1, 500), 200),
		}, "text"),
	}, func(ctx context.Context, in extractIn) (any, error) {
		in.Release = s.selectedRelease(in.Release, in.Domain)
		r, err := s.extractCandidates(ctx, in.Text, s.queryDomain(in.Domain, in.Release), in.MinCount, in.MaxSegments, in.Release)
		if err != nil {
			return nil, s.toolError(err)
		}
		return r, nil
	})
}

// enumNullable 可為 null 的枚舉屬性。
func enumNullable(desc string, values ...string) *jsonschema.Schema {
	s := &jsonschema.Schema{Types: []string{"string", "null"}, Description: desc, Default: json.RawMessage("null")}
	for _, v := range values {
		s.Enum = append(s.Enum, v)
	}
	s.Enum = append(s.Enum, nil)
	return s
}

// ---------------- 詞庫候選挖掘 ----------------

// sentenceSplit 按句末標點與換行切句。
var sentenceSplit = regexp.MustCompile(`[。！？!?\n；;]`)

// truncateRunes 按字符（而非字節）截斷。
func truncateRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

// extractCandidates 逐句歸一化統計未識別片段，為出現次數足夠的片段查找最相近的已有術語，
// 並保留每筆搜尋的降級狀態。排序與 Python Counter.most_common 一致：次數降序、同次數按首次出現。
func (s *server) extractCandidates(ctx context.Context, text string, domain *string, minCount, maxSegments int, release *string) (map[string]any, error) {
	var segments []string
	for _, seg := range sentenceSplit.Split(text, -1) {
		if seg = strings.TrimSpace(seg); utf8.RuneCountInString(seg) >= 2 {
			segments = append(segments, seg)
		}
	}
	analyzed := segments
	if len(analyzed) > maxSegments {
		analyzed = analyzed[:maxSegments]
	}
	counts := map[string]int{}
	examples := map[string]string{}
	var order []string
	for _, seg := range analyzed {
		r, err := s.client.Normalize(ctx, truncateRunes(seg, 2000), domain, nil, release)
		if err != nil {
			return nil, err
		}
		for _, u := range arr(obj(r)["unmatched"]) {
			w, _ := obj(u)["text"].(string)
			if _, seen := counts[w]; !seen {
				order = append(order, w)
				examples[w] = seg
			}
			counts[w]++
		}
	}
	sort.SliceStable(order, func(i, j int) bool { return counts[order[i]] > counts[order[j]] })
	if len(order) > 50 {
		order = order[:50]
	}
	candidates := []any{}
	for _, w := range order {
		n := counts[w]
		if n < minCount {
			continue
		}
		p := SearchParams{Release: release, Query: w, TopK: 1}
		if domain != nil {
			p.Domains = []string{*domain}
		}
		resp, err := s.client.Search(ctx, p)
		if err != nil {
			return nil, err
		}
		rm := obj(resp)
		var nearest any
		if hits := arr(rm["hits"]); len(hits) > 0 {
			h := obj(hits[0])
			t := obj(h["term"])
			nearest = map[string]any{"id": t["id"], "name": t["name"], "domain": t["domain"], "score": h["score"]}
		}
		c := map[string]any{"text": w, "count": n, "example": truncateRunes(examples[w], 80), "nearest": nearest}
		for k, v := range searchStatus(rm) {
			c[k] = v
		}
		candidates = append(candidates, c)
	}
	return map[string]any{
		"segments_analyzed": len(analyzed),
		"truncated":         len(segments) > len(analyzed),
		"candidates":        candidates,
		"next_step":         "按 get_usage_guide('curation') 的流程逐條與用戶確認後再提交 suggest_alias。",
	}, nil
}
