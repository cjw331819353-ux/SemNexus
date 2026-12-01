package domain

import (
	"slices"
	"strings"
	"testing"
)

// TestDecisionPartitions 對照端點相交、列舉集合、整數與小數間隙及未判定的樣式。
func TestDecisionPartitions(t *testing.T) {
	for _, tt := range []struct {
		name, typ  string
		predicates []Predicate
		vd         *ValueDomain
		members    []string
		message    string
	}{
		{"touch", "decimal", []Predicate{{"le", []any{5.0}}, {"ge", []any{5.0}}}, nil, nil, "重疊"},
		{"open", "decimal", []Predicate{{"lt", []any{5.0}}, {"ge", []any{5.0}}}, &ValueDomain{Kind: "range", Min: 0.0, Max: 10.0}, nil, ""},
		{"hole", "decimal", []Predicate{{"lt", []any{5.0}}, {"gt", []any{5.0}}}, &ValueDomain{Kind: "range", Min: 0.0, Max: 10.0}, nil, "缺口"},
		{"integer", "integer", []Predicate{{"le", []any{4.0}}, {"ge", []any{5.0}}}, &ValueDomain{Kind: "range", Min: 0.0, Max: 10.0}, nil, ""},
		{"enum", "string", []Predicate{{"in", []any{"A", "B"}}, {"eq", []any{"B"}}}, &ValueDomain{Kind: "enumeration"}, []string{"A", "B", "C"}, "缺少覆蓋值 C"},
	} {
		d := &Decision{Policy: "unique"}
		for _, p := range tt.predicates {
			d.Rows = append(d.Rows, DecisionRow{When: p})
		}
		problems, _ := AnalyzeDecision(d, tt.typ, tt.vd, tt.members)
		if tt.message == "" && len(problems) != 0 || tt.message != "" && !slices.ContainsFunc(problems, func(v string) bool { return strings.Contains(v, tt.message) }) {
			t.Errorf("%s: %v", tt.name, problems)
		}
	}
}
