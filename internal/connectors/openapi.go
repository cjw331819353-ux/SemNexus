package connectors

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
)

// OpenAPI 3.x 數據源：每個 operation 解析為一個 kind=api 的數據集（與 Python 版規則一致）。
//
// 字段命名 <location>.<路徑>，保證同一接口內唯一：
//
//	query.customer_level   path.shop_id   body.filters.level   response.data.items[].gmv
//
// json_path 為字段在請求體 / 響應體中的 JSONPath（$.data.items[*].gmv）。
//
// config：
//
//	spec:          內聯 OpenAPI 文檔（對象）
//	spec_url:      文件網址或相對於 base_url 的路徑，預設 openapi.json
//	base_url:      覆蓋文件中的 servers[0].url，也可用於解析文件路徑
//	headers:       拉取文件用的 Header，敏感值使用 env:VAR；credential_ref 可提供 Bearer Token
//	include_tags:  ["trade"]         只導入這些 tag 的接口
//	include_paths: ["/v1/trade/*"]   只導入匹配的路徑
//	max_depth:     6                 請求 / 響應體展開的最大深度

var (
	methods   = []string{"get", "post", "put", "patch", "delete", "head", "options"}
	jsonTypes = []string{"application/json", "application/*+json", "*/*"}
	slugRe    = regexp.MustCompile(`[^0-9a-zA-Z]+`)
)

// OpenAPIConnector 解析 OpenAPI 文檔。spec 為已解析的內聯文檔（可為 nil，此時從 spec_url 拉取）。
type OpenAPIConnector struct {
	spec          *omap
	config        *omap
	docURL        string
	headers       http.Header
	headerSecrets []string
	auth          *tokenRequest
	client        *http.Client
}

// NewOpenAPI 構造 OpenAPI 連接器。configJSON 是數據源 config 的原始 JSON（保留鍵順序）。
func NewOpenAPI(configJSON []byte, token string) (*OpenAPIConnector, error) {
	v, err := decodeOrderedJSON(configJSON)
	if err != nil {
		return nil, Errorf("config 不是合法的 JSON：%v", err)
	}
	cfg := asMap(v)
	if cfg == nil {
		cfg = newOmap()
	}
	spec := asMap(cfg.val("spec"))
	if entries, manual := cfg.get("endpoints"); manual {
		spec, err = manualSpec(plain(entries), cfg.val("base_url"), cfg.val("spec") != nil || cfg.val("spec_url") != nil)
		if err != nil {
			return nil, err
		}
	}
	doc, err := readDocumentConfig(spec.len() > 0, cfg.val("spec_url"), cfg.val("base_url"), plain(cfg.val("headers")), plain(cfg.val("auth")), token != "")
	if err != nil {
		return nil, err
	}
	if token != "" {
		doc.headers.Set("Authorization", "Bearer "+token)
	}
	c := &OpenAPIConnector{spec: spec, config: cfg, docURL: doc.url, auth: doc.auth, headers: doc.headers,
		client: &http.Client{Timeout: 15 * time.Second, CheckRedirect: doc.checkRedirect}}
	if doc.url != "" {
		c.headers, c.headerSecrets, err = requestHeaders(doc.headers)
	}
	return c, err
}

// load 返回內聯文檔，或從 spec_url 拉取並解析（YAML 是 JSON 的超集）。
func (c *OpenAPIConnector) load(ctx context.Context, headers http.Header) (*omap, error) {
	if c.spec.len() > 0 {
		return c.spec, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.docURL, nil)
	if err != nil {
		return nil, Errorf("拉取 OpenAPI 文檔失敗：%v", err)
	}
	req.Header = headers
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, Errorf("拉取 OpenAPI 文檔失敗：%v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, Errorf("拉取 OpenAPI 文檔失敗：HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 20<<20))
	if err != nil {
		return nil, Errorf("拉取 OpenAPI 文檔失敗：%v", err)
	}
	doc, err := decodeOrderedYAML(raw)
	if err != nil {
		return nil, Errorf("OpenAPI 文檔不是合法的 JSON / YAML：%v", err)
	}
	spec := asMap(doc)
	if spec == nil {
		return nil, Errorf("OpenAPI 文檔格式錯誤")
	}
	return spec, nil
}

