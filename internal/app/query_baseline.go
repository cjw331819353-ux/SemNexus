package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/jackc/pgx/v5"
)

// baselineScope identifies an exact query population and, for grouped results, one ordered group of values.
type baselineScope struct {
	DimensionValues []string                  `json:"dimension_values"`
	Qualifiers      []string                  `json:"qualifiers"`
	Model           string                    `json:"model"`
	Release         string                    `json:"release"`
	Period          string                    `json:"period"`
	TimeRange       *domain.QueryRange        `json:"time_range"`
	Filters         []domain.QueryFilter      `json:"filters"`
	Parameters      map[string]map[string]any `json:"parameters"`
	Dimensions      []domain.QueryDimension   `json:"dimensions"`
	Group           []any                     `json:"group"`
}

// equalJSON compares public JSON values independent of map iteration order.
func equalJSON(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}

// canonicalFilters normalizes conjunction and membership order so the same selection matches across clients.
func canonicalFilters(filters []domain.QueryFilter, domainCode string) []string {
	out := []string{}
	for _, f := range filters {
		if !strings.Contains(f.Attr, ":") {
			f.Attr = domainCode + ":" + f.Attr
		}
		if f.Op == "in" || f.Op == "not_in" {
			f.Values = slices.Clone(f.Values)
			sort.Slice(f.Values, func(i, j int) bool {
				a, _ := json.Marshal(f.Values[i])
				b, _ := json.Marshal(f.Values[j])
				return string(a) < string(b)
			})
		}
		b, _ := json.Marshal(f)
		out = append(out, string(b))
	}
	slices.Sort(out)
	return out
}

// decode 載入可執行範圍，將歷史月份登記換為包含首尾的日期。未知的舊格式保留為人工證據。
func (b *baselineScope) decode(raw json.RawMessage) bool {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	dec.UseNumber()
	if err := dec.Decode(b); err != nil {
		return false
	}
	if b.Period != "" {
		date, err := time.Parse("2006-01", b.Period)
		if err != nil || b.TimeRange != nil {
			return false
		}
		b.TimeRange = &domain.QueryRange{Start: date.Format(time.DateOnly), End: date.AddDate(0, 1, -1).Format(time.DateOnly)}
	}
	return true
}

// applicable 依與實際查詢相同的授權矩陣解析基準範圍；有歧義的舊登記不能當作實測依據。
func (b *baselineScope) applicable(raw json.RawMessage, compiler *queryCompiler, metric int64) bool {
	if !b.decode(raw) {
		return false
	}
	q := compiler.spec
	domainCode, _, _ := strings.Cut(q.Model, ":")
	if b.Model != "" && b.Model != q.Model || b.Release != "" && b.Release != q.Release {
		return false
	}
	qualified := func(refs []string) []string {
		result := slices.Clone(refs)
		for i, ref := range result {
			if !strings.Contains(ref, ":") {
				if _, numeric := parsePositive(ref); !numeric {
					result[i] = domainCode + ":" + ref
				}
			}
		}
		slices.Sort(result)
		return slices.Compact(result)
	}
	if !slices.Equal(qualified(b.Qualifiers), qualified(q.Qualifiers)) || !slices.Equal(qualified(b.DimensionValues), qualified(q.DimensionValues)) {
		return false
	}
	for i := range b.Filters {
		d, err := compiler.authorized(b.Filters[i].QueryDimension, "filter", metric, compiler.allowed)
		if err != nil {
			return false
		}
		b.Filters[i].QueryDimension = domain.QueryDimension{Role: d.role.Code, Attr: d.attr.Domain + ":" + d.attr.Code}
	}
	if !equalJSON(b.TimeRange, q.TimeRange) || !slices.Equal(canonicalFilters(b.Filters, domainCode), canonicalFilters(q.Filters, domainCode)) {
		return false
	}
	if len(b.Parameters) != 0 || len(q.Parameters) != 0 {
		if !equalJSON(b.Parameters, q.Parameters) {
			return false
		}
	}
	if len(b.Dimensions) != len(q.Dimensions) || len(b.Group) != len(b.Dimensions) {
		return false
	}
	for i, d := range b.Dimensions {
		m, err := compiler.authorized(d, "group", metric, compiler.allowed)
		if err != nil || m.role.Code != q.Dimensions[i].Role || m.attr.Domain+":"+m.attr.Code != q.Dimensions[i].Attr {
			return false
		}
	}
	return true
}

