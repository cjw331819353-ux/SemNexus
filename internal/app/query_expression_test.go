package app

import (
	"encoding/json"
	"testing"

	"github.com/cjw331819353-ux/SemNexus/internal/domain"
)

// TestMetricCalendars covers calendar-month boundaries and leap years for previous-period and rolling windows.
func TestMetricCalendars(t *testing.T) {
	for _, tc := range []struct {
		a, b     string
		months   int
		from, to string
	}{
		{"2025-02-01", "2025-02-28", -12, "2024-02-01", "2024-02-29"},
		{"2026-03-31", "2026-03-31", -1, "2026-02-28", "2026-02-28"},
		{"2026-02-01", "2026-02-28", -1, "2026-01-01", "2026-01-31"},
	} {
		w, err := parseWindow(&domain.QueryRange{Start: tc.a, End: tc.b})
		if err != nil {
			t.Fatal(err)
		}
		p := shiftWindow(w, queryOffset{months: tc.months})
		if p.start.Format("2006-01-02") != tc.from || p.end.Format("2006-01-02") != tc.to {
			t.Fatal(tc, p)
		}
	}
}

// TestBaselinePrecision 驗證大於浮點安全整數的金額、邊界、空值與未知的歷史範圍。
func TestBaselinePrecision(t *testing.T) {
	if withinBaseline(json.Number("9007199254740993.01"), "9007199254740993.02", "0.01") != "passed" || withinBaseline(json.Number("9007199254740993.01"), "9007199254740993.03", "0.01") != "failed" || withinBaseline(nil, "0", "0") != "inconclusive" {
		t.Fatal("基準容差錯誤")
	}
	var stored Evidence
	if err := json.Unmarshal([]byte(`{"result":{"actual":9007199254740993.01}}`), &stored); err != nil || stored.Result["actual"] != json.Number("9007199254740993.01") {
		t.Fatalf("重讀證據失去精度 %v, %v", stored.Result, err)
	}
	if !equalGroup([]any{json.Number("10")}, []any{json.Number("10.00")}) {
		t.Fatal("等值群組的小數位不同")
	}
	var scope baselineScope
	if scope.decode(json.RawMessage(`{"unrecognized":"legacy"}`)) {
		t.Fatal("不明範圍不可自動比對")
	}
}
