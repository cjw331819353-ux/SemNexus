package connectors

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// TestTokenExchange 驗證 GET、JSON 與表單取證，每次請求均使用當次發放的憑證。
func TestTokenExchange(t *testing.T) {
	t.Setenv("EXCHANGE_INPUT", "fixture-input")
	for _, mode := range []string{"GET", "form", "json"} {
		t.Run(mode, func(t *testing.T) {
			var issued atomic.Int32
			issuer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("X-App-Key") != "fixture-input" || r.Header.Get("X-Tenant") != "" {
					t.Error("取證請求的 Header 範圍錯誤")
				}
				var password string
				switch mode {
				case "GET":
					if r.Method != "GET" {
						t.Error("取證方法錯誤")
					}
					password = r.URL.Query().Get("client_secret")
				case "json":
					var params map[string]string
					if r.Header.Get("Content-Type") != "application/json" || json.NewDecoder(r.Body).Decode(&params) != nil {
						t.Error("取證 JSON 格式錯誤")
					}
					password = params["client_secret"]
				default:
					password = r.PostFormValue("client_secret")
				}
				if password != "fixture-input" {
					t.Error("取證參數未解析")
				}
				fmt.Fprintf(w, `{"data":{"tokens":[{"value":"issued-%d"}]}}`, issued.Add(1))
			}))
			defer issuer.Close()
			resource := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("X-Session") != fmt.Sprintf("issued-%d", issued.Load()) || r.Header.Get("X-Tenant") != "sales" || r.Header.Get("X-App-Key") != "" {
					t.Error("文件請求缺少新憑證或混入取證 Header")
				}
				fmt.Fprint(w, `{"openapi":"3.0.3","paths":{"/orders":{"get":{"operationId":"list"}}}}`)
			}))
			defer resource.Close()
			auth := map[string]any{"type": "token_request", "url": issuer.URL, "token_path": "$.data.tokens.0.value",
				"params": map[string]string{"client_secret": "env:EXCHANGE_INPUT"}, "headers": map[string]string{"X-App-Key": "env:EXCHANGE_INPUT"},
				"header": "X-Session", "scheme": ""}
			if mode == "GET" {
				auth["method"] = mode
			} else {
				auth["format"] = mode
			}
			raw, err := json.Marshal(map[string]any{"spec_url": resource.URL, "headers": map[string]string{"X-Tenant": "sales"}, "auth": auth})
			if err != nil {
				t.Fatal(err)
			}
			b, err := Build("openapi", raw, nil)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := b.Connector.Test(context.Background()); err != nil {
				t.Fatal(err)
			}
			specs, err := b.Connector.Introspect(context.Background())
			if err != nil || len(specs) != 1 || issued.Load() != 2 {
				t.Fatal("未完成兩次獨立取證", err)
			}
			hint := specs[0].Props["auth"].(map[string]any)
			if hint["header"] != "X-Session" || hint["params"] != nil || hint["headers"] != nil || strings.Contains(fmt.Sprint(hint), "issued-") {
				t.Fatal("認證摘要包含私有值或遺漏目標 Header")
			}
		})
	}
}

// TestTokenFailure 驗證取證失敗不揭露主體、不存取保護端點，僅用於業務接口時可同步內聯規格。
func TestTokenFailure(t *testing.T) {
	issuer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "private-response", http.StatusUnauthorized)
	}))
	defer issuer.Close()
	cfg := map[string]any{"spec": map[string]any{"openapi": "3.0.0", "paths": map[string]any{}},
		"auth": map[string]any{"type": "token_request", "url": issuer.URL, "use_for_spec": false}}
	raw, _ := json.Marshal(cfg)
	b, err := Build("openapi", raw, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Connector.Test(context.Background()); err == nil || !strings.Contains(err.Error(), "401") || strings.Contains(err.Error(), "private-response") {
		t.Fatal("取證錯誤回報不正確")
	}
	if _, err := b.Connector.Introspect(context.Background()); err != nil {
		t.Fatal(err)
	}
	cfg["auth"].(map[string]any)["params"] = map[string]string{"client_secret": "private-input"}
	if err := ValidateConfig("openapi", cfg, nil); err == nil || strings.Contains(err.Error(), "private-input") {
		t.Fatal("明文取證密碼通過校驗或出現在訊息中")
	}
}