// discover 在每次受保護的文件請求前取證；測試模式也驗證僅供業務接口使用的認證設定。
func (c *OpenAPIConnector) discover(ctx context.Context, test bool) (*omap, []DatasetSpec, error) {
	headers := c.headers.Clone()
	var token string
	if c.auth != nil && (test || (c.docURL != "" && c.auth.UseForSpec)) {
		var err error
		token, err = c.auth.acquire(ctx)
		if err != nil {
			return nil, nil, err
		}
		if c.docURL != "" && c.auth.UseForSpec {
			headers.Set(c.auth.Header, strings.TrimSpace(c.auth.Scheme+" "+token))
		}
	}
	spec, err := c.load(ctx, headers)
	if err != nil {
		return nil, nil, Errorf("%s", Redact(err.Error(), token))
	}
	specs, err := ParseOpenAPI(spec, c.config)
	if err != nil {
		return nil, nil, Errorf("%s", Redact(err.Error(), token))
	}
	if c.auth != nil {
		for i := range specs {
			if specs[i].Props["auth_mode"] != "none" {
				specs[i].Props["auth"] = c.auth.hint()
			}
		}
	}
	return spec, specs, nil
}

// Test 驗證共用 Header 引用及取證設定。手動與內聯來源也檢查實際 Header，只在記憶體讀取規格。
func (c *OpenAPIConnector) Test(ctx context.Context) (map[string]any, error) {
	if c.docURL == "" {
		if _, _, err := requestHeaders(c.headers); err != nil {
			return nil, err
		}
	}
	spec, specs, err := c.discover(ctx, true)
	if err != nil {
		return nil, err
	}
	info := asMap(spec.val("info"))
	return map[string]any{"openapi": plain(spec.val("openapi")), "title": plain(info.val("title")),
		"version": plain(info.val("version")), "operations": len(specs)}, nil
}

// Introspect 解析全部（過濾後的）接口。
func (c *OpenAPIConnector) Introspect(ctx context.Context) ([]DatasetSpec, error) {
	_, specs, err := c.discover(ctx, false)
	return specs, err
}

// ---------------- 解析 ----------------

// resolver 解析文檔內的本地 $ref。
type resolver struct{ spec *omap }

// resolve 解析 $ref 鏈，返回（節點, 已訪問的 ref）；遇到循環引用返回空 schema。
func (r resolver) resolve(node any, seen map[string]bool) (any, map[string]bool, error) {
	for {
		m := asMap(node)
		refV, ok := m.get("$ref")
		if !ok {
			return node, seen, nil
		}
		ref, _ := asString(refV)
		if !strings.HasPrefix(ref, "#/") {
			return nil, seen, Errorf("暫不支持外部引用：%s", ref)
		}
		if seen[ref] {
			return newOmap(), seen, nil
		}
		next := make(map[string]bool, len(seen)+1)
		for k := range seen {
			next[k] = true
		}
		next[ref] = true
		seen = next
		var cur any = r.spec
		for _, part := range strings.Split(ref[2:], "/") {
			part = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
			cm := asMap(cur)
			if cm == nil {
				cur = nil
				break
			}
			cur = cm.val(part)
		}
		if cur == nil {
			return nil, seen, Errorf("無法解析引用：%s", ref)
		}
		node = cur
	}
}

