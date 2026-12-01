package connectors

import (
	"net/http"
	"net/url"
	"strings"

	"golang.org/x/net/http/httpguts"
)

// documentConfig 分開保存規格文件的實際網址與尚未解析的 Header 值。
type documentConfig struct {
	url     string
	headers http.Header
	auth    *tokenRequest
}

// documentURL 保留絕對文件網址，或把相對路徑（預設 openapi.json）解析到 Base URL 之下。
// 既有內聯規格或絕對文件網址仍可使用相對的 API server 位址作為描述資料。
func documentURL(inline bool, specValue, baseValue any) (string, error) {
	spec, specOK := specValue.(string)
	base, baseOK := baseValue.(string)
	if (specValue != nil && !specOK) || (baseValue != nil && !baseOK) {
		return "", Errorf("config.spec_url 與 config.base_url 必須是字串")
	}
	b, err := url.Parse(base)
	if err != nil || b.User != nil || (b.IsAbs() && !webURL(b)) {
		return "", Errorf("config.base_url 必須是有效的 HTTP(S) 位址或相對路徑，認證請填在 Headers")
	}
	if inline {
		return "", nil
	}
	if spec == "" {
		spec = "openapi.json"
	}
	u, err := url.Parse(spec)
	if err != nil || u.User != nil {
		return "", Errorf("config.spec_url 必須是有效的文件網址或路徑，認證請填在 Headers")
	}
	if !u.IsAbs() {
		if u.Host != "" || !webURL(b) {
			return "", Errorf("請提供 config.spec、完整 spec_url，或用 HTTP(S) base_url 搭配文件路徑")
		}
		// Base URL 的最後一節也是目錄，遇到以 / 開頭的文件路徑時從站點根目錄起算。
		if !strings.HasSuffix(b.Path, "/") {
			b.Path += "/"
			if b.RawPath != "" {
				b.RawPath += "/"
			}
		}
		u = b.ResolveReference(u)
	}
	if !webURL(u) {
		return "", Errorf("文件網址必須包含 HTTP(S) 協定與主機")
	}
	return u.String(), nil
}

// webURL 判斷位址能否作為 HTTP 文件來源。
func webURL(u *url.URL) bool {
	return (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != ""
}

// readDocumentConfig 驗證公開 Header 與 env 引用，避免大小寫重名或兩種 Authorization 同時生效。
func readDocumentConfig(inline bool, spec, base, rawHeaders, rawAuth any, bearer bool) (documentConfig, error) {
	docURL, err := documentURL(inline, spec, base)
	cfg := documentConfig{url: docURL}
	if err != nil {
		return cfg, err
	}
	cfg.headers, err = configuredHeaders(rawHeaders)
	if err != nil {
		return cfg, err
	}
	if _, exists := cfg.headers["Authorization"]; exists && bearer {
		return cfg, Errorf("Authorization Header 與 Bearer credential_ref 請擇一填寫")
	}
	cfg.auth, err = readTokenRequest(rawAuth, base)
	if err == nil && cfg.auth != nil {
		if _, exists := cfg.headers[cfg.auth.Header]; exists || bearer {
			return cfg, Errorf("先取證模式不能同時指定固定 Bearer Token 或重複的目標 Header")
		}
	}
	return cfg, err
}

// configuredHeaders 驗證規格與取證請求各自的 Header，此階段只保留引用名。
func configuredHeaders(rawHeaders any) (http.Header, error) {
	result := http.Header{}
	if rawHeaders == nil {
		return result, nil
	}
	headers, ok := rawHeaders.(map[string]any)
	if !ok {
		return nil, Errorf("headers 必須是名稱與字串值組成的物件")
	}
	for name, raw := range headers {
		value, ok := raw.(string)
		if !httpguts.ValidHeaderFieldName(name) || !ok || !validHeaderValue(value) {
			return nil, Errorf("Header 名稱或值無效，值須為單行 ASCII 文字")
		}
		key := http.CanonicalHeaderKey(name)
		if _, exists := result[key]; exists {
			return nil, Errorf("Header 名稱重複：%s", key)
		}
		switch key {
		case "Host", "Content-Length", "Transfer-Encoding":
			return nil, Errorf("%s 由 HTTP 客戶端依文件請求自動設定", key)
		}
		if strings.HasPrefix(value, "env:") || secretKey.MatchString(key) || authHeader.MatchString(key) {
			if ValidateRef(&value) != nil {
				return nil, Errorf("Header %s 請填 env:VAR_NAME 引用", key)
			}
		}
		result.Set(key, value)
	}
	return result, nil
}

// validHeaderValue 只接受 HTTP Header 可直接傳送的 ASCII 字元及水平定位字元。
func validHeaderValue(s string) bool {
	return httpguts.ValidHeaderFieldValue(s) && strings.IndexFunc(s, func(r rune) bool { return r > 126 }) < 0
}

// requestHeaders 在驗證或傳送時解析環境變數並檢查單行值，另傳回引用的值供錯誤脫敏。
func requestHeaders(configured http.Header) (http.Header, []string, error) {
	headers := configured.Clone()
	var secrets []string
	for name := range headers {
		value := headers.Get(name)
		if strings.HasPrefix(value, "env:") {
			resolved, err := ResolveCredential(&value)
			if err != nil {
				return nil, nil, err
			}
			headers.Set(name, resolved)
			secrets = append(secrets, resolved)
		}
	}
	for key := range headers {
		if !validHeaderValue(headers.Get(key)) {
			return nil, nil, Errorf("Header %s 的值須為單行 ASCII 文字", key)
		}
	}
	return headers, secrets, nil
}

// checkRedirect 只向初始來源傳送設定的 Header，跨主機、埠或協定轉址時移除它們。
func (cfg documentConfig) checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return Errorf("文件網址轉址過多")
	}
	origin := via[0].URL
	if req.URL.Scheme != origin.Scheme || !strings.EqualFold(req.URL.Host, origin.Host) {
		for key := range cfg.headers {
			req.Header.Del(key)
		}
		if cfg.auth != nil {
			req.Header.Del(cfg.auth.Header)
		}
		req.Header.Del("Authorization")
	}
	return nil
}
