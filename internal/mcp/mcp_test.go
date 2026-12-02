package mcp

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// MCP 契約測試：用 httptest 模擬 REST 後端，經內存傳輸以真實 MCP 協議調用。
// 同時校驗「厚 MCP / 薄 Skill」：指南引用的工具必須存在、Skill 只能是入口說明。

// recorded 是假後端記錄的一次請求。
type recorded struct {
	Method, Path string
	Query        map[string][]string
	Body         map[string]any
}

// backend 假 REST 後端：handler 返回 (狀態碼, JSON 響應)，同時記錄所有請求。
type backend struct {
	mu    sync.Mutex
	calls []recorded
}

func (b *backend) list() []recorded {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.calls)
}

// connect 啟動假後端與 MCP Server，返回已初始化的客戶端會話。
func connect(t *testing.T, handler func(r recorded) (int, any), defaultDomain string) (*sdk.ClientSession, *backend) {
	t.Helper()
	b := &backend{}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := recorded{Method: r.Method, Path: strings.TrimPrefix(r.URL.Path, "/api/v1"), Query: r.URL.Query()}
		if raw, _ := io.ReadAll(r.Body); len(raw) > 0 {
			_ = json.Unmarshal(raw, &rec.Body)
		}
		b.mu.Lock()
		b.calls = append(b.calls, rec)
		b.mu.Unlock()
		status, body := handler(rec)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}))
	t.Cleanup(api.Close)
	return connectTo(t, Config{BaseURL: api.URL + "/api/v1", APIKey: "k", DefaultDomain: defaultDomain}), b
}

// connectTo 以內存傳輸連接指定配置的 MCP Server。
func connectTo(t *testing.T, cfg Config) *sdk.ClientSession {
	t.Helper()
	ctx := context.Background()
	ct, st := sdk.NewInMemoryTransports()
	if _, err := NewServer(cfg, nil).Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

// noBackend 指南類用例不應訪問後端。
func noBackend(recorded) (int, any) { return 500, map[string]any{"detail": "should not be called"} }

// call 調用工具並返回結構化結果；期望成功。
func call(t *testing.T, cs *sdk.ClientSession, name string, args map[string]any) map[string]any {
	t.Helper()
	res := callRaw(t, cs, name, args)
	if res.IsError {
		t.Fatalf("%s 返回錯誤：%s", name, text(res))
	}
	var out map[string]any
	raw, _ := json.Marshal(res.StructuredContent)
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("%s 的結構化結果不是對象：%s", name, raw)
	}
	return out
}

// callRaw 調用工具並返回原始結果。
func callRaw(t *testing.T, cs *sdk.ClientSession, name string, args map[string]any) *sdk.CallToolResult {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return res
}

// text 取工具結果的第一段文本。
func text(res *sdk.CallToolResult) string {
	if len(res.Content) == 0 {
		return ""
	}
	if tc, ok := res.Content[0].(*sdk.TextContent); ok {
		return tc.Text
	}
	return ""
}

// toolNames 列出全部工具名。
func toolNames(t *testing.T, cs *sdk.ClientSession) map[string]*sdk.Tool {
	t.Helper()
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]*sdk.Tool{}
	for _, tool := range res.Tools {
		out[tool.Name] = tool
	}
	return out
}

var normalizeResp = map[string]any{
	"query_id":        "00000000-0000-0000-0000-000000000001",
	"normalized_text": "上月高价值客户的成交总额掉了多少",
	"entities": []any{map[string]any{
		"index": 0, "span": []any{3, 5}, "text": "大客", "method": "alias_exact",
		"status": "needs_confirmation", "confidence": 0.8,
		"term": map[string]any{"id": 11, "code": "high_value_customer", "name": "高价值客户", "type": "dim_value",
			"domain": "ecommerce", "subject": nil, "definition": "VIP3 及以上"},
		"resolved": nil, "field_bindings": []any{},
		"value_mappings": []any{map[string]any{"id": 1, "term_id": 11, "dataset": "dw.dim_customer",
			"field": "customer_level", "operator": "in", "values": []any{"VIP3"}, "display": nil}},
		"alternatives": []any{map[string]any{"term": map[string]any{"id": 12, "code": "key_account", "name": "大客户",
			"type": "dim_value", "domain": "b2b"}, "score": 0.7}},
	}},
	"needs_confirmation": []any{0},
	"unmatched":          []any{map[string]any{"span": []any{9, 13}, "text": "掉了多少"}},
	"took_ms":            3,
}