// mergeAllOf 合併 allOf 各分支的 properties / required。
func (r resolver) mergeAllOf(schema *omap, seen map[string]bool) (*omap, error) {
	parts, ok := schema.get("allOf")
	if !ok {
		return schema, nil
	}
	merged := newOmap()
	props := newOmap()
	var required []any
	for _, part := range asList(parts) {
		p, _, err := r.resolve(part, seen)
		if err != nil {
			return nil, err
		}
		pm := asMap(p)
		if pm == nil {
			continue
		}
		pm, err = r.mergeAllOf(pm, seen)
		if err != nil {
			return nil, err
		}
		if sub := asMap(pm.val("properties")); sub != nil {
			for _, k := range sub.keys {
				props.set(k, sub.vals[k])
			}
		}
		required = append(required, asList(pm.val("required"))...)
	}
	merged.set("type", "object")
	merged.set("properties", props)
	merged.set("required", required)
	return merged, nil
}

// typeOf 返回字段類型，帶 format 時寫成 type(format)；OpenAPI 3.1 的類型數組取第一個非 null。
func typeOf(schema *omap) *string {
	t := schema.val("type")
	if list := asList(t); list != nil {
		t = nil
		for _, x := range list {
			if s, _ := asString(x); s != "null" {
				t = x
				break
			}
		}
	}
	ts, ok := asString(t)
	if !ok || ts == "" {
		return nil
	}
	if f, ok := asString(schema.val("format")); ok && f != "" {
		ts = fmt.Sprintf("%s(%s)", ts, f)
	}
	return &ts
}

// leafProps 保留葉子字段的 enum / format / example / default。
func leafProps(schema *omap) map[string]any {
	out := map[string]any{}
	for _, k := range []string{"enum", "format", "example", "default"} {
		if v, ok := schema.get(k); ok {
			out[k] = plain(v)
		}
	}
	return out
}

// description 讀取字符串描述。
func description(m *omap) *string {
	if s, ok := asString(m.val("description")); ok && s != "" {
		return &s
	}
	return nil
}

// flatten 把 schema 展開為葉子字段：對象遞歸 properties，對象數組以 [] / [*] 展開。
func (r resolver) flatten(node any, name, path, location string, required bool, depth, maxDepth int,
	out *[]FieldSpec, seen map[string]bool) error {
	node, seen, err := r.resolve(node, seen)
	if err != nil {
		return err
	}
	schema := asMap(node)
	if schema == nil {
		return nil
	}
	if schema, err = r.mergeAllOf(schema, seen); err != nil {
		return err
	}
	for _, key := range []string{"oneOf", "anyOf"} { // 多態只取第一個分支，避免字段爆炸
		if branches := asList(schema.val(key)); len(branches) > 0 {
			var first any
			if first, seen, err = r.resolve(branches[0], seen); err != nil {
				return err
			}
			if fm := asMap(first); fm != nil {
				if schema, err = r.mergeAllOf(fm, seen); err != nil {
					return err
				}
			} else {
				schema = newOmap()
			}
		}
	}
	if props := asMap(schema.val("properties")); props.len() > 0 && depth < maxDepth {
		req := map[string]bool{}
		for _, x := range asList(schema.val("required")) {
			if s, ok := asString(x); ok {
				req[s] = true
			}
		}
		for _, k := range props.keys {
			if err := r.flatten(props.vals[k], name+"."+k, path+"."+k, location, req[k], depth+1, maxDepth, out, seen); err != nil {
				return err
			}
		}
		return nil
	}
	if t, _ := asString(schema.val("type")); t == "array" && depth < maxDepth {
		if items, ok := schema.get("items"); ok && items != nil {
			item, _, err := r.resolve(items, seen)
			if err != nil {
				return err
			}
			if im := asMap(item); im != nil && (truthy(im.val("properties")) || truthy(im.val("allOf"))) {
				return r.flatten(im, name+"[]", path+"[*]", location, required, depth+1, maxDepth, out, seen)
			}
		}
	}
	p := path
	*out = append(*out, FieldSpec{Name: name, DataType: typeOf(schema), Description: description(schema),
		Location: location, JSONPath: &p, Required: required, Props: leafProps(schema)})
	return nil
}

