// Package mcp 是 SemNexus 的 MCP Server（厚 MCP）：工具、資源、prompts 與用法指南。
//
// 它只通過公開 REST API（經網關）訪問平台，不直接讀數據庫，因此既能在本機以 stdio 方式
// 隨 Agent 啟動，也能以 streamable-http 方式部署在服務端；權限完全由 API Key 決定。
package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config 是 MCP Server 的運行配置，均來自環境變量。
type Config struct {
	DefaultRelease string // MCP 的預設發布選擇，current 代表業務域啟用的版本。
	BaseURL        string // REST 地址（含 /api/v1），SEMNEXUS_BASE_URL
	APIKey         string // 調用 REST 用的 API Key，SEMNEXUS_API_KEY
	DefaultDomain  string // 工具未傳 domain 時使用的業務域，SEMNEXUS_DEFAULT_DOMAIN
}

// LoadConfig 從環境變量讀取配置，默認連本機網關。
func LoadConfig() Config {
	base := os.Getenv("SEMNEXUS_BASE_URL")
	if base == "" {
		base = "http://localhost:8000/api/v1"
	}
	return Config{DefaultRelease: os.Getenv("SEMNEXUS_MCP_DEFAULT_RELEASE"), BaseURL: base, APIKey: os.Getenv("SEMNEXUS_API_KEY"), DefaultDomain: os.Getenv("SEMNEXUS_DEFAULT_DOMAIN")}
}

// APIError 是 REST 返回的錯誤。Status 為 0 表示無法連接。
type APIError struct {
	Status int
	Detail string
}

func (e *APIError) Error() string { return fmt.Sprintf("[%d] %s", e.Status, e.Detail) }

// Client 是精簡的 SemNexus REST 客戶端，只包含 MCP 工具需要的接口。
// 返回值保持為通用 JSON 結構（map / slice，數字為 json.Number），由 shaping 裁剪。
type Client struct {
	base   string
	apiKey string
	http   *http.Client
}

// NewClient 構造客戶端；httpClient 為 nil 時使用 15 秒超時的默認客戶端（測試可注入）。
func NewClient(baseURL, apiKey string, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}
	return &Client{base: strings.TrimRight(baseURL, "/"), apiKey: apiKey, http: httpClient}
}

// BaseURL 返回 REST 地址，用於錯誤提示。
func (c *Client) BaseURL() string { return c.base }

// do 發送請求並解析 JSON；>= 400 時返回 APIError（detail 取響應體的 detail 字段，沒有則用整個響應體）。
func (c *Client) do(ctx context.Context, method, path string, query url.Values, body any) (any, error) {
	u := c.base + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, reader)
	if err != nil {
		return nil, &APIError{Status: 0, Detail: fmt.Sprintf("無法連接 %s：%v", c.base, err)}
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("User-Agent", "semnexus-mcp/0.3")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, &APIError{Status: 0, Detail: fmt.Sprintf("無法連接 %s：%v", c.base, err)}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, &APIError{Status: 0, Detail: fmt.Sprintf("無法連接 %s：%v", c.base, err)}
	}
	if resp.StatusCode >= 400 {
		return nil, &APIError{Status: resp.StatusCode, Detail: errorDetail(raw)}
	}
	if resp.StatusCode == http.StatusNoContent || len(bytes.TrimSpace(raw)) == 0 {
		return nil, nil
	}
	return decodeJSON(raw)
}

// errorDetail 提取錯誤響應的 detail；清單導入等返回逐條結果時，退回整個響應體。
func errorDetail(raw []byte) string {
	v, err := decodeJSON(raw)
	if err != nil {
		return strings.TrimSpace(string(raw))
	}
	if m, ok := v.(map[string]any); ok {
		if d, ok := m["detail"]; ok && d != nil && d != "" {
			if s, ok := d.(string); ok {
				return s
			}
			b, _ := json.Marshal(d)
			return string(b)
		}
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// decodeJSON 解析 JSON 並保留數字原貌（json.Number），避免大整數與小數精度變化。
func decodeJSON(raw []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, errors.New("響應不是合法的 JSON")
	}
	return v, nil
}

// clean 去掉值為 nil 的鍵，對應 Python SDK 的 _clean（不傳未指定的可選參數）。
func clean(m map[string]any) map[string]any {
	for k, v := range m {
		if isNil(v) {
			delete(m, k)
		}
	}
	return m
}

// isNil 判斷接口值或其中的指針 / 切片是否為空。
func isNil(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case *string:
		return x == nil
	case *int64:
		return x == nil
	case []string:
		return x == nil
	}
	return false
}

// ---------------- 讀 ----------------

// ListDomains GET /domains?include_subjects=true
func (c *Client) ListDomains(ctx context.Context) (any, error) {
	return c.do(ctx, http.MethodGet, "/domains", url.Values{"include_subjects": {"true"}}, nil)
}