// router 通用假後端：歸一化成功、建議 403、其他 404。
func router(r recorded) (int, any) {
	switch {
	case strings.HasSuffix(r.Path, "/normalize"):
		return 200, normalizeResp
	case strings.HasSuffix(r.Path, "/suggestions"):
		return 403, map[string]any{"detail": "nope"}
	}
	return 404, map[string]any{"detail": "業務域不存在：x"}
}

var allTools = []string{"get_usage_guide", "list_domains", "normalize_text", "search_terms", "resolve_terms",
	"get_term", "explain_metric", "explain_rule", "get_semantic_model", "query_metric", "get_entity_model", "get_field_mapping", "get_dataset", "submit_feedback", "suggest_alias", "extract_glossary_candidates"}

func TestToolsRegistered(t *testing.T) {
	cs, _ := connect(t, router, "ecommerce")
	tools := toolNames(t, cs)
	got := make([]string, 0, len(tools))
	for n := range tools {
		got = append(got, n)
	}
	slices.Sort(got)
	want := slices.Sorted(slices.Values(allTools))
	if !slices.Equal(got, want) {
		t.Fatalf("工具不一致：%v", got)
	}
	if !tools["normalize_text"].Annotations.ReadOnlyHint || tools["suggest_alias"].Annotations.ReadOnlyHint {
		t.Fatal("只讀註解錯誤")
	}
	// 參數描述齊全：每個工具的每個參數都要有 description，Agent 才知道怎麼傳
	for name, tool := range tools {
		raw, _ := json.Marshal(tool.InputSchema)
		var schema struct {
			Properties map[string]struct {
				Description string `json:"description"`
			} `json:"properties"`
		}
		_ = json.Unmarshal(raw, &schema)
		for p, s := range schema.Properties {
			if s.Description == "" {
				t.Errorf("%s.%s 缺少參數描述", name, p)
			}
		}
	}
}

func TestNormalizeShapedAndDefaultDomain(t *testing.T) {
	cs, b := connect(t, router, "ecommerce")
	data := call(t, cs, "normalize_text", map[string]any{"text": "上个月大客的GMV掉了多少"})
	if !reflectEqual(data["needs_confirmation"], []any{0.0}) || !reflectEqual(data["unmatched"], []any{"掉了多少"}) {
		t.Fatalf("結果不符：%v", data)
	}
	ent := data["entities"].([]any)[0].(map[string]any)
	if ent["alternatives"].([]any)[0].(map[string]any)["code"] != "key_account" {
		t.Fatalf("候選錯誤：%v", ent)
	}
	if _, ok := ent["span"]; ok {
		t.Fatal("span 應被裁剪")
	}
	if b.list()[0].Body["domain"] != "ecommerce" {
		t.Fatalf("未使用默認業務域：%v", b.list()[0].Body)
	}
}

func TestErrorHint(t *testing.T) {
	cs, _ := connect(t, router, "ecommerce")
	res := callRaw(t, cs, "suggest_alias", map[string]any{"alias": "x", "term_id": 1, "reason": "r"})
	if !res.IsError || !strings.Contains(text(res), "403") {
		t.Fatalf("應返回 403 提示：%s", text(res))
	}
	res = callRaw(t, cs, "search_terms", map[string]any{"query": "gmv", "domain": "x"})
	if !res.IsError || !strings.Contains(text(res), "list_domains") {
		t.Fatalf("404 應提示 list_domains：%s", text(res))
	}
}

func TestConnectionError(t *testing.T) {
	cs := connectTo(t, Config{BaseURL: "http://127.0.0.1:1/api/v1", APIKey: "k"})
	res := callRaw(t, cs, "list_domains", map[string]any{})
	if !res.IsError || !strings.Contains(text(res), "無法連接 SemNexus") {
		t.Fatalf("應提示無法連接：%s", text(res))
	}
}

