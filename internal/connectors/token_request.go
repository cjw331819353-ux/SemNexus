package connectors

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/http/httpguts"
)

// tokenRequest 保存取證方式及目標 Header，不保存取回的憑證。
type tokenRequest struct {
	Type       string            `json:"type"`
	URL        string            `json:"url"`
	Method     string            `json:"method"`
	Format     string            `json:"format"`
	Params     map[string]string `json:"params"`
	TokenPath  string            `json:"token_path"`
	Header     string            `json:"header"`
	Scheme     string            `json:"scheme"`
	UseForSpec bool              `json:"use_for_spec"`
	headers    http.Header
}

// readTokenRequest 為常見的 OAuth 表單補預設值，並在儲存前驗證兩步請求的所有設定。
func readTokenRequest(raw, base any) (*tokenRequest, error) {
	if raw == nil {
		return nil, nil
	}
	obj, ok := raw.(map[string]any)
	if !ok {
		return nil, Errorf("config.auth 必須是取證設定物件")
	}
	for key := range obj {
		switch key {
		case "type", "url", "method", "format", "params", "headers", "token_path", "header", "scheme", "use_for_spec":
		default:
			return nil, Errorf("config.auth 包含不支援的欄位，取證參數請填在 params")
		}
	}
	a := &tokenRequest{Method: "POST", Format: "form", TokenPath: "access_token", Header: "Authorization", Scheme: "Bearer", UseForSpec: true}
	data, err := json.Marshal(obj)
	if err != nil || json.Unmarshal(data, a) != nil || a.Type != "token_request" {
		return nil, Errorf("config.auth.type 必須為 token_request，params 必須是字串鍵值對")
	}
	if strings.TrimSpace(a.URL) == "" {
		return nil, Errorf("請填 auth.url 取證網址")
	}
	a.URL, err = documentURL(false, a.URL, base)
	if err != nil {
		return nil, Errorf("auth.url 請填有效的 HTTP(S) 網址或相對於 Base URL 的路徑")
	}
	u, _ := url.Parse(a.URL)
	for key := range u.Query() {
		if sensitiveParam(key) {
			return nil, Errorf("取證網址中的敏感參數請改以 params 的 env:VAR_NAME 引用")
		}
	}
	a.Method = strings.ToUpper(a.Method)
	if (a.Method != "GET" && a.Method != "POST") || (a.Format != "form" && a.Format != "json") {
		return nil, Errorf("取證方法支援 GET、POST，POST 格式支援 form、json")
	}
	a.headers, err = configuredHeaders(obj["headers"])
	if err != nil {
		return nil, err
	}
	for name, value := range a.Params {
		if strings.TrimSpace(name) == "" {
			return nil, Errorf("取證參數名稱不能留空")
		}
		if (sensitiveParam(name) || strings.HasPrefix(value, "env:")) && ValidateRef(&value) != nil {
			return nil, Errorf("取證參數 %s 請填 env:VAR_NAME 引用", name)
		}
	}
	a.TokenPath = strings.TrimPrefix(a.TokenPath, "$.")
	for _, part := range strings.Split(a.TokenPath, ".") {
		if strings.TrimSpace(part) == "" {
			return nil, Errorf("auth.token_path 請填回應欄位路徑，例如 data.access_token")
		}
	}
	a.Header = http.CanonicalHeaderKey(a.Header)
	if !httpguts.ValidHeaderFieldName(a.Header) || a.Header == "Host" || a.Header == "Content-Length" || a.Header == "Transfer-Encoding" {
		return nil, Errorf("auth.header 必須是可設定的 HTTP Header 名稱")
	}
	if a.Scheme != "" && !httpguts.ValidHeaderFieldName(a.Scheme) {
		return nil, Errorf("auth.scheme 請填 Bearer 等認證方式，或留空傳送原值")
	}
	return a, nil
}

// sensitiveParam 辨識取證表單中的密碼、金鑰及簽章，公開的 client_id 與 scope 可直接填寫。
func sensitiveParam(name string) bool {
	return secretKey.MatchString(name) || authHeader.MatchString(name) || strings.HasSuffix(strings.ToLower(name), "key")
}

// acquire 只將取證用 Header 與參數送到指定端點，依狀態碼及 JSON 路徑回報錯誤。
// 取證請求不跟隨轉址，避免 307/308 把含密碼的 POST 主體重送到另一個端點。
func (a *tokenRequest) acquire(ctx context.Context) (string, error) {
	headers, _, err := requestHeaders(a.headers)
	if err != nil {
		return "", err
	}
	params := make(map[string]string, len(a.Params))
	for name, value := range a.Params {
		if strings.HasPrefix(value, "env:") {
			value, err = ResolveCredential(&value)
			if err != nil {
				return "", err
			}
		}
		params[name] = value
	}
	u, _ := url.Parse(a.URL)
	var body io.Reader
	switch {
	case a.Method == "GET":
		query := u.Query()
		for k, v := range params {
			query.Set(k, v)
		}
		u.RawQuery = query.Encode()
	case a.Format == "json":
		encoded, err := json.Marshal(params)
		if err != nil {
			return "", Errorf("無法編碼取證參數")
		}
		body = bytes.NewReader(encoded)
		if headers.Get("Content-Type") == "" {
			headers.Set("Content-Type", "application/json")
		}
	default:
		form := url.Values{}
		for k, v := range params {
			form.Set(k, v)
		}
		body = strings.NewReader(form.Encode())
		if headers.Get("Content-Type") == "" {
			headers.Set("Content-Type", "application/x-www-form-urlencoded")
		}
	}
	req, err := http.NewRequestWithContext(ctx, a.Method, u.String(), body)
	if err != nil {
		return "", Errorf("無法建立取證請求")
	}
	req.Header = headers
	client := http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return "", Errorf("無法連接取證端點")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", Errorf("取證失敗：HTTP %d", resp.StatusCode)
	}
	const limit = 1 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	var node any
	if err != nil || len(raw) > limit || json.Unmarshal(raw, &node) != nil {
		return "", Errorf("取證回應必須是 1 MiB 以內的 JSON")
	}
	for _, key := range strings.Split(a.TokenPath, ".") {
		switch current := node.(type) {
		case map[string]any:
			node = current[key]
		case []any:
			index, err := strconv.Atoi(key)
			if err != nil || index < 0 || index >= len(current) {
				node = nil
			} else {
				node = current[index]
			}
		default:
			node = nil
		}
	}
	token, ok := node.(string)
	if !ok || strings.TrimSpace(token) == "" || !validHeaderValue(token) {
		return "", Errorf("取證回應中的 %s 必須是非空的單行憑證字串", a.TokenPath)
	}
	return token, nil
}

// hint 提供呼叫端所需的認證方式，省略取證輸入、引用值與回應憑證。
func (a *tokenRequest) hint() map[string]any {
	u, _ := url.Parse(a.URL)
	u.RawQuery, u.Fragment = "", ""
	return map[string]any{"type": a.Type, "url": u.String(), "method": a.Method, "format": a.Format,
		"header": a.Header, "scheme": a.Scheme, "token_path": a.TokenPath}
}
