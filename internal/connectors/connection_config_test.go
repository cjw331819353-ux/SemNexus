package connectors

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-sql-driver/mysql"
)

// TestStructuredSQL 驗證特殊字元、IPv6、方言預設埠、單一 Schema 及密碼引用的實際驅動設定。
func TestStructuredSQL(t *testing.T) {
	t.Setenv("SOURCECHECK_PASSWORD", "p@ss:/?# %")
	cfg := []byte(`{"driver":"starrocks","host":"[::1]","database":"sales","schema":"reports",
		"username":"reader","password_ref":"env:SOURCECHECK_PASSWORD"}`)
	b, err := Build("sql", cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	c := b.Connector.(*SQLConnector)
	dsn, err := mysql.ParseDSN(c.dsn)
	if err != nil || dsn.Addr != "[::1]:9030" || dsn.DBName != "sales" || dsn.User != "reader" || dsn.Passwd != "p@ss:/?# %" {
		t.Fatal("分欄設定未完整傳至驅動", err)
	}
	if strings.Join(c.opts.schemas, ",") != "reports" || Redact(dsn.Passwd, b.Secrets...) != "***" {
		t.Fatal("Schema 或密碼脫敏錯誤")
	}
	oracle, err := Build("sql", []byte(`{"driver":"oracle","host":"ora","port":1522,"database":"PDB","username":"ro"}`), nil)
	if err != nil || !strings.Contains(oracle.Connector.(*SQLConnector).dsn, "ora:1522/PDB") {
		t.Fatal("Oracle 服務名或自訂埠錯誤", err)
	}
}

// TestConnectionValidation 驗證新增與編輯共用的錯誤回饋，以及未注入憑據就能先儲存的語意。
func TestConnectionValidation(t *testing.T) {
	for _, tc := range []struct{ kind, config string }{
		{"sql", `{"driver":"mysql","host":"db","username":"ro","port":0}`},
		{"sql", `{"driver":"mysql","host":"db","username":"ro","port":65536}`},
		{"sql", `{"driver":"mysql","host":"db:3306","username":"ro"}`},
		{"sql", `{"driver":"mysql","host":"db","username":"ro","password_ref":"private-value"}`},
		{"sql", `{"driver":"oracle","host":"db","username":"ro"}`},
		{"openapi", `{"spec_url":"docs.json"}`},
		{"openapi", `{"base_url":"https://localhost","spec_url":"//elsewhere/docs"}`},
		{"openapi", `{"base_url":"https://localhost","headers":{"Authorization":"private-value"}}`},
		{"openapi", `{"base_url":"https://localhost","headers":{"X-API-Key":"private-value"}}`},
		{"openapi", `{"base_url":"https://localhost","headers":{"X-Tenant":"ok","x-tenant":"other"}}`},
		{"openapi", `{"base_url":"https://localhost","headers":{"Accept":"a\r\nb"}}`},
	} {
		var cfg map[string]any
		if err := json.Unmarshal([]byte(tc.config), &cfg); err != nil {
			t.Fatal(err)
		}
		if err := ValidateConfig(tc.kind, cfg, nil); err == nil || strings.Contains(err.Error(), "private-value") {
			t.Errorf("意外接受設定或顯示敏感值：%s", tc.kind)
		}
	}
	cfg := map[string]any{"base_url": "https://localhost", "headers": map[string]any{"Authorization": "env:UNSET_LATER"}}
	if err := ValidateConfig("openapi", cfg, nil); err != nil {
		t.Fatal(err)
	}
	ref := "env:TOKEN"
	if err := ValidateConfig("openapi", cfg, &ref); err == nil {
		t.Fatal("應拒絕重複 Authorization 設定")
	}
}

// TestRemoteDocumentConnection 用真實 HTTP 請求驗證文件定位、Header 與沿途轉址的憑據範圍。
func TestRemoteDocumentConnection(t *testing.T) {
	t.Setenv("SOURCECHECK_KEY", "test-secret")
	const spec = `{"openapi":"3.0.3","paths":{"/orders":{"get":{"operationId":"orders"}}}}`
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "" || r.Header.Get("X-Tenant") != "" || r.Header.Get("Authorization") != "" {
			t.Error("跨來源轉址帶上原始 Header")
		}
		_, _ = w.Write([]byte(spec))
	}))
	defer other.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "test-secret" || r.Header.Get("X-Tenant") != "sales" || r.Header.Get("Authorization") != "Bearer test-secret" {
			t.Error("文件請求缺少設定的 Header")
		}
		switch r.URL.Path {
		case "/v1/openapi.json":
			http.Redirect(w, r, "/spec", http.StatusFound)
		case "/spec":
			http.Redirect(w, r, other.URL, http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	base := server.URL + "/v1"
	cfg, err := json.Marshal(map[string]any{"base_url": base, "headers": map[string]string{"X-Tenant": "sales", "X-Api-Key": "env:SOURCECHECK_KEY"}})
	if err != nil {
		t.Fatal(err)
	}
	ref := "env:SOURCECHECK_KEY"
	b, err := Build("openapi", cfg, &ref)
	if err != nil {
		t.Fatal(err)
	}
	if info, err := b.Connector.Test(context.Background()); err != nil || info["operations"] != 1 {
		t.Fatal("測試連線失敗", err)
	}
	datasets, err := b.Connector.Introspect(context.Background())
	if err != nil || len(datasets) != 1 || datasets[0].Props["base_url"] != base || datasets[0].Props["headers"] != nil {
		t.Fatal("同步後的 API 位址或屬性錯誤", err)
	}
}