func TestExtractGlossaryCandidates(t *testing.T) {
	cs, _ := connect(t, func(r recorded) (int, any) {
		switch {
		case strings.HasSuffix(r.Path, "/normalize"):
			unmatched := []any{}
			if strings.Contains(r.Body["text"].(string), "动销") {
				unmatched = []any{map[string]any{"span": []any{0, 2}, "text": "动销"}}
			}
			return 200, map[string]any{"query_id": "q", "normalized_text": "", "entities": []any{},
				"needs_confirmation": []any{}, "unmatched": unmatched}
		case strings.HasSuffix(r.Path, "/search"):
			return 200, map[string]any{"degraded": true, "query_id": "q", "took_ms": 1, "hits": []any{
				map[string]any{"term": map[string]any{"id": 5, "code": "sell_through", "name": "动销率",
					"type": "metric", "domain": "ecommerce"}, "score": 0.8}}}
		}
		return 404, map[string]any{"detail": "x"}
	}, "ecommerce")
	data := call(t, cs, "extract_glossary_candidates", map[string]any{"text": "本周动销不好。动销要抓紧！其他都正常"})
	if data["segments_analyzed"] != 3.0 {
		t.Fatalf("句數錯誤：%v", data["segments_analyzed"])
	}
	c := data["candidates"].([]any)[0].(map[string]any)
	if c["text"] != "动销" || c["count"] != 2.0 || c["nearest"].(map[string]any)["name"] != "动销率" {
		t.Fatalf("候選錯誤：%v", c)
	}
	if c["degraded"] != true || !strings.Contains(c["hint"].(string), "別名") {
		t.Fatalf("缺少降級提示：%v", c)
	}
}

func TestAPIBindingShapingAndGetDataset(t *testing.T) {
	target := map[string]any{"dataset": "getTradeStats", "dataset_ref": "trade_api:getTradeStats", "data_source": "trade_api",
		"dataset_kind": "api", "field": "response.data.gmv", "location": "response", "json_path": "$.data.gmv",
		"data_type": "number", "api": map[string]any{"method": "GET", "path": "/v1/trade/stats"}}
	table := map[string]any{"dataset": "dw.t", "dataset_ref": "dw_pg:dw.t", "dataset_kind": "table", "field": "gmv_amt",
		"location": "column", "json_path": nil, "api": nil}
	merge := func(a, b map[string]any) map[string]any {
		out := map[string]any{}
		for k, v := range a {
			out[k] = v
		}
		for k, v := range b {
			out[k] = v
		}
		return out
	}
	cs, b := connect(t, func(r recorded) (int, any) {
		switch {
		case strings.HasSuffix(r.Path, "/bindings/lookup"):
			return 200, []any{map[string]any{"term_id": 1, "value_mappings": []any{}, "field_bindings": []any{
				merge(target, map[string]any{"id": 1, "term_id": 1, "role": "metric", "expression": nil, "filter": nil, "is_primary": false}),
				merge(merge(target, table), map[string]any{"id": 2, "term_id": 1, "role": "metric", "expression": "SUM(gmv_amt)", "filter": nil, "is_primary": true}),
			}}}
		case strings.Contains(r.Path, "/datasets/"):
			return 200, map[string]any{"id": 1, "ref": "trade_api:getTradeStats", "name": "getTradeStats", "kind": "api",
				"data_source": "trade_api", "description": "交易统计", "sync_state": "active",
				"props": map[string]any{"method": "GET", "path": "/v1/trade/stats", "base_url": "https://x"},
				"fields": []any{map[string]any{"id": 1, "name": "query.start_date", "data_type": "string(date)", "description": nil,
					"location": "query", "json_path": nil, "required": true, "props": map[string]any{}, "sync_state": "active"}}}
		}
		return 404, map[string]any{"detail": "x"}
	}, "ecommerce")
	rows := call(t, cs, "get_field_mapping", map[string]any{"term_ids": []any{1}})["result"].([]any)
	fbs := rows[0].(map[string]any)["field_bindings"].([]any)
	api, tbl := fbs[0].(map[string]any), fbs[1].(map[string]any)
	want := map[string]any{"dataset": "trade_api:getTradeStats", "field": "response.data.gmv", "kind": "api", "location": "response",
		"json_path": "$.data.gmv", "api": map[string]any{"method": "GET", "path": "/v1/trade/stats"}, "role": "metric"}
	if !reflectEqual(api, want) {
		t.Fatalf("API 綁定裁剪錯誤：%v", api)
	}
	if _, ok := tbl["location"]; ok || tbl["kind"] != "table" {
		t.Fatalf("表綁定不應帶 location：%v", tbl)
	}
	ds := call(t, cs, "get_dataset", map[string]any{"dataset": "trade_api:getTradeStats"})
	if ds["api"].(map[string]any)["method"] != "GET" {
		t.Fatalf("缺少 api：%v", ds)
	}
	wantField := map[string]any{"name": "query.start_date", "type": "string(date)", "location": "query", "required": true}
	if !reflectEqual(ds["fields"].([]any)[0], wantField) {
		t.Fatalf("字段裁剪錯誤：%v", ds["fields"])
	}
	for _, r := range b.list() {
		if strings.Contains(r.Path, "/datasets/") && r.Query["include_missing"][0] != "false" {
			t.Fatal("get_dataset 應只取當前存在的字段")
		}
	}
}