// jsonSchema 從 content 中取 JSON 媒體類型的 schema（沒有時取第一個）。
func jsonSchema(content *omap) any {
	if content.len() == 0 {
		return nil
	}
	for _, ct := range jsonTypes {
		if v, ok := content.get(ct); ok {
			return asMap(v).val("schema")
		}
	}
	return asMap(content.vals[content.keys[0]]).val("schema")
}

// slug 把「method_path」轉成合法的數據集名。
func slug(text string) string {
	return strings.ToLower(strings.Trim(slugRe.ReplaceAllString(text, "_"), "_"))
}

// ParseOpenAPI 把 OpenAPI 3.x 文檔解析為數據集（只支持 3.x，Swagger 2.0 需先轉換）。
func ParseOpenAPI(spec, config *omap) ([]DatasetSpec, error) {
	if config == nil {
		config = newOmap()
	}
	if !strings.HasPrefix(fmt.Sprint(plainOr(spec.val("openapi"), "")), "3") {
		return nil, Errorf("只支持 OpenAPI 3.x（Swagger 2.0 請先轉換）")
	}
	r := resolver{spec: spec}
	maxDepth := intOption(numberToFloat(config.val("max_depth")), 6)
	includeTags := map[string]bool{}
	for _, t := range asList(config.val("include_tags")) {
		if s, ok := asString(t); ok {
			includeTags[s] = true
		}
	}
	var includePaths []string
	for _, p := range asList(config.val("include_paths")) {
		if s, ok := asString(p); ok {
			includePaths = append(includePaths, s)
		}
	}
	// 手動清單本身已選定接口。舊匯入模式的過濾條件在切換回文件時才生效。
	if _, manual := config.get("endpoints"); manual {
		includeTags, includePaths = nil, nil
	}
	var baseURL any
	if servers := asList(spec.val("servers")); len(servers) > 0 {
		baseURL = asMap(servers[0]).val("url")
	}
	if b := config.val("base_url"); truthy(b) {
		baseURL = b
	}

	var out []DatasetSpec
	paths := asMap(spec.val("paths"))
	for _, path := range pathsKeys(paths) {
		itemV, _, err := r.resolve(paths.vals[path], nil)
		if err != nil {
			return nil, err
		}
		item := asMap(itemV)
		if item == nil || (len(includePaths) > 0 && !anyMatch(includePaths, path, false)) {
			continue
		}
		common := asList(item.val("parameters"))
		for _, method := range methods {
			op := asMap(item.val(method))
			if op.len() == 0 {
				continue
			}
			var tags []string
			for _, t := range asList(op.val("tags")) {
				if s, ok := asString(t); ok {
					tags = append(tags, s)
				}
			}
			if len(includeTags) > 0 && !anyTag(tags, includeTags) {
				continue
			}
			fields, err := r.operationFields(common, op, maxDepth)
			if err != nil {
				return nil, err
			}
			for i := range fields {
				n := i
				fields[i].Ordinal = &n
			}
			name, _ := asString(op.val("operationId"))
			if name == "" {
				name = slug(method + "_" + path)
			}
			desc := description(op)
			if s, ok := asString(op.val("summary")); ok && s != "" {
				desc = &s
			}
			tagList := make([]any, len(tags))
			for i, t := range tags {
				tagList[i] = t
			}
			props := map[string]any{"method": strings.ToUpper(method), "path": path, "base_url": plain(baseURL), "tags": tagList}
			if security, ok := op.val("security").([]any); ok && len(security) == 0 {
				props["auth_mode"] = "none"
			}
			for _, key := range []string{"request_content_type", "response_types"} {
				if value, ok := op.get("x-semnexus-" + strings.ReplaceAll(key, "_", "-")); ok {
					props[key] = plain(value)
				}
			}
			out = append(out, DatasetSpec{Name: name, Kind: "api", Description: desc, Fields: fields, Props: props})
		}
	}
	return out, nil
}

