package connectors

import (
	"database/sql"
	"os"
	"strings"
	"testing"
)

// loadDemoSpec 讀取演示用的 OpenAPI 文檔（與 Python 測試共用 scripts/demo/trade_api.yaml）。
func loadDemoSpec(t *testing.T) *omap {
	t.Helper()
	raw, err := os.ReadFile("../../scripts/demo/trade_api.yaml")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := decodeOrderedYAML(raw)
	if err != nil {
		t.Fatal(err)
	}
	return asMap(doc)
}

// fieldsByName 按名稱索引字段。
func fieldsByName(d DatasetSpec) map[string]FieldSpec {
	out := map[string]FieldSpec{}
	for _, f := range d.Fields {
		out[f.Name] = f
	}
	return out
}

// TestOpenAPIOperations 驗證接口解析、方法、路徑、base_url 與文檔順序。
func TestOpenAPIOperations(t *testing.T) {
	specs, err := ParseOpenAPI(loadDemoSpec(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(specs) != 2 || specs[0].Name != "getTradeStats" || specs[1].Name != "searchCustomers" {
		t.Fatalf("unexpected operations: %+v", specs)
	}
	p := specs[0].Props
	if p["method"] != "GET" || p["path"] != "/v1/trade/stats" || p["base_url"] != "https://trade-api.example.internal" {
		t.Fatalf("props: %v", p)
	}
	if specs[1].Props["method"] != "POST" || specs[0].Kind != "api" {
		t.Fatal("method / kind wrong")
	}
}

// TestOpenAPIParamsAndRefs 驗證參數、$ref 參數 / schema、數組展開與順序號。
func TestOpenAPIParamsAndRefs(t *testing.T) {
	specs, _ := ParseOpenAPI(loadDemoSpec(t), nil)
	f := fieldsByName(specs[0])
	if sd := f["query.start_date"]; !sd.Required || *sd.DataType != "string(date)" {
		t.Errorf("start_date: %+v", sd)
	}
	if f["query.shop_id"].Location != "query" {
		t.Error("shop_id via components.parameters $ref")
	}
	if g := f["response.data.gmv"]; *g.JSONPath != "$.data.gmv" || *g.Description != "下单金额" {
		t.Errorf("gmv: %+v", g)
	}
	if d := f["response.data.daily[].gmv"]; d.JSONPath == nil || *d.JSONPath != "$.data.daily[*].gmv" {
		t.Error("array of objects not expanded")
	}
	for i, fs := range specs[0].Fields {
		if fs.Ordinal == nil || *fs.Ordinal != i {
			t.Fatal("ordinal must follow document order")
		}
	}
	if specs[0].Fields[0].Name != "query.start_date" {
		t.Errorf("first field %s", specs[0].Fields[0].Name)
	}
}

// TestOpenAPIBody 驗證請求體展開、枚舉與默認值。
func TestOpenAPIBody(t *testing.T) {
	specs, _ := ParseOpenAPI(loadDemoSpec(t), nil)
	f := fieldsByName(specs[1])
	if lv := f["body.filters.level"]; lv.Location != "body" || *lv.JSONPath != "$.filters.level" {
		t.Errorf("level: %+v", lv)
	}
	enum, _ := f["response.data.items[].level"].Props["enum"].([]any)
	if len(enum) != 4 || enum[3] != "VIP4" {
		t.Errorf("enum: %v", enum)
	}
	if f["body.page"].Props["default"] != 1 {
		t.Errorf("default: %v", f["body.page"].Props)
	}
}

// TestOpenAPIFiltersAndCycles 驗證 tag / path 過濾、3.1 類型數組、循環引用與 slug 命名。
func TestOpenAPIFiltersAndCycles(t *testing.T) {
	raw := `{"openapi":"3.1.0","paths":{
	  "/a":{"get":{"operationId":"a","tags":["x"],"responses":{"200":{"content":{"application/json":{"schema":{"$ref":"#/components/schemas/Node"}}}}}}},
	  "/b":{"get":{"tags":["y"],"responses":{}}}},
	  "components":{"schemas":{"Node":{"type":"object","properties":{"name":{"type":["string","null"]},"child":{"$ref":"#/components/schemas/Node"}}}}}}`
	v, err := decodeOrderedJSON([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	spec := asMap(v)
	cfg := newOmap()
	cfg.set("include_tags", []any{"x"})
	only, err := ParseOpenAPI(spec, cfg)
	if err != nil || len(only) != 1 || only[0].Name != "a" {
		t.Fatalf("%v %+v", err, only)
	}
	if n := fieldsByName(only[0])["response.name"]; n.DataType == nil || *n.DataType != "string" {
		t.Error("3.1 type array")
	}
	if len(only[0].Fields) > 20 {
		t.Error("cycle not bounded")
	}
	cfg = newOmap()
	cfg.set("include_paths", []any{"/b"})
	b, _ := ParseOpenAPI(spec, cfg)
	if len(b) != 1 || b[0].Name != "get_b" {
		t.Errorf("slug: %+v", b)
	}
	if _, err := ParseOpenAPI(asMap(mustJSON(t, `{"swagger":"2.0"}`)), nil); err == nil || !strings.Contains(err.Error(), "3.x") {
		t.Error("swagger 2 must be rejected")
	}
}

// mustJSON 解析測試用 JSON。
func mustJSON(t *testing.T, s string) any {
	v, err := decodeOrderedJSON([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// TestGlob 驗證 fnmatch 語義（* 跨越 /）與表名忽略大小寫。
func TestGlob(t *testing.T) {
	cases := []struct {
		pattern, name string
		fold, want    bool
	}{
		{"tmp_*", "tmp_scratch", false, true},
		{"/v1/trade/*", "/v1/trade/stats/daily", false, true},
		{"dws_*", "DWS_TRADE_D", true, true},
		{"dws_*", "DWS_TRADE_D", false, false},
		{"t?p", "tmp", false, true},
		{"[!a]bc", "abc", false, false},
	}
	for _, c := range cases {
		if got := globMatch(c.pattern, c.name, c.fold); got != c.want {
			t.Errorf("%s ~ %s = %v", c.pattern, c.name, got)
		}
	}
}

// TestSecrets 驗證憑據解析、明文鍵檢查與脫敏。
func TestSecrets(t *testing.T) {
	t.Setenv("DS_URL", "mysql://u:p4ss@h/db")
	ref := "env:DS_URL"
	if v, err := ResolveCredential(&ref); err != nil || v != "mysql://u:p4ss@h/db" {
		t.Fatal(v, err)
	}
	missing := "env:NOT_SET_XYZ_123"
	if _, err := ResolveCredential(&missing); err == nil || !strings.Contains(err.Error(), "未設置") {
		t.Error("missing env")
	}
	bad := "vault:x"
	if ValidateRef(&bad) == nil {
		t.Error("bad ref format")
	}
	keys := FindSecretKeys(map[string]any{"schemas": 1, "password": 1, "api_key": 1, "spec": map[string]any{"token": 1}})
	if strings.Join(keys, ",") != "api_key,password" {
		t.Errorf("keys %v", keys)
	}
	msg := Redact("dial oracle://admin:s3cret@db:1521/x failed; token abc", "abc")
	if strings.Contains(msg, "s3cret") || strings.Contains(msg, "abc") || !strings.Contains(msg, "admin:***@") {
		t.Error(msg)
	}
	if s := secretsOf("mysql://u:p%40ss@h/db"); len(s) != 3 || s[1] != "p@ss" {
		t.Errorf("secretsOf %v", s)
	}
}

// TestSQLDialects 驗證 URL scheme → 方言、DSN 生成與不支持的數據庫。
func TestSQLDialects(t *testing.T) {
	for raw, want := range map[string]string{
		"mysql://root:pw@db:3306/dw":           "mysql",
		"mysql+pymysql://root:pw@db/dw":        "mysql",
		"starrocks://root@fe:9030/dw":          "starrocks",
		"oracle://system:pw@ora:1521/FREEPDB1": "oracle",
	} {
		c, err := NewSQL(raw, map[string]any{"schemas": []any{"dw"}})
		if err != nil || c.d.name() != want {
			t.Errorf("%s: %v %v", raw, err, c)
		}
	}
	c, _ := NewSQL("starrocks://root@fe/dw?tls=skip-verify", nil)
	if !strings.Contains(c.dsn, "tcp(fe:9030)/dw") || !strings.Contains(c.dsn, "interpolateParams=true") || !strings.Contains(c.dsn, "tls=skip-verify") {
		t.Errorf("starrocks dsn %s", c.dsn)
	}
	if _, err := NewSQL("postgresql://u:p@h/db", nil); err == nil || !strings.Contains(err.Error(), "Oracle / MySQL / StarRocks") {
		t.Error("postgres must be rejected")
	}
	if _, err := NewSQL("oracle://u:p@h:1521/", nil); err == nil {
		t.Error("oracle needs service name")
	}
	if c, _ := NewSQL("oracle://u:p@h/ORCL", map[string]any{"schemas": []any{"dw"}}); c.d.normalizeSchema("dw") != "DW" {
		t.Error("oracle schema upper")
	}
	opts := parseSQLOptions(map[string]any{"include": []any{"dws_*"}, "exclude": []any{"dws_tmp*"}})
	if !opts.wanted("DWS_TRADE") || opts.wanted("dws_tmp1") || opts.wanted("dim_x") || opts.maxTables != 2000 || !opts.includeViews {
		t.Error("options filter")
	}
}

// TestOracleType 驗證 Oracle 類型名組裝。
func TestOracleType(t *testing.T) {
	n := func(v int64) sql.NullInt64 { return sql.NullInt64{Int64: v, Valid: true} }
	null := sql.NullInt64{}
	cases := map[string]string{
		oracleType("VARCHAR2", n(64), null, null, n(16)): "VARCHAR2(16)",
		oracleType("NUMBER", n(22), n(18), n(2), null):   "NUMBER(18,2)",
		oracleType("NUMBER", n(22), n(10), n(0), null):   "NUMBER(10)",
		oracleType("NUMBER", n(22), null, n(0), null):    "INTEGER",
		oracleType("NUMBER", n(22), null, null, null):    "NUMBER",
		oracleType("DATE", n(7), null, null, null):       "DATE",
	}
	for got, want := range cases {
		if got != want {
			t.Errorf("got %s want %s", got, want)
		}
	}
}