func TestDegradedSearch(t *testing.T) {
	cs, _ := connect(t, func(recorded) (int, any) {
		return 200, map[string]any{"query_id": "q", "degraded": true, "hits": []any{}}
	}, "ecommerce")
	out := call(t, cs, "search_terms", map[string]any{"query": "gmv"})
	if out["degraded"] != true || out["query_id"] != "q" || len(out["hits"].([]any)) != 0 || !strings.Contains(out["hint"].(string), "別名") {
		t.Fatalf("降級結果不符：%v", out)
	}
}

func TestInvalidArgumentsRejected(t *testing.T) {
	cs, b := connect(t, router, "ecommerce")
	if _, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: "search_terms",
		Arguments: map[string]any{"query": "gmv", "top_k": 99}}); err == nil {
		t.Fatal("top_k 超出範圍應被拒絕")
	}
	if len(b.list()) != 0 {
		t.Fatal("參數無效時不應訪問後端")
	}
}

// ---------------- 指南與 Skill ----------------

func TestGuidesReferenceOnlyRealTools(t *testing.T) {
	cs, _ := connect(t, noBackend, "")
	tools := toolNames(t, cs)
	called := regexp.MustCompile(`\b([a-z][a-z_]+)\(`)
	for topic, g := range Guides {
		for _, m := range called.FindAllStringSubmatch(g.Body, -1) {
			if _, ok := tools[m[1]]; !ok {
				t.Errorf("指南 %s 引用了不存在的工具：%s", topic, m[1])
			}
		}
	}
	overview := map[string]bool{}
	for _, m := range regexp.MustCompile("`([a-z_]+)`").FindAllStringSubmatch(Guides["overview"].Body, -1) {
		overview[m[1]] = true
	}
	for name := range tools {
		if !overview[name] {
			t.Errorf("總覽工具地圖缺少：%s", name)
		}
	}
}

func TestGuideToolAndResource(t *testing.T) {
	cs, b := connect(t, noBackend, "")
	data := call(t, cs, "get_usage_guide", map[string]any{})
	if data["topic"] != "overview" || len(data["available_topics"].(map[string]any)) != len(Topics) {
		t.Fatalf("默認主題錯誤：%v", data["topic"])
	}
	for _, topic := range Topics {
		r := call(t, cs, "get_usage_guide", map[string]any{"topic": topic})
		if !strings.Contains(r["content"].(string), Guides[topic].Title) {
			t.Errorf("主題 %s 內容缺少標題", topic)
		}
	}
	res, err := cs.ReadResource(context.Background(), &sdk.ReadResourceParams{URI: "semnexus://guide/sql"})
	if err != nil || !strings.Contains(res.Contents[0].Text, "query_metric") {
		t.Fatalf("指南資源錯誤：%v", err)
	}
	if len(b.list()) != 0 {
		t.Fatal("指南完全在 MCP 本地，不應訪問後端")
	}
}