// operationFields 解析一個 operation 的參數、請求體與成功響應字段。
func (r resolver) operationFields(common []any, op *omap, maxDepth int) ([]FieldSpec, error) {
	var fields []FieldSpec
	// 參數：operation 級覆蓋 path 級同名參數（按 in + name 去重，保留首次出現的位置）
	params := newOmap()
	for _, p := range append(append([]any{}, common...), asList(op.val("parameters"))...) {
		pv, _, err := r.resolve(p, nil)
		if err != nil {
			return nil, err
		}
		pm := asMap(pv)
		in, ok1 := asString(pm.val("in"))
		name, ok2 := asString(pm.val("name"))
		if !ok1 || !ok2 {
			return nil, Errorf("接口參數缺少 in / name")
		}
		params.set(in+"\x00"+name, pm)
	}
	for _, key := range params.keys {
		pm := asMap(params.vals[key])
		in, _ := asString(pm.val("in"))
		name, _ := asString(pm.val("name"))
		sv, _, err := r.resolve(plainOr(pm.val("schema"), newOmap()), nil)
		if err != nil {
			return nil, err
		}
		schema := asMap(sv)
		if schema == nil {
			schema = newOmap()
		}
		desc := description(pm)
		if desc == nil {
			desc = description(schema)
		}
		required := in == "path"
		if v, ok := pm.get("required"); ok {
			required = truthy(v)
		}
		fields = append(fields, FieldSpec{Name: in + "." + name, DataType: typeOf(schema), Description: desc,
			Location: in, Required: required, Props: leafProps(schema)})
	}
	bodyV, _, err := r.resolve(plainOr(op.val("requestBody"), newOmap()), nil)
	if err != nil {
		return nil, err
	}
	body := asMap(bodyV)
	if bs := jsonSchema(asMap(body.val("content"))); bs != nil {
		if err := r.flatten(bs, "body", "$", "body", truthy(body.val("required")), 0, maxDepth, &fields, nil); err != nil {
			return nil, err
		}
	}
	responses := asMap(op.val("responses"))
	// 優先展開最小的明確成功狀態碼，再使用 2XX 或 default；包括 202、206 等回應。
	var success []string
	for _, code := range pathsKeys(responses) {
		if len(code) == 3 && code[0] == '2' && code[1] >= '0' && code[1] <= '9' && code[2] >= '0' && code[2] <= '9' {
			success = append(success, code)
		}
	}
	slices.Sort(success)
	for _, code := range append(success, "2XX", "default") {
		okV, exists := responses.get(code)
		if !exists {
			continue
		}
		okResp, _, err := r.resolve(okV, nil)
		if err != nil {
			return nil, err
		}
		if rs := jsonSchema(asMap(asMap(okResp).val("content"))); rs != nil {
			if err := r.flatten(rs, "response", "$", "response", false, 0, maxDepth, &fields, nil); err != nil {
				return nil, err
			}
		}
		break
	}
	return fields, nil
}

// pathsKeys 返回 paths 的鍵（保持文檔順序）。
func pathsKeys(m *omap) []string {
	if m == nil {
		return nil
	}
	return m.keys
}

// anyTag 判斷接口的任一 tag 是否在白名單中。
func anyTag(tags []string, allowed map[string]bool) bool {
	for _, t := range tags {
		if allowed[t] {
			return true
		}
	}
	return false
}

// plainOr 值為 nil 時返回默認值。
func plainOr(v, def any) any {
	if v == nil {
		return def
	}
	return v
}

// numberToFloat 把 json.Number / YAML 整數統一成 float64，供 intOption 使用。
func numberToFloat(v any) any {
	switch n := v.(type) {
	case interface{ Float64() (float64, error) }:
		f, _ := n.Float64()
		return f
	case int:
		return float64(n)
	}
	return v
}
