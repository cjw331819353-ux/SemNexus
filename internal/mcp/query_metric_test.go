package mcp

import "testing"

// TestQueryMetricRoundTrip 確認 MCP 向 REST 傳遞原始語義條件，並保留查詢結果與發布證據。
func TestQueryMetricRoundTrip(t *testing.T) {
	cs, b := connect(t, func(r recorded) (int, any) {
		return 200, map[string]any{"release": "sales@v2", "rows": []any{map[string]any{"value": 290}}, "baseline_checks": []any{map[string]any{"state": "passed"}}}
	}, "sales")
	req := map[string]any{"model": "model", "metric": "revenue", "release": "sales@v2", "filters": []any{map[string]any{"role": "region", "attr": "city", "op": "eq", "values": []any{"蘇州"}}}}
	out := call(t, cs, "query_metric", req)
	calls := b.list()
	if len(calls) != 1 || calls[0].Method != "POST" || calls[0].Path != "/metrics:query" || calls[0].Body["model"] != "sales:model" || calls[0].Body["release"] != "sales@v2" || out["release"] != "sales@v2" || len(out["baseline_checks"].([]any)) != 1 {
		t.Fatal(calls, out)
	}
}

// TestQueryMetricDefaults 以設定域固定啟用發布，讓後端在同一快照推定模型與合法角色。
func TestQueryMetricDefaults(t *testing.T) {
	cs, backend := connect(t, func(recorded) (int, any) { return 200, map[string]any{"ok": true} }, "sales")
	call(t, cs, "query_metric", map[string]any{"metric": "revenue", "dimensions": []any{map[string]any{"attr": "day"}}})
	body := backend.list()[0].Body
	if body["model"] != nil || body["release"] != "sales@current" {
		t.Fatal(body)
	}
}