// SearchParams 是 /search 的請求參數。
type SearchParams struct {
	Release   *string
	Query     string
	Domains   []string
	Subject   *string
	TermTypes []string
	TopK      int
	Include   []string
}

// Search POST /search
func (c *Client) Search(ctx context.Context, p SearchParams) (any, error) {
	body := clean(map[string]any{"release": p.Release, "query": p.Query, "domains": p.Domains, "subject": p.Subject,
		"term_types": p.TermTypes, "top_k": p.TopK, "include": p.Include, "rerank": false})
	return c.do(ctx, http.MethodPost, "/search", nil, body)
}

// Normalize POST /normalize
func (c *Client) Normalize(ctx context.Context, text string, domain, dataset, release *string) (any, error) {
	return c.do(ctx, http.MethodPost, "/normalize", nil, clean(map[string]any{"text": text, "domain": domain, "dataset": dataset, "release": release}))
}

// Resolve POST /resolve
func (c *Client) Resolve(ctx context.Context, phrases []string, domain, dataset, release *string) (any, error) {
	return c.do(ctx, http.MethodPost, "/resolve", nil, clean(map[string]any{"phrases": phrases, "domain": domain, "dataset": dataset, "release": release}))
}

// GetTerm GET /terms/{id}/context：術語、已發布別名與有效綁定。
func (c *Client) GetTerm(ctx context.Context, id int64, release *string) (any, error) {
	return c.do(ctx, http.MethodGet, "/terms/"+strconv.FormatInt(id, 10)+"/context", releaseQuery(release), nil)
}

// LookupBindings POST /bindings/lookup
func (c *Client) LookupBindings(ctx context.Context, ids []int64, dataset, release *string) (any, error) {
	return c.do(ctx, http.MethodPost, "/bindings/lookup", nil, clean(map[string]any{"term_ids": ids, "dataset": dataset, "release": release}))
}

// releaseQuery 僅在呼叫方指定發布時加入歷史視圖參數。
func releaseQuery(release *string) url.Values {
	q := url.Values{}
	if release != nil {
		q.Set("release", *release)
	}
	return q
}

// ExplainMetric 取得指標的完整依賴口徑與物理綁定。
func (c *Client) ExplainMetric(ctx context.Context, id int64, release *string) (any, error) {
	return c.do(ctx, http.MethodGet, "/metrics/"+strconv.FormatInt(id, 10)+"/explain", releaseQuery(release), nil)
}

// ExplainRule 展開分類門檻、預設參數及解釋模板。
func (c *Client) ExplainRule(ctx context.Context, id int64, release *string, params map[string]any) (any, error) {
	q := releaseQuery(release)
	if len(params) > 0 {
		raw, err := json.Marshal(params)
		if err != nil {
			return nil, err
		}
		q.Set("parameters", string(raw))
	}
	return c.do(ctx, http.MethodGet, "/rules/"+strconv.FormatInt(id, 10)+"/explain", q, nil)
}

// SemanticModel 讀取角色路徑與允許的指標維度矩陣。
func (c *Client) SemanticModel(ctx context.Context, id int64, release *string) (any, error) {
	return c.do(ctx, http.MethodGet, "/models/"+strconv.FormatInt(id, 10), releaseQuery(release), nil)
}

// EntityModel 取得已發布實體的屬性、關係、指標與規則。
func (c *Client) EntityModel(ctx context.Context, id int64, release *string) (any, error) {
	q := releaseQuery(release)
	q.Set("published_only", "true")
	return c.do(ctx, http.MethodGet, "/entities/"+strconv.FormatInt(id, 10)+"/model", q, nil)
}

// GetDataset GET /datasets/{ref}?include_missing=false：只返回當前仍存在的字段。
func (c *Client) GetDataset(ctx context.Context, ref string) (any, error) {
	return c.do(ctx, http.MethodGet, "/datasets/"+url.PathEscape(ref), url.Values{"include_missing": {"false"}}, nil)
}

// ---------------- 低風險寫 ----------------

// Feedback POST /feedback
func (c *Client) Feedback(ctx context.Context, queryID string, accepted bool, entityIndex, correctTermID *int64, comment *string) (any, error) {
	return c.do(ctx, http.MethodPost, "/feedback", nil, clean(map[string]any{"query_id": queryID, "accepted": accepted,
		"entity_index": entityIndex, "correct_term_id": correctTermID, "comment": comment}))
}

// SuggestAlias POST /suggestions（來源固定為 mcp，進入人工審核隊列）
func (c *Client) SuggestAlias(ctx context.Context, alias string, termID int64, domain, reason *string) (any, error) {
	return c.do(ctx, http.MethodPost, "/suggestions", nil, clean(map[string]any{"alias": alias, "term_id": termID,
		"domain": domain, "alias_type": "slang", "reason": reason, "source": "mcp"}))
}