func TestPromptsAndInstructions(t *testing.T) {
	cs, _ := connect(t, noBackend, "")
	res, err := cs.ListPrompts(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, p := range res.Prompts {
		names[p.Name] = true
	}
	for _, n := range []string{"answer_business_question", "write_sql", "query_via_api", "explain_term", "curate_glossary", "clarify_ambiguity"} {
		if !names[n] {
			t.Errorf("缺少 prompt：%s", n)
		}
	}
	got, err := cs.GetPrompt(context.Background(), &sdk.GetPromptParams{Name: "write_sql", Arguments: map[string]string{"question": "GMV"}})
	if err != nil || !strings.Contains(got.Messages[0].Content.(*sdk.TextContent).Text, "query_metric") {
		t.Fatalf("write_sql prompt 錯誤：%v", err)
	}
	if !strings.Contains(ServerInstructions, "get_usage_guide") || !strings.Contains(cs.InitializeResult().Instructions, "get_usage_guide") {
		t.Fatal("server instructions 應指向 get_usage_guide")
	}
}

func TestSkillIsThin(t *testing.T) {
	cs, _ := connect(t, noBackend, "")
	tools := toolNames(t, cs)
	skills := filepath.Join("..", "..", "skills")
	entries, err := os.ReadDir(skills)
	if err != nil {
		t.Fatal(err)
	}
	var dirs []string
	for _, e := range entries {
		if e.IsDir() {
			dirs = append(dirs, e.Name())
		}
	}
	if !slices.Equal(dirs, []string{"semnexus"}) {
		t.Fatalf("只保留一個入口 Skill：%v", dirs)
	}
	var files []string
	_ = filepath.WalkDir(skills, func(p string, d os.DirEntry, _ error) error {
		if !d.IsDir() && d.Name() != ".DS_Store" {
			rel, _ := filepath.Rel(skills, p)
			files = append(files, filepath.ToSlash(rel))
		}
		return nil
	})
	if !slices.Equal(files, []string{"semnexus/SKILL.md"}) {
		t.Fatalf("Skill 不應包含腳本或參考資料：%v", files)
	}
	raw, _ := os.ReadFile(filepath.Join(skills, "semnexus", "SKILL.md"))
	text := string(raw)
	if !regexp.MustCompile(`^---\nname: semnexus\ndescription: .+\n---\n`).MatchString(text) {
		t.Fatal("SKILL.md frontmatter 格式錯誤")
	}
	for _, m := range regexp.MustCompile("`([a-z_]+)`").FindAllStringSubmatch(text, -1) {
		if _, ok := tools[m[1]]; ok && m[1] != "get_usage_guide" {
			t.Errorf("Skill 只能引用入口工具，實際引用：%s", m[1])
		}
	}
	if n := len(strings.Split(strings.TrimRight(text, "\n"), "\n")); n > 30 {
		t.Fatalf("Skill 過長：%d 行", n)
	}
}

// reflectEqual 以 JSON 形式比較兩個值（忽略數字類型差異與鍵順序）。
func reflectEqual(a, b any) bool {
	ra, _ := json.Marshal(a)
	rb, _ := json.Marshal(b)
	var va, vb any
	_ = json.Unmarshal(ra, &va)
	_ = json.Unmarshal(rb, &vb)
	x, _ := json.Marshal(va)
	y, _ := json.Marshal(vb)
	return string(x) == string(y)
}

// TestModelConsumers 驗證工具把發布引用傳給 REST，並在精簡回應中保留可用維度與指標類型。
func TestModelConsumers(t *testing.T) {
	const release = "ecommerce@demo-v1"
	spec := map[string]any{"kind": "derived", "dimensions": []any{"order.status"}}
	term := map[string]any{"id": 1, "spec": spec}
	hit := map[string]any{"term": term}
	cs, b := connect(t, func(r recorded) (int, any) {
		switch r.Path {
		case "/search":
			return 200, map[string]any{"hits": []any{hit}, "release": release}
		case "/resolve":
			return 200, map[string]any{"results": []any{map[string]any{"hit": hit}}, "release": release}
		case "/normalize":
			return 200, map[string]any{"entities": []any{hit}, "release": release}
		case "/bindings/lookup":
			return 200, []any{map[string]any{"spec": spec, "release": release}}
		default:
			return 200, map[string]any{"release": release}
		}
	}, "another_domain")
	for _, tc := range []struct {
		name, path string
		args       map[string]any
	}{
		{"get_term", "/terms/1/context", map[string]any{"term_id": 1}}, {"explain_metric", "/metrics/1/explain", map[string]any{"term_id": 1}},
		{"get_entity_model", "/entities/1/model", map[string]any{"term_id": 1}}, {"search_terms", "/search", map[string]any{"query": "GMV"}},
		{"resolve_terms", "/resolve", map[string]any{"phrases": []string{"GMV"}}}, {"normalize_text", "/normalize", map[string]any{"text": "GMV"}},
		{"get_field_mapping", "/bindings/lookup", map[string]any{"term_ids": []int64{1}}},
	} {
		tc.args["release"] = release
		out := call(t, cs, tc.name, tc.args)
		calls := b.list()
		last := calls[len(calls)-1]
		if last.Path != tc.path {
			t.Fatalf("%s 路徑錯誤：%s", tc.name, last.Path)
		}
		if last.Body["domain"] != nil || last.Body["domains"] != nil {
			t.Fatalf("%s 的發布被部署預設域排除", tc.name)
		}
		if last.Method == "GET" {
			if !slices.Contains(last.Query["release"], release) || out["release"] != release {
				t.Fatalf("%s 未固定發布", tc.name)
			}
		} else {
			raw, _ := json.Marshal(out)
			if last.Body["release"] != release || !strings.Contains(string(raw), release) || !strings.Contains(string(raw), "order.status") {
				t.Fatalf("%s 遺失發布或摘要：%s", tc.name, raw)
			}
		}
	}
}
