package connectors

import (
	"bytes"
	"encoding/json"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// 手動接口只描述請求契約。將它轉為內聯 OpenAPI，可沿用同步、字段展開與術語綁定流程。
var (
	operationID  = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,255}$`)
	pathVariable = regexp.MustCompile(`\{([^{}\s/?#\\]+)\}`)
	mediaType    = regexp.MustCompile(`^[A-Za-z0-9!#$&^_.+-]+/[A-Za-z0-9!#$&^_.+-]+$`)
	responseCode = regexp.MustCompile(`^([1-5][0-9]{2}|[1-5]XX|default)$`)
)

type manualParameter struct {
	Name        string `json:"name"`
	In          string `json:"in"`
	Type        string `json:"type"`
	Required    bool   `json:"required"`
	Description string `json:"description"`
}

type manualContent struct {
	ContentType string         `json:"content_type"`
	Schema      map[string]any `json:"schema"`
}

type manualRequest struct {
	manualContent
	Required bool `json:"required"`
}

type manualResponse struct {
	manualContent
	Status string `json:"status"`
}

type manualEndpoint struct {
	OperationID string            `json:"operation_id"`
	Method      string            `json:"method"`
	Path        string            `json:"path"`
	AuthMode    string            `json:"auth_mode"`
	Summary     string            `json:"summary"`
	Parameters  []manualParameter `json:"parameters"`
	Request     *manualRequest    `json:"request"`
	Responses   []manualResponse  `json:"responses"`
	// 舊版來源可能附帶用途標記。僅供嚴格的 JSON 解碼器讀入，取數設定由方法與路徑決定。
	LegacyFunctionType  string `json:"function_type"`
	LegacyFunctionLabel string `json:"function_label"`
}

// manualSpec 驗證資料源共用網址和接口唯一性，組成只在記憶體內解析的規格。
func manualSpec(raw, base any, hasDocument bool) (*omap, error) {
	if hasDocument {
		return nil, Errorf("手動接口 endpoints 與 spec 或 spec_url 只能選一種")
	}
	address, _ := base.(string)
	u, err := url.Parse(address)
	if err != nil || !webURL(u) || u.User != nil || strings.ContainsAny(address, "?#") {
		return nil, Errorf("手動接口的 Base URL 請填含主機的 HTTP(S) 網址，參數與認證另行設定")
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return nil, Errorf("無法讀取 endpoints")
	}
	var entries []manualEndpoint
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&entries); err != nil || len(entries) == 0 {
		return nil, Errorf("endpoints 請提供至少一個接口，並檢查其欄位名稱與資料類型")
	}
	paths := map[string]map[string]any{}
	ids := map[string]bool{}
	for i, e := range entries {
		if !operationID.MatchString(e.OperationID) || ids[e.OperationID] {
			return nil, Errorf("第 %d 個接口的識別碼須唯一，使用英數字、底線、點或連字號", i+1)
		}
		ids[e.OperationID] = true
		method := strings.ToLower(e.Method)
		if !slices.Contains(methods, method) || !strings.HasPrefix(e.Path, "/") || strings.HasPrefix(e.Path, "//") ||
			strings.ContainsAny(pathVariable.ReplaceAllString(e.Path, ""), "{}?#\\") || strings.IndexFunc(e.Path, unicode.IsSpace) >= 0 {
			return nil, Errorf("接口 %s 的 HTTP 方法或路徑無效，路徑請以 / 開頭，參數另行設定", e.OperationID)
		}
		if paths[e.Path] == nil {
			paths[e.Path] = map[string]any{}
		}
		if _, exists := paths[e.Path][method]; exists {
			return nil, Errorf("重複的接口：%s %s", strings.ToUpper(method), e.Path)
		}
		op, err := e.operation(method)
		if err != nil {
			return nil, Errorf("接口 %s：%v", e.OperationID, err)
		}
		paths[e.Path][method] = op
	}
	doc, err := json.Marshal(map[string]any{"openapi": "3.1.0", "paths": paths})
	if err != nil {
		return nil, err
	}
	node, err := decodeOrderedJSON(doc)
	return asMap(node), err
}

// operation 按取數接口的方法、內容格式與回應狀態產生定義，並檢查各主體是否適用。
func (e manualEndpoint) operation(method string) (map[string]any, error) {
	params, err := e.operationParameters()
	if err != nil {
		return nil, err
	}
	op := map[string]any{"operationId": e.OperationID, "summary": e.Summary, "parameters": params}
	switch e.AuthMode {
	case "", "inherit":
	case "none":
		op["security"] = []any{}
	default:
		return nil, Errorf("接口認證請選擇 inherit 或 none")
	}
	if e.Request != nil {
		if method == "get" || method == "head" {
			return nil, Errorf("GET 或 HEAD 請使用路徑或查詢參數")
		}
		content, err := e.Request.content()
		if err != nil {
			return nil, err
		}
		op["requestBody"] = map[string]any{"content": content, "required": e.Request.Required}
		op["x-semnexus-request-content-type"] = e.Request.ContentType
	}
	responses, types := map[string]any{}, map[string]string{}
	for _, res := range e.Responses {
		if _, exists := responses[res.Status]; exists || !responseCode.MatchString(res.Status) {
			return nil, Errorf("回應狀態碼無效或重複")
		}
		resp := map[string]any{"description": res.Status}
		if res.ContentType != "" || res.Schema != nil {
			if method == "head" || strings.HasPrefix(res.Status, "1") || slices.Contains([]string{"204", "205", "304"}, res.Status) {
				return nil, Errorf("此方法或狀態碼的回應須為無內容")
			}
			content, err := res.content()
			if err != nil {
				return nil, err
			}
			resp["content"] = content
		}
		responses[res.Status], types[res.Status] = resp, res.ContentType
	}
	op["responses"] = responses
	if len(types) > 0 {
		op["x-semnexus-response-types"] = types
	}
	return op, nil
}

// content 驗證媒體類型並附上選填的結構，未知結構仍能記錄接口接受的內容格式。
func (c manualContent) content() (map[string]any, error) {
	if !mediaType.MatchString(c.ContentType) {
		return nil, Errorf("請填有效的內容格式，例如 application/json")
	}
	media := map[string]any{}
	if c.Schema != nil {
		if err := validateManualSchema(c.Schema); err != nil {
			return nil, err
		}
		media["schema"] = c.Schema
	}
	return map[string]any{c.ContentType: media}, nil
}

// validateManualSchema 檢查會被字段展開器讀取的結構，讓錯誤定位在儲存當下。
// 手動接口的 schema 是獨立物件，需要跨元件引用時可匯入完整 OpenAPI。
func validateManualSchema(value any) error {
	schema, ok := value.(map[string]any)
	if !ok {
		return Errorf("JSON Schema 的節點必須是物件")
	}
	for key, value := range schema {
		switch key {
		case "$ref":
			return Errorf("手動接口請直接填寫字段結構，含 $ref 的規格可使用 OpenAPI 匯入")
		case "properties":
			props, ok := value.(map[string]any)
			if !ok {
				return Errorf("JSON Schema 的 properties 必須是物件")
			}
			for _, prop := range props {
				if err := validateManualSchema(prop); err != nil {
					return err
				}
			}
		case "items":
			if err := validateManualSchema(value); err != nil {
				return err
			}
		case "allOf", "anyOf", "oneOf":
			branches, ok := value.([]any)
			if !ok || len(branches) == 0 {
				return Errorf("JSON Schema 的 %s 必須是非空陣列", key)
			}
			for _, branch := range branches {
				if err := validateManualSchema(branch); err != nil {
					return err
				}
			}
		case "required", "type":
			values, ok := value.([]any)
			if !ok && key == "type" {
				values = []any{value}
			} else if !ok {
				return Errorf("JSON Schema 的 required 必須是欄位名陣列")
			}
			for _, item := range values {
				name, ok := item.(string)
				if !ok || (key == "type" && !slices.Contains([]string{"object", "array", "string", "number", "integer", "boolean", "null"}, name)) {
					return Errorf("JSON Schema 的 %s 無效", key)
				}
			}
		case "description", "format":
			if _, ok := value.(string); !ok {
				return Errorf("JSON Schema 的 %s 必須是字串", key)
			}
		}
	}
	return nil
}

// operationParameters 驗證同位置名稱唯一，並替路徑裡未明確宣告的變數補上必填字串。
func (e manualEndpoint) operationParameters() ([]any, error) {
	var result []any
	seen, variables := map[string]bool{}, map[string]bool{}
	matches := pathVariable.FindAllStringSubmatch(e.Path, -1)
	for _, match := range matches {
		variables[match[1]] = true
	}
	for _, p := range e.Parameters {
		name := p.Name
		if p.In == "header" {
			name = strings.ToLower(name)
		}
		key := p.In + "\x00" + name
		if seen[key] || name == "" || strings.TrimSpace(name) != name || !slices.Contains([]string{"path", "query", "header", "cookie"}, p.In) ||
			!slices.Contains([]string{"string", "integer", "number", "boolean", "array", "object"}, p.Type) || (p.In == "path" && !variables[name]) {
			return nil, Errorf("請檢查參數的名稱、位置與型別；路徑參數須出現在 {名稱} 中，同位置名稱須唯一")
		}
		result = append(result, map[string]any{"name": p.Name, "in": p.In, "schema": map[string]any{"type": p.Type}, "required": p.Required || p.In == "path", "description": p.Description})
		seen[key] = true
	}
	for _, match := range matches {
		key := "path\x00" + match[1]
		if !seen[key] {
			result = append(result, map[string]any{"name": match[1], "in": "path", "required": true, "schema": map[string]any{"type": "string"}})
			seen[key] = true
		}
	}
	return result, nil
}
