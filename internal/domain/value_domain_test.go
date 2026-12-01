package domain

import "testing"

// TestValueDomain 核對型別、界限、枚舉與樣式，並檢查無效值域永遠不接受字面值。
func TestValueDomain(t *testing.T) {
	for _, tc := range []struct {
		domain          ValueDomain
		typ             string
		value           any
		members         []string
		valid, contains bool
	}{
		{ValueDomain{Kind: "range", Min: 0., Max: 2.}, "currency", 2., nil, true, true},
		{ValueDomain{Kind: "range", Min: 0., Max: 2.}, "decimal", 3., nil, true, false},
		{ValueDomain{Kind: "range", Min: 3., Max: 2.}, "decimal", 3., nil, false, false},
		{ValueDomain{Kind: "range", Min: "x", Max: "y"}, "date", "z", nil, false, false},
		{ValueDomain{Kind: "pattern", Pattern: "["}, "string", "a", nil, false, false},
		{ValueDomain{Kind: "pattern", Pattern: "^x$"}, "string", "x", nil, true, true},
		{ValueDomain{Kind: "enumeration"}, "string", "x", nil, false, false},
		{ValueDomain{Kind: "enumeration"}, "string", "x", []string{"x"}, true, true},
	} {
		if (tc.domain.Validate(tc.typ, tc.members) == nil) != tc.valid || tc.domain.Contains(tc.typ, tc.value, tc.members) != tc.contains {
			t.Fatalf("值域校驗失敗: %+v", tc)
		}
	}
}