// equalGroup 以原生 JSON 型別比對分組值；數字保留十進位精度，忽略資料庫補上的小數位。
func equalGroup(expected, actual []any) bool {
	if len(expected) != len(actual) {
		return false
	}
	for i, value := range expected {
		if n, ok := value.(json.Number); ok {
			other, ok := actual[i].(json.Number)
			if !ok || withinBaseline(other, n, "0") != "passed" {
				return false
			}
		} else if !equalJSON(value, actual[i]) {
			return false
		}
	}
	return true
}

// withinBaseline compares decimal rationals without rounding at the absolute tolerance boundary.
func withinBaseline(actual any, expected, tolerance json.Number) string {
	if actual == nil {
		return "inconclusive"
	}
	x, ok := new(big.Rat).SetString(fmt.Sprint(actual))
	e, okE := new(big.Rat).SetString(string(expected))
	tol, okT := new(big.Rat).SetString(string(tolerance))
	if !ok || !okE || !okT || tol.Sign() < 0 {
		return "inconclusive"
	}
	delta := new(big.Rat).Sub(x, e)
	delta.Abs(delta)
	if delta.Cmp(tol) <= 0 {
		return "passed"
	}
	return "failed"
}

// compareBaselines collects candidates before appending immutable per-baseline evidence in the same platform transaction.
func (q *queryCompiler) compareBaselines(ctx context.Context, tx pgx.Tx, p domain.Principal, t *TermOut, run *Evidence, rows []QueryRow, truncated bool) ([]*Evidence, error) {
	type base struct {
		id                  int64
		scope               json.RawMessage
		expected, tolerance string
	}
	res, err := tx.Query(ctx, `SELECT id,scope,result->>'expected',result->>'tolerance' FROM semantic_evidence WHERE evidence_type='metric_baseline' AND subject_kind='metric' AND subject_id=$1 AND subject_version=$2 AND (expires_at IS NULL OR expires_at>now()) ORDER BY id`, t.ID, t.Version)
	if err != nil {
		return nil, err
	}
	bases, err := pgx.CollectRows(res, func(r pgx.CollectableRow) (base, error) {
		var b base
		err := r.Scan(&b.id, &b.scope, &b.expected, &b.tolerance)
		return b, err
	})
	if err != nil {
		return nil, err
	}
	out := []*Evidence{}
	for _, b := range bases {
		if q.replay != nil && b.id != q.replay.id {
			continue
		}
		var scope baselineScope
		if !scope.applicable(b.scope, q, t.ID) {
			continue
		}
		var actual any
		reason := "group_absent"
		for _, r := range rows {
			if len(scope.Group) == 0 || equalGroup(scope.Group, r.Dimensions) {
				actual = r.Value
				reason = "null_or_non_numeric"
				break
			}
		}
		if reason == "group_absent" && truncated {
			reason = "group_outside_returned_page"
		}
		state := withinBaseline(actual, json.Number(b.expected), json.Number(b.tolerance))
		result := map[string]any{"baseline_id": b.id, "execution_id": run.ID, "expected": json.Number(b.expected), "tolerance": json.Number(b.tolerance), "actual": actual}
		if state == "inconclusive" {
			result["reason"] = reason
		}
		e := &Evidence{Type: "metric_baseline_check", Kind: "metric", Subject: t.ID, Version: &t.Version, State: state, Scope: run.Scope, Result: result}
		if err := recordEvidence(ctx, tx, p, e); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, nil
}
