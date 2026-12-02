package app

import (
	"context"
	"fmt"
	"github.com/cjw331819353-ux/SemNexus/internal/connectors"
	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/cjw331819353-ux/SemNexus/internal/store"
	"github.com/jackc/pgx/v5"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// columnTarget 讀取持久化目錄，保留字段已移除與資料源不支援取樣等狀態。
func columnTarget(ctx context.Context, tx pgx.Tx, field int64) (*profileTarget, bool, error) {
	v := &profileTarget{}
	var live bool
	err := tx.QueryRow(ctx, `SELECT d.id,coalesce(s.code,''),coalesce(s.kind,''),coalesce(d.schema_name,''),d.table_name,f.name,(d.sync_state='active' AND f.sync_state='active') FROM dataset_field f JOIN dataset d ON d.id=f.dataset_id LEFT JOIN data_source s ON s.id=d.data_source_id WHERE f.id=$1`, field).Scan(&v.Dataset, &v.Source, &v.Kind, &v.Schema, &v.Table, &v.Field, &live)
	return v, live, err
}

// sourceConnector 只接受 SQL 連接器，憑據繼續由現有來源配置解析，錯誤經遮蔽。
func (s *Service) sourceConnector(ctx context.Context, tx pgx.Tx, p *profileTarget) (*connectors.SQLConnector, []string, error) {
	if p.Kind != "sql" {
		return nil, nil, nil
	}
	src, err := s.GetSource(ctx, tx, p.Source)
	if err != nil {
		return nil, nil, err
	}
	b, err := connectors.Build(src.Kind, src.configRaw, src.CredentialRef)
	if err != nil {
		return nil, nil, err
	}
	sqlc, ok := b.Connector.(*connectors.SQLConnector)
	if !ok {
		return nil, b.Secrets, domain.Conflict("來源已變更為非 SQL 類型")
	}
	return sqlc, b.Secrets, nil
}

// observeColumn 從目錄中的單一欄位讀取有上限的樣本，對 missing、空來源及 API 記錄確切狀態。
func (s *Service) observeColumn(ctx context.Context, tx pgx.Tx, field int64, e *Evidence) ([]any, error) {
	p, active, err := columnTarget(ctx, tx, field)
	if err != nil {
		return nil, err
	}
	if !active {
		e.Result["reason"] = "欄位已消失"
		return nil, nil
	}
	c, secrets, err := s.sourceConnector(ctx, tx, p)
	if err != nil {
		return nil, err
	}
	if c == nil {
		e.State = "unsupported"
		return nil, nil
	}
	values, err := c.ColumnSample(ctx, connectors.DatasetRef{Schema: p.Schema, Table: p.Table, Columns: []string{p.Field}})
	if err != nil {
		e.Result["reason"] = connectors.Redact(err.Error(), secrets...)
		return nil, nil
	}
	return values, nil
}

// businessValue 將資料庫驅動回傳的 DECIMAL、日期、布林等值轉為屬性宣告的 JSON 型別。
func businessValue(typ string, v any) any {
	if v == nil {
		return nil
	}
	s := fmt.Sprint(v)
	switch typ {
	case "integer", "decimal", "currency", "percentage":
		if x, e := strconv.ParseFloat(s, 64); e == nil {
			return x
		}
	case "date":
		if len(s) >= 10 {
			if _, e := time.Parse(time.DateOnly, s[:10]); e == nil {
				return s[:10]
			}
		}
	case "boolean":
		if b, e := strconv.ParseBool(s); e == nil {
			return b
		}
	}
	return v
}

// lessObserved 對數值或已規範的字串比較，避免用字典序排列數值。
func lessObserved(a, b any) bool {
	if x, ok := a.(float64); ok {
		if y, ok := b.(float64); ok {
			return x < y
		}
	}
	return fmt.Sprint(a) < fmt.Sprint(b)
}

// VerifyField 核對空值、業務型別及值域，將最近狀態與不可變證據在同一事務寫入。
func (s *Service) VerifyField(ctx context.Context, tx pgx.Tx, p domain.Principal, id int64) (*Evidence, error) {
	var term, field int64
	var expr, filter *string
	err := tx.QueryRow(ctx, "SELECT term_id,field_id,expression,filter_expr FROM field_binding WHERE id=$1 FOR UPDATE", id).Scan(&term, &field, &expr, &filter)
	if store.IsNoRows(err) {
		return nil, domain.NotFound("字段綁定不存在")
	}
	if err != nil {
		return nil, err
	}
	e := &Evidence{Type: "field_profile", Kind: "field_binding", Subject: id, State: "inconclusive", Scope: map[string]any{"field_id": field, "sample_limit": connectors.ProfileLimit}, Result: map[string]any{}}
	a, err := loadAttrDef(ctx, tx, term)
	if err != nil {
		return nil, err
	}
	if a != nil && optional(a.Sensitivity) == "restricted" && !p.Has("reviewer") {
		return nil, domain.Forbidden("受限屬性的實際取值需要 reviewer 權限")
	}
	var values []any
	if expr == nil && filter == nil {
		values, err = s.observeColumn(ctx, tx, field, e)
	} else {
		e.State = "unsupported"
		e.Result["reason"] = "原始欄位取樣不支援自訂運算式"
	}
	if err != nil {
		return nil, err
	}
	if len(values) > 0 {
		seen := map[string]bool{}
		nulls, invalid := 0, 0
		var lo, hi any
		var members []string
		if a != nil {
			members, err = newChecker(ctx, tx).enumValues(term, a)
			if err != nil {
				return nil, err
			}
		}
		for _, v := range values {
			if v == nil {
				nulls++
				if a != nil && a.Nullable != nil && !*a.Nullable {
					invalid++
				}
				continue
			}
			if a != nil {
				typ := optional(a.DataType)
				v = businessValue(typ, v)
				if !domain.ValueFits(typ, "eq", v) || !a.ValueDomain.Contains(typ, v, members) {
					invalid++
				}
			}
			seen[fmt.Sprint(v)] = true
			if lo == nil || lessObserved(v, lo) {
				lo = v
			}
			if hi == nil || lessObserved(hi, v) {
				hi = v
			}
		}
		e.Result = map[string]any{"rows": len(values), "null_rate": float64(nulls) / float64(len(values)), "distinct": len(seen), "min": lo, "max": hi, "invalid": invalid}
		e.State = "passed"
		if invalid > 0 {
			e.State = "failed"
		}
	}
	if err = recordEvidence(ctx, tx, p, e); err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, `UPDATE field_binding SET verification_state=CASE $2::text WHEN 'passed' THEN 'data_verified' WHEN 'failed' THEN 'rejected' ELSE verification_state END,verified_at=$3,evidence_id=$4 WHERE id=$1`, id, e.State, e.At, e.ID)
	return e, err
}

// observedMapping 是同一欄位上的一個物理取值映射。
type observedMapping struct {
	ID, Field int64
	Op        string
	Values    []any
}

// matchesMapping 依現有操作符做覆蓋計數，包含 SQL LIKE 百分比與底線萬用字元。
func matchesMapping(m observedMapping, v any) bool {
	if v == nil {
		return false
	}
	x := fmt.Sprint(v)
	equal := slices.ContainsFunc(m.Values, func(a any) bool { return fmt.Sprint(a) == x })
	switch m.Op {
	case "in", "eq":
		return equal
	case "ne", "not_in":
		return !equal
	case "between":
		if len(m.Values) != 2 {
			return false
		}
		if _, ok := m.Values[0].(float64); ok {
			v = businessValue("decimal", v)
		}
		return !lessObserved(v, m.Values[0]) && !lessObserved(m.Values[1], v)
	case "like":
		if len(m.Values) == 1 {
			pattern := strings.NewReplacer("%", ".*", "_", ".").Replace(regexp.QuoteMeta(fmt.Sprint(m.Values[0])))
			ok, _ := regexp.MatchString("(?s)^"+pattern+"$", x)
			return ok
		}
	}
	return false
}

// VerifyMappings 彙總同一屬性各 value_of 成員的映射，每個物理欄位只抽樣一次，覆蓋率按來源行數加權。
func (s *Service) VerifyMappings(ctx context.Context, tx pgx.Tx, p domain.Principal, ref string, suggest bool) (*Evidence, error) {
	id, err := s.ResolveTermRef(ctx, tx, ref)
	if err != nil {
		return nil, err
	}
	var restricted bool
	err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM attribute_def WHERE sensitivity='restricted' AND (term_id=$1 OR term_id IN(SELECT to_term_id FROM term_relation WHERE from_term_id=$1 AND rel_type='value_of')))", id).Scan(&restricted)
	if err != nil {
		return nil, err
	}
	if restricted && !p.Has("reviewer") {
		return nil, domain.Forbidden("受限屬性需要 reviewer 權限")
	}
	rows, err := tx.Query(ctx, `SELECT id,field_id,operator,match_values FROM value_mapping WHERE term_id=$1 OR term_id IN(SELECT from_term_id FROM term_relation WHERE to_term_id=$1 AND rel_type='value_of') ORDER BY id FOR UPDATE`, id)
	if err != nil {
		return nil, err
	}
	ms, err := pgx.CollectRows(rows, pgx.RowToStructByPos[observedMapping])
	if err != nil {
		return nil, err
	}
	byField := map[int64][]observedMapping{}
	for _, m := range ms {
		byField[m.Field] = append(byField[m.Field], m)
	}
	fields, err := int64Column(ctx, tx, "SELECT DISTINCT field_id FROM field_binding WHERE term_id=$1 AND expression IS NULL AND filter_expr IS NULL", id)
	if err != nil {
		return nil, err
	}
	for _, field := range fields {
		if _, ok := byField[field]; !ok {
			byField[field] = nil
		}
	}
	e := &Evidence{Type: "value_coverage", Kind: "value_mapping", Subject: id, State: "inconclusive", Scope: map[string]any{"sample_limit": connectors.ProfileLimit}, Result: map[string]any{}}
	total, covered := 0, 0
	unmapped := map[string]int{}
	verified, failed := []int64{}, []int64{}
	complete := true
	for field, mappings := range byField {
		values, err := s.observeColumn(ctx, tx, field, e)
		if err != nil {
			return nil, err
		}
		if len(values) == 0 {
			complete = false
			continue
		}
		all := true
		for _, v := range values {
			if v == nil {
				continue
			}
			total++
			if slices.ContainsFunc(mappings, func(m observedMapping) bool { return matchesMapping(m, v) }) {
				covered++
			} else {
				all = false
				unmapped[fmt.Sprint(v)]++
			}
		}
		for _, m := range mappings {
			if all {
				verified = append(verified, m.ID)
			} else {
				failed = append(failed, m.ID)
			}
		}
	}
	e.Result["rows"] = total
	e.Result["covered"] = covered
	e.Result["unmapped_values"] = unmapped
	if total > 0 {
		e.Result["coverage"] = float64(covered) / float64(total)
		if complete {
			e.State = "passed"
		}
		if covered < total {
			e.State = "failed"
		}
	}
	if suggest {
		var pending []int64
		for value := range unmapped {
			var existing int64
			err := tx.QueryRow(ctx, "SELECT id FROM alias_suggestion WHERE alias_text=$1 AND term_id=$2 AND status='pending' LIMIT 1", value, id).Scan(&existing)
			if store.IsNoRows(err) {
				v, err := s.CreateSuggestion(ctx, tx, p, SuggestionIn{Alias: value, TermID: id, AliasType: "synonym", Source: "value_coverage", Reason: ptr("取值映射驗證發現未覆蓋值，請確認業務含義")})
				if err != nil {
					return nil, err
				}
				existing = v.ID
			} else if err != nil {
				return nil, err
			}
			pending = append(pending, existing)
		}
		slices.Sort(pending)
		e.Result["suggestions"] = pending
	}
	if err := recordEvidence(ctx, tx, p, e); err != nil {
		return nil, err
	}
	for state, ids := range map[string][]int64{"data_verified": verified, "rejected": failed} {
		if _, err := tx.Exec(ctx, "UPDATE value_mapping SET verification_state=$2,verified_at=$3,evidence_id=$4 WHERE id=ANY($1)", ids, state, e.At, e.ID); err != nil {
			return nil, err
		}
	}
	return e, nil
}
