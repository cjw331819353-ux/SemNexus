package app

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cjw331819353-ux/SemNexus/internal/connectors"
	"github.com/cjw331819353-ux/SemNexus/internal/domain"
)

// queryMember is a dimension authorized for a specific role, operation and root metric.
type queryMember struct {
	role ModelRole
	attr *TermRefOut
}
type queryCompiler struct {
	rootID         int64
	selectedValues []int64
	directRules    map[int64]bool
	replay         *baselineReplay
	*queryCatalog
	spec    domain.QuerySpec
	allowed []*TermRefOut // 已選指標准許的維度，供執行與基準比對共同消歧。
	groups  []queryMember
	filters []queryMember
	params  []any
	leaves  []string
	cache   map[string]int
}
type metricContext struct {
	window  queryWindow
	rules   []int64
	anchor  int64
	offsets []queryOffset
}

// param creates an internal positional marker, later rewritten in the exact order it appears in the final query.
func (q *queryCompiler) param(v any) string {
	n := len(q.params)
	q.params = append(q.params, v)
	return fmt.Sprintf("\x00%d\x00", n)
}

// dateValue binds an ISO date explicitly, independent of the driver's session date format.
func (q *queryCompiler) dateValue(s string) string {
	p := q.param(s)
	if q.connector.MetricDialect() == "oracle" {
		return "TO_DATE(" + p + ",'YYYY-MM-DD')"
	}
	return "CAST(" + p + " AS DATE)"
}

// calendarBound 將有時區來源的業務午夜轉成同一瞬間，無時區欄位則比較來源本地日曆。
func (q *queryCompiler) calendarBound(anchor int64, day time.Time) (string, error) {
	typ := strings.ToUpper(q.bound[anchor].DataType)
	oracle := q.connector.MetricDialect() == "oracle"
	if !(oracle && strings.Contains(typ, "TIME ZONE") || q.connector.MetricDialect() == "mysql" && strings.HasPrefix(typ, "TIMESTAMP")) {
		return q.dateValue(day.Format(time.DateOnly)), nil
	}
	attr, err := q.asset(anchor)
	if err != nil {
		return "", err
	}
	a := attr.Spec.(*AttributeSpecOut)
	owner, err := q.asset(a.Entity.ID)
	if err != nil {
		return "", err
	}
	zone := optional(owner.Spec.(*EntitySpecOut).Timezone)
	if zone == "" {
		zone = "UTC"
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return "", domain.Invalid("時間錨點時區無效 %s", zone)
	}
	midnight := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, loc)
	if oracle {
		return "TO_TIMESTAMP_TZ(" + q.param(midnight.Format("2006-01-02 15:04:05 -07:00")) + ",'YYYY-MM-DD HH24:MI:SS TZH:TZM')", nil
	}
	return "FROM_UNIXTIME(" + q.param(midnight.Unix()) + ")", nil
}

// alignedDate translates prior-period calendar dimensions back onto the requested period's labels.
func (q *queryCompiler) alignedDate(x string, offsets []queryOffset) string {
	for i := len(offsets) - 1; i >= 0; i-- {
		o := offsets[i]
		n := -o.days
		unit := "DAY"
		if o.months != 0 {
			n = -o.months
			unit = "MONTH"
		}
		if q.connector.MetricDialect() == "oracle" {
			if unit == "DAY" {
				x = fmt.Sprintf("(%s + %d)", x, n)
			} else {
				first := fmt.Sprintf("ADD_MONTHS(TRUNC(%s,'MM'),%d)", x, n)
				x = fmt.Sprintf("(LEAST(%s + (TRUNC(%s)-TRUNC(%s,'MM')), LAST_DAY(%s)) + (CAST(%s AS DATE)-TRUNC(%s)))", first, x, x, first, x, x)
			}
		} else {
			x = fmt.Sprintf("DATE_ADD(%s, INTERVAL %d %s)", x, n, unit)
		}
	}
	return x
}

// column compiles either a frozen direct binding or a derived attribute's approved expression and reachable references.
func (q *queryCompiler) column(s *queryScan, id int64, via []string, bridge bool, depth int) (string, error) {
	if depth > 24 {
		return "", domain.Invalid("衍生屬性依賴過深或成環")
	}
	t, err := q.asset(id)
	if err != nil {
		return "", err
	}
	a, ok := t.Spec.(*AttributeSpecOut)
	if !ok || a.Entity == nil {
		return "", domain.Invalid("屬性 %s 未綁定實體", t.Code)
	}
	if a.Kind == "derived" && a.Expression != nil {
		tree, _, err := domain.ParseFormulaAST(*a.Expression)
		if err != nil {
			return "", domain.Invalid("屬性 %s 的發布公式無效", t.Code)
		}
		expr, err := renderFormula(tree, "null", func(name string) (metricExpr, error) {
			if !strings.Contains(name, ":") {
				name = t.Domain + ":" + name
			}
			var rid int64
			err := q.tx.QueryRow(q.ctx, "SELECT id FROM release_term WHERE release_id=$1 AND term_type IN('attribute','dimension') AND snapshot#>>'{term,domain}'||':'||(snapshot#>>'{term,code}')=$2", q.release, name).Scan(&rid)
			if err != nil {
				return metricExpr{}, domain.Invalid("衍生屬性的引用 %s 不在發布中", name)
			}
			dep, err := q.asset(rid)
			if err != nil {
				return metricExpr{}, err
			}
			def, ok := dep.Spec.(*AttributeSpecOut)
			if !ok || def.Entity == nil {
				return metricExpr{}, domain.Invalid("無效的衍生屬性依賴")
			}
			route := via
			if def.Entity.ID != a.Entity.ID {
				route = nil
			}
			v, err := q.column(s, rid, route, bridge, depth+1)
			return metricExpr{value: v}, err
		})
		return expr.value, err
	}
	alias, err := s.route(a.Entity.ID, via, bridge)
	if err != nil {
		return "", err
	}
	field, err := q.field(id, a.Entity.ID)
	return alias + "." + field, err
}

// dimension resolves the exact role path, including bridge identities and comparison-period date alignment.
func (q *queryCompiler) dimension(s *queryScan, m queryMember, ctx metricContext) (string, error) {
	bridge := m.role.Kind == "bridge"
	if bridge {
		keys := []string{}
		for _, k := range m.role.Dedup {
			key, err := q.field(k.ID, m.role.Entity.ID)
			if err != nil {
				return "", err
			}
			keys = append(keys, key)
		}
		if len(keys) == 0 {
			return "", domain.Invalid("橋接角色缺少去重鍵")
		}
		a, err := q.asset(m.attr.ID)
		if err != nil {
			return "", err
		}
		if a.Spec.(*AttributeSpecOut).Kind != "derived" {
			field, err := q.field(m.attr.ID, m.role.Entity.ID)
			if err != nil {
				return "", err
			}
			tab, err := q.table(m.role.Entity.ID)
			if err != nil {
				return "", err
			}
			ids := strings.Join(keys, ",")
			cols := ids
			if !slices.Contains(keys, field) {
				cols += "," + field
			}
			guard := "SELECT 1 FROM (SELECT DISTINCT " + cols + " FROM " + q.name(tab) + ") bridge_members GROUP BY " + ids + " HAVING COUNT(*)>1"
			for _, k := range keys {
				guard += " OR " + k + " IS NULL"
			}
			guard += q.rowLimit(1)
			if !slices.Contains(q.guards, guard) {
				q.guards = append(q.guards, guard)
			}
		}
	}
	v, err := q.column(s, m.attr.ID, m.role.Via, bridge, 0)
	if err != nil {
		return "", err
	}
	if len(ctx.offsets) > 0 && (m.role.Kind == "time" || m.attr.ID == ctx.anchor) {
		t, _ := q.asset(m.attr.ID)
		a := t.Spec.(*AttributeSpecOut)
		switch optional(a.DataType) {
		case "date", "datetime", "timestamp":
			v = q.alignedDate(v, ctx.offsets)
		default:
			return "", domain.Invalid("對比日期分組需要有日期型別的時間角色屬性")
		}
	}
	return v, nil
}

// decimalParam 依十進位有效位數綁定常數。MySQL 與 StarRocks 對 DECIMAL 與字串的隱式比較可能轉成浮點數。
func (q *queryCompiler) decimalParam(n json.Number) (string, error) {
	if integer, err := n.Int64(); err == nil {
		return q.param(integer), nil
	}
	raw, exp, hasExp := strings.Cut(strings.ToLower(n.String()), "e")
	whole, fraction, _ := strings.Cut(strings.TrimPrefix(raw, "-"), ".")
	digits := strings.TrimLeft(whole+fraction, "0")
	if digits == "" {
		return q.param(0), nil
	}
	exponent := 0
	if hasExp {
		var err error
		exponent, err = strconv.Atoi(exp)
		if err != nil || exponent < -1000 || exponent > 1000 {
			return "", domain.Invalid("數值參數超出來源可表示的範圍")
		}
	}
	significant := strings.TrimRight(digits, "0")
	scale := len(fraction) - exponent - (len(digits) - len(significant))
	precision := max(0, len(significant)-scale) + max(0, scale)
	// Oracle 按 NUMBER 解讀純整數字串；以十的整數次方還原小數，獨立於連線的 NLS 小數符號。
	if q.connector.MetricDialect() == "oracle" {
		if len(significant) > 38 || len(significant)-scale > 126 || len(significant)-scale < -129 {
			return "", domain.Invalid("數值參數超出 Oracle NUMBER 精度")
		}
		if strings.HasPrefix(raw, "-") {
			significant = "-" + significant
		}
		return fmt.Sprintf("(TO_NUMBER(%s) * POWER(10,%d))", q.param(significant), -scale), nil
	}
	maxP, maxS := 65, 30
	if q.connector.MetricDialect() == "starrocks" {
		maxP, maxS = 38, 38
	}
	scale = max(0, scale)
	if precision > maxP || scale > maxS {
		return "", domain.Invalid("數值參數超出來源 DECIMAL 精度")
	}
	return fmt.Sprintf("CAST(%s AS DECIMAL(%d,%d))", q.param(n.String()), precision, scale), nil
}

// typedParam checks a filter value against the published attribute type before constructing a driver binding.
func (q *queryCompiler) typedParam(typ, op string, v any) (string, error) {
	if n, ok := v.(json.Number); ok {
		if typ == "integer" {
			i, e := n.Int64()
			if e != nil {
				return "", domain.Invalid("篩選值需要整數")
			}
			return q.param(i), nil
		}
		f, e := n.Float64()
		if e != nil || !domain.ValueFits(typ, op, f) {
			return "", domain.Invalid("篩選值不符合 %s", typ)
		}
		return q.decimalParam(n)
	}
	if !domain.ValueFits(typ, op, v) || v == nil {
		return "", domain.Invalid("篩選值不符合 %s", typ)
	}
	switch x := v.(type) {
	case string:
		if typ == "date" {
			return q.dateValue(x), nil
		}
		if typ == "datetime" || typ == "timestamp" {
			var parsed time.Time
			var err error
			for _, layout := range []string{time.RFC3339Nano, time.DateTime, "2006-01-02T15:04:05"} {
				parsed, err = time.Parse(layout, x)
				if err == nil {
					break
				}
			}
			if err != nil {
				return "", domain.Invalid("無效的時間值")
			}
			return q.param(parsed), nil
		}
	case bool:
		if x {
			return q.param(1), nil
		}
		return q.param(0), nil
	case float64, int64, int:
	default:
		return "", domain.Invalid("篩選值必須為純量")
	}
	return q.param(v), nil
}

// predicate implements the same operator and arity rules as published model conditions.
func (q *queryCompiler) predicate(col, typ, op string, values []any) (string, error) {
	if len(values) > 100 {
		return "", domain.Invalid("單一條件最多 100 個值")
	}
	_, err := domain.ParseCondition(map[string]any{"attr": "a", "op": op, "values": values}, "filter")
	if err != nil {
		return "", domain.Invalid("%v", err)
	}
	p := []string{}
	for _, v := range values {
		a, err := q.typedParam(typ, op, v)
		if err != nil {
			return "", err
		}
		p = append(p, a)
	}
	switch op {
	case "is_null":
		return col + " IS NULL", nil
	case "not_null":
		return col + " IS NOT NULL", nil
	case "in", "not_in":
		return col + " " + map[string]string{"in": "IN", "not_in": "NOT IN"}[op] + " (" + strings.Join(p, ",") + ")", nil
	case "between":
		return col + " BETWEEN " + p[0] + " AND " + p[1], nil
	}
	return col + " " + map[string]string{"eq": "=", "ne": "<>", "lt": "<", "le": "<=", "gt": ">", "ge": ">=", "like": "LIKE"}[op] + " " + p[0], nil
}

// rule builds a filter from a released rule and isolated parameter overrides, traversing referenced rules in the same release.
func (q *queryCompiler) rule(s *queryScan, id int64, depth int) (string, error) {
	if depth > 24 {
		return "", domain.Invalid("規則依賴過深或成環")
	}
	t, err := q.asset(id)
	if err != nil {
		return "", err
	}
	r, ok := t.Spec.(*RuleSpecOut)
	if !ok || r.Mode != "compile_to_filter" {
		return "", domain.Invalid("規則 %s 不可用於查詢", t.Code)
	}
	full := t.Domain + ":" + t.Code
	over := q.spec.Parameters[full]
	if over != nil {
		q.usedRules[full] = true
	}
	if v, ok := q.spec.Parameters[t.Code]; ok {
		if over != nil {
			return "", domain.Invalid("規則參數重複")
		}
		over = v
		q.usedRules[t.Code] = true
	}
	d, err := describeRule(r, over)
	if err != nil {
		return "", err
	}
	vals := d["parameter_values"].(map[string]any)
	for _, p := range r.Parameters {
		if p.Required && vals[p.Code] == nil {
			return "", domain.Invalid("規則參數 %s 必填", p.Code)
		}
	}
	cond, err := domain.ParseCondition(r.Condition, "rule")
	if err != nil {
		return "", domain.Invalid("%v", err)
	}
	return q.condition(s, cond, vals, depth)
}

// valueCondition 用已發布的 value_of 及對應來源值映射將 dim_value 規則轉為具型別的條件。
func (q *queryCompiler) valueCondition(s *queryScan, id int64, direct bool) (string, error) {
	t, err := q.asset(id)
	if err != nil {
		return "", err
	}
	if t.TermType != "dim_value" {
		return "", domain.Invalid("條件需要分類取值")
	}
	var owners []*TermRefOut
	var mappings []struct {
		Ref    string `json:"dataset_ref"`
		Field  string `json:"field"`
		Op     string `json:"operator"`
		Values []any  `json:"values"`
		State  string `json:"verification_state"`
	}
	err = q.tx.QueryRow(q.ctx, `SELECT coalesce((SELECT jsonb_agg(r->'to') FROM jsonb_array_elements(snapshot->'relations') r WHERE r->>'rel_type'='value_of'),'[]'),coalesce(snapshot->'value_mappings','[]') FROM release_term WHERE release_id=$1 AND id=$2`, q.release, id).Scan(&owners, &mappings)
	if err != nil {
		return "", err
	}
	if len(owners) != 1 {
		return "", domain.Invalid("取值 %s 需要唯一的 value_of 屬性", t.Code)
	}
	owner := owners[0]
	var via []string
	bridge := false
	if direct {
		member, err := q.authorized(domain.QueryDimension{Attr: owner.Domain + ":" + owner.Code}, "filter", q.rootID, q.allowed)
		if err != nil {
			return "", err
		}
		via = member.role.Via
		bridge = member.role.Kind == "bridge"
	}
	col, err := q.column(s, owner.ID, via, bridge, 0)
	if err != nil {
		return "", err
	}
	bind := q.bound[owner.ID]
	if bind.Ref == "" {
		return "", domain.Invalid("值映射需要直接物理綁定")
	}
	a, _ := q.asset(owner.ID)
	typ := optional(a.Spec.(*AttributeSpecOut).DataType)
	conditions := []string{}
	for _, m := range mappings {
		if m.Ref != bind.Ref || m.Field != bind.Field {
			continue
		}
		if m.State == "stale" || m.State == "rejected" {
			return "", domain.Conflict("值映射 %s 需要複驗", t.Code)
		}
		vals := slices.Clone(m.Values)
		for i, v := range vals {
			vals[i] = businessValue(typ, v)
		}
		pred, err := q.predicate(col, typ, m.Op, vals)
		if err != nil {
			return "", err
		}
		conditions = append(conditions, pred)
	}
	if len(conditions) == 0 {
		return "", domain.Invalid("取值 %s 在發布資料集上缺少映射", t.Code)
	}
	tab, err := q.table(a.Spec.(*AttributeSpecOut).Entity.ID)
	if err != nil {
		return "", err
	}
	var stale bool
	err = q.tx.QueryRow(q.ctx, `SELECT EXISTS(SELECT FROM value_mapping v JOIN dataset_field f ON f.id=v.field_id WHERE v.term_id=$1 AND f.dataset_id=$2 AND f.name=$3 AND v.verification_state IN('stale','rejected'))`, id, tab.id, bind.Field).Scan(&stale)
	if err != nil {
		return "", err
	}
	if stale {
		return "", domain.Conflict("取值 %s 的來源映射已漂移", t.Code)
	}
	return "(" + strings.Join(conditions, " OR ") + ")", nil
}

// condition recursively renders a typed condition tree; enum values and parameter references remain bound data.
func (q *queryCompiler) condition(s *queryScan, n *domain.Condition, params map[string]any, depth int) (string, error) {
	if depth > 48 {
		return "", domain.Invalid("條件樹過深")
	}
	if n.Not != nil {
		x, err := q.condition(s, n.Not, params, depth+1)
		return "(NOT " + x + ")", err
	}
	if len(n.And) > 0 || len(n.Or) > 0 {
		children, op := n.And, " AND "
		if len(n.Or) > 0 {
			children, op = n.Or, " OR "
		}
		parts := []string{}
		for _, child := range children {
			x, err := q.condition(s, child, params, depth+1)
			if err != nil {
				return "", err
			}
			parts = append(parts, x)
		}
		return "(" + strings.Join(parts, op) + ")", nil
	}
	if n.Term != nil {
		r, err := attrRef(n.Term)
		if err != nil {
			return "", err
		}
		return q.valueCondition(s, r.ID, false)
	}
	r, err := attrRef(n.Attr)
	if err != nil {
		return "", err
	}
	col, err := q.column(s, r.ID, n.Via, false, 0)
	if err != nil {
		return "", err
	}
	t, _ := q.asset(r.ID)
	vals := slices.Clone(n.Values)
	for i, v := range vals {
		if p, ok := v.(map[string]any); ok {
			code, _ := p["param"].(string)
			vals[i] = params[code]
			if vals[i] == nil {
				return "", domain.Invalid("規則參數 %s 缺少值", code)
			}
		}
	}
	return q.predicate(col, optional(t.Spec.(*AttributeSpecOut).DataType), n.Op, vals)
}

// leaf aggregates a single measure at its own grain, including date bounds, rule predicates and optional snapshot ranking.
func (q *queryCompiler) leaf(t *TermOut, m *MetricSpecOut, ctx metricContext) (metricExpr, error) {
	if m.Measure == nil {
		return metricExpr{}, domain.Invalid("原子指標 %s 缺少度量", t.Code)
	}
	if ctx.anchor == 0 && len(ctx.offsets) > 0 {
		a, err := q.metricAnchor(t.ID, map[int64]bool{})
		if err != nil {
			return metricExpr{}, err
		}
		if a != nil {
			ctx.anchor = a.ID
		}
	}
	s := &queryScan{c: q.queryCatalog, aliases: map[string]string{}}
	dims, labels, where := []string{}, []string{}, []string{}
	for i, g := range q.groups {
		x, err := q.dimension(s, g, ctx)
		if err != nil {
			return metricExpr{}, err
		}
		label := fmt.Sprintf("d%d", i)
		dims = append(dims, x+" AS "+label)
		labels = append(labels, label)
	}
	for i, f := range q.spec.Filters {
		x, err := q.dimension(s, q.filters[i], ctx)
		if err != nil {
			return metricExpr{}, err
		}
		a, _ := q.asset(q.filters[i].attr.ID)
		p, err := q.predicate(x, optional(a.Spec.(*AttributeSpecOut).DataType), f.Op, f.Values)
		if err != nil {
			return metricExpr{}, err
		}
		where = append(where, p)
	}
	for _, id := range q.selectedValues {
		p, err := q.valueCondition(s, id, true)
		if err != nil {
			return metricExpr{}, err
		}
		where = append(where, p)
	}
	for _, id := range ctx.rules {
		if q.directRules[id] {
			rule, err := q.asset(id)
			if err != nil {
				return metricExpr{}, err
			}
			measure, err := q.asset(m.Measure.ID)
			if err != nil {
				return metricExpr{}, err
			}
			subject := measure.Spec.(*AttributeSpecOut).Entity
			ruleSpec, ok := rule.Spec.(*RuleSpecOut)
			if !ok || ruleSpec.Entity == nil || subject == nil {
				return metricExpr{}, domain.Invalid("限定條件與度量都需要作用對象")
			}
			if _, err = q.path(subject.ID, ruleSpec.Entity.ID, nil, false); err != nil {
				return metricExpr{}, err
			}
		}
		p, err := q.rule(s, id, 0)
		if err != nil {
			return metricExpr{}, err
		}
		where = append(where, p)
	}
	x, err := q.column(s, m.Measure.ID, nil, false, 0)
	if err != nil {
		return metricExpr{}, err
	}
	agg := optional(m.Aggregation)
	snap := agg == "first" || agg == "last"
	var anchor string
	if !ctx.window.start.IsZero() || snap {
		anchorID := ctx.anchor
		if anchorID == 0 {
			a, err := q.metricAnchor(t.ID, map[int64]bool{})
			if err != nil {
				return metricExpr{}, err
			}
			if a == nil {
				return metricExpr{}, domain.Invalid("指標 %s 無可執行的時間錨點", t.Code)
			}
			anchorID = a.ID
		}
		ctx.anchor = anchorID
		anchor, err = q.column(s, anchorID, nil, false, 0)
		if err != nil {
			return metricExpr{}, err
		}
		if !ctx.window.start.IsZero() {
			lo, err := q.calendarBound(anchorID, ctx.window.start)
			if err != nil {
				return metricExpr{}, err
			}
			hi, err := q.calendarBound(anchorID, ctx.window.end.AddDate(0, 0, 1))
			if err != nil {
				return metricExpr{}, err
			}
			where = append(where, anchor+">="+lo, anchor+"<"+hi)
		}
		if snap {
			where = append(where, anchor+" IS NOT NULL")
		}
	}
	if optional(m.Additivity) == "semi_additive" {
		for _, d := range m.NonAdditive {
			fixed := snap && d.ID == ctx.anchor || slices.ContainsFunc(q.groups, func(g queryMember) bool { return g.attr.ID == d.ID })
			for i, f := range q.spec.Filters {
				if q.filters[i].attr.ID == d.ID && (f.Op == "eq" || f.Op == "in" && len(f.Values) == 1) {
					fixed = true
				}
			}
			if !fixed {
				return metricExpr{}, domain.Invalid("半可加指標 %s 需要按 %s 分組或固定單一值", t.Code, d.Code)
			}
		}
	}
	if optional(m.NullPolicy) == "as_zero" {
		x = "COALESCE(" + x + ",0)"
	}
	cols := append(slices.Clone(dims), x+" AS mv")
	if snap {
		cols = append(cols, anchor+" AS mt")
	}
	at, _ := q.asset(m.Measure.ID)
	owner := at.Spec.(*AttributeSpecOut).Entity.ID
	distinct := ""
	if s.bridge || owner != q.model.Fact.ID {
		ent, err := q.asset(owner)
		if err != nil {
			return metricExpr{}, err
		}
		e := ent.Spec.(*EntitySpecOut)
		if err := q.entityKeys(ent, e); err != nil {
			return metricExpr{}, err
		}
		if len(e.Keys) == 0 {
			return metricExpr{}, domain.Invalid("跨粒度聚合需要凍結的實體主鍵")
		}
		distinct = "DISTINCT "
		for i, k := range e.Keys {
			a, err := q.column(s, k.ID, nil, false, 0)
			if err != nil {
				return metricExpr{}, err
			}
			cols = append(cols, fmt.Sprintf("%s AS k%d", a, i))
			if owner != q.model.Fact.ID {
				where = append(where, a+" IS NOT NULL")
			}
		}
	}
	tab, err := q.table(q.model.Fact.ID)
	if err != nil {
		return metricExpr{}, err
	}
	raw := "SELECT " + distinct + strings.Join(cols, ",") + " FROM " + q.name(tab) + " t0" + strings.Join(s.joins, "")
	if len(where) > 0 {
		raw += " WHERE " + strings.Join(where, " AND ")
	}
	prefix, group := "", ""
	if len(labels) > 0 {
		prefix = strings.Join(labels, ",") + ","
		group = " GROUP BY " + strings.Join(labels, ",")
	}
	expr := ""
	switch agg {
	case "sum", "count", "avg", "min", "max":
		expr = strings.ToUpper(agg) + "(mv)"
	case "count_distinct":
		expr = "COUNT(DISTINCT mv)"
	case "first", "last":
		partition := ""
		if len(labels) > 0 {
			partition = "PARTITION BY " + strings.Join(labels, ",") + " "
		}
		order := "ASC"
		if agg == "last" {
			order = "DESC"
		}
		raw = "SELECT " + prefix + "mv,DENSE_RANK() OVER (" + partition + "ORDER BY mt " + order + ") AS rk FROM (" + raw + ") snap_values"
		expr = "SUM(CASE WHEN rk=1 THEN mv END)"
	default:
		return metricExpr{}, domain.Invalid("無法執行聚合 %s", agg)
	}
	if optional(m.NullPolicy) == "as_zero" {
		expr = "COALESCE(" + expr + ",0)"
	}
	leaf := "SELECT " + prefix + expr + " AS v FROM (" + raw + ") raw_values" + group
	idx := len(q.leaves)
	if idx >= 64 {
		return metricExpr{}, domain.Invalid("指標展開超過 64 個聚合")
	}
	q.leaves = append(q.leaves, leaf)
	return metricExpr{value: fmt.Sprintf("m%d", idx)}, nil
}

// metric recursively expands metric definitions into independently grouped leaves and a final numeric expression.
func (q *queryCompiler) metric(id int64, ctx metricContext, depth int) (metricExpr, error) {
	if depth > 24 {
		return metricExpr{}, domain.Invalid("指標依賴過深或成環")
	}
	t, err := q.asset(id)
	if err != nil {
		return metricExpr{}, err
	}
	m, ok := t.Spec.(*MetricSpecOut)
	if !ok {
		return metricExpr{}, domain.Invalid("指標 %s 缺少發布口徑", t.Code)
	}
	if ctx.anchor == 0 && m.TimeAttr != nil {
		ctx.anchor = m.TimeAttr.ID
	}
	switch m.Kind {
	case "atomic":
		key := fmt.Sprintf("%d/%s/%s/%v/%d/%v", id, ctx.window.start, ctx.window.end, ctx.rules, ctx.anchor, ctx.offsets)
		if n, ok := q.cache[key]; ok {
			return metricExpr{value: fmt.Sprintf("m%d", n)}, nil
		}
		expr, err := q.leaf(t, m, ctx)
		if err == nil {
			q.cache[key] = len(q.leaves) - 1
		}
		return expr, err
	case "derived":
		if m.Base == nil {
			return metricExpr{}, domain.Invalid("派生缺少基礎指標")
		}
		if m.TimePeriod != nil {
			p, err := q.asset(m.TimePeriod.ID)
			if err != nil {
				return metricExpr{}, err
			}
			ctx.window, err = narrowWindow(p, ctx.window)
			if err != nil {
				return metricExpr{}, err
			}
		}
		ctx.rules = slices.Clone(ctx.rules)
		for _, r := range m.Modifiers {
			ctx.rules = append(ctx.rules, r.ID)
		}
		v, err := q.metric(m.Base.ID, ctx, depth+1)
		return nullOperand(v, m), err
	case "composite":
		tree := m.FormulaAST
		if tree == nil && m.Formula != nil {
			tree, _, err = domain.ParseFormulaAST(*m.Formula)
			if err != nil {
				return metricExpr{}, domain.Invalid("發布公式無法解析")
			}
		}
		return renderFormula(tree, optional(m.ZeroDivision), func(name string) (metricExpr, error) {
			if !strings.Contains(name, ":") {
				name = t.Domain + ":" + name
			}
			for _, r := range m.FormulaRefs {
				if r.Domain+":"+r.Code == name {
					v, err := q.metric(r.ID, ctx, depth+1)
					return nullOperand(v, m), err
				}
			}
			return metricExpr{}, domain.Invalid("公式引用 %s 缺少凍結版本", name)
		})
	case "comparison":
		if m.Base == nil || ctx.window.start.IsZero() {
			return metricExpr{}, domain.Invalid("比較指標需要基礎指標及 time_range")
		}
		o, err := offsetFor(m.Comparison)
		if err != nil {
			return metricExpr{}, err
		}
		prior := ctx
		prior.window = shiftWindow(ctx.window, o)
		prior.offsets = append(slices.Clone(ctx.offsets), o)
		b, err := q.metric(m.Base.ID, prior, depth+1)
		if err != nil {
			return metricExpr{}, err
		}
		b = nullOperand(b, m)
		if m.Comparison.Output == "value" {
			return b, nil
		}
		a, err := q.metric(m.Base.ID, ctx, depth+1)
		if err != nil {
			return metricExpr{}, err
		}
		a = nullOperand(a, m)
		delta := metricExpr{value: "(" + a.value + "-" + b.value + ")", bad: combineErrors([]metricExpr{a, b})}
		if m.Comparison.Output == "diff" {
			return delta, nil
		}
		return division(delta, b, optional(m.ZeroDivision))
	}
	return metricExpr{}, domain.Invalid("無法執行指標種類 %s", m.Kind)
}

// numericResult 區分可保留任意十進位精度的數值和日期型 min/max，逐層沿基礎指標辨識。
func (q *queryCompiler) numericResult(id int64, depth int) (bool, error) {
	if depth > 24 {
		return false, domain.Invalid("指標依賴過深")
	}
	t, err := q.asset(id)
	if err != nil {
		return false, err
	}
	m := t.Spec.(*MetricSpecOut)
	if m.Base != nil && (m.Kind == "derived" || m.Kind == "comparison" && m.Comparison != nil && m.Comparison.Output == "value") {
		return q.numericResult(m.Base.ID, depth+1)
	}
	if m.Kind == "atomic" && (optional(m.Aggregation) == "min" || optional(m.Aggregation) == "max") && m.Measure != nil {
		a, err := q.asset(m.Measure.ID)
		if err != nil {
			return false, err
		}
		return slices.Contains(domain.NumericDataTypes, optional(a.Spec.(*AttributeSpecOut).DataType)), nil
	}
	return true, nil
}

// compile pivots each aggregate onto shared group keys, then computes the formula and applies deterministic result limits.
func (q *queryCompiler) compile(id int64, w queryWindow) (connectors.MetricSQL, error) {
	q.rootID = id
	if len(q.spec.DimensionValues) > 32 {
		return connectors.MetricSQL{}, domain.Invalid("最多 32 個維度值")
	}
	for _, ref := range q.spec.DimensionValues {
		if !strings.Contains(ref, ":") {
			if _, numeric := parsePositive(ref); !numeric {
				ref = q.model.Fact.Domain + ":" + ref
			}
		}
		value, err := q.ref(ref, "dim_value")
		if err != nil {
			return connectors.MetricSQL{}, err
		}
		t, err := q.asset(value)
		if err != nil {
			return connectors.MetricSQL{}, err
		}
		if t.Visibility == "internal" {
			return connectors.MetricSQL{}, domain.Invalid("維度值未公開")
		}
		if !slices.Contains(q.selectedValues, value) {
			q.selectedValues = append(q.selectedValues, value)
		}
	}
	ctx := metricContext{window: w}
	q.directRules = map[int64]bool{}
	if len(q.spec.Qualifiers) > 32 {
		return connectors.MetricSQL{}, domain.Invalid("最多 32 個限定條件")
	}
	for _, ref := range q.spec.Qualifiers {
		if !strings.Contains(ref, ":") {
			if _, numeric := parsePositive(ref); !numeric {
				ref = q.model.Fact.Domain + ":" + ref
			}
		}
		rid, err := q.ref(ref, "rule")
		if err != nil {
			return connectors.MetricSQL{}, err
		}
		t, err := q.asset(rid)
		if err != nil {
			return connectors.MetricSQL{}, err
		}
		rule, ok := t.Spec.(*RuleSpecOut)
		if !ok || rule.Kind != "filter" || rule.Mode != "compile_to_filter" || rule.Entity == nil || t.Visibility == "internal" {
			return connectors.MetricSQL{}, domain.Invalid("%s 不是可用的限定條件", ref)
		}
		if _, err = q.path(q.model.Fact.ID, rule.Entity.ID, nil, false); err != nil {
			return connectors.MetricSQL{}, err
		}
		q.directRules[rid] = true
		if !slices.Contains(ctx.rules, rid) {
			ctx.rules = append(ctx.rules, rid)
		}
	}
	x, err := q.metric(id, ctx, 0)
	if err != nil {
		return connectors.MetricSQL{}, err
	}
	for key := range q.spec.Parameters {
		if !q.usedRules[key] {
			return connectors.MetricSQL{}, domain.Invalid("查詢未使用規則參數 %s", key)
		}
	}
	names := []string{}
	for i := range q.groups {
		names = append(names, "d"+strconv.Itoa(i))
	}
	prefix, group := "", ""
	if len(names) > 0 {
		prefix = strings.Join(names, ",") + ","
		group = " GROUP BY " + strings.Join(names, ",")
	}
	parts, pivot := []string{}, []string{}
	for i, leaf := range q.leaves {
		parts = append(parts, fmt.Sprintf("SELECT %s%d AS src,v FROM (%s) leaf%d", prefix, i, leaf, i))
		pivot = append(pivot, fmt.Sprintf("MAX(CASE WHEN src=%d THEN v END) AS m%d", i, i))
	}
	vals := "SELECT " + prefix + strings.Join(pivot, ",") + " FROM (" + strings.Join(parts, " UNION ALL ") + ") merged" + group
	numeric, err := q.numericResult(id, 0)
	if err != nil {
		return connectors.MetricSQL{}, err
	}
	// 只在最外層把 Oracle NUMBER 投影為十進位文字，讓排序及聚合始終使用資料庫的原生數值。
	project := func(expr string, isNumeric bool) string {
		if isNumeric && q.connector.MetricDialect() == "oracle" {
			return "TO_CHAR(" + expr + ",'TM9','NLS_NUMERIC_CHARACTERS=''.,''')"
		}
		return expr
	}
	groupTypes := make([]string, len(q.groups))
	projected := make([]string, 0, len(q.groups)+1)
	for i, g := range q.groups {
		a, err := q.asset(g.attr.ID)
		if err != nil {
			return connectors.MetricSQL{}, err
		}
		groupTypes[i] = optional(a.Spec.(*AttributeSpecOut).DataType)
		projected = append(projected, project(names[i], slices.Contains(domain.NumericDataTypes, groupTypes[i])))
	}
	projected = append(projected, project(x.value, numeric))
	stmt := "SELECT " + strings.Join(projected, ",") + " AS metric_value," + flagColumn(x.bad) + " AS invalid_division FROM (" + vals + ") metric_values"
	if q.replay != nil && len(q.replay.group) > 0 {
		if len(q.replay.group) != len(names) {
			return connectors.MetricSQL{}, domain.Invalid("基準群組與維度數量不符")
		}
		preds := []string{}
		for i, v := range q.replay.group {
			if v == nil {
				preds = append(preds, names[i]+" IS NULL")
				continue
			}
			a, err := q.asset(q.groups[i].attr.ID)
			if err != nil {
				return connectors.MetricSQL{}, err
			}
			p, err := q.typedParam(optional(a.Spec.(*AttributeSpecOut).DataType), "eq", v)
			if err != nil {
				return connectors.MetricSQL{}, err
			}
			preds = append(preds, names[i]+"="+p)
		}
		stmt += " WHERE " + strings.Join(preds, " AND ")
	}
	order := []string{}
	used := map[int]bool{}
	for _, o := range q.spec.Order {
		i := slices.Index(q.spec.Dimensions, o.QueryDimension)
		if i < 0 {
			return connectors.MetricSQL{}, domain.Invalid("排序維度必須出現在 dimensions")
		}
		dir := " ASC"
		if o.Desc {
			dir = " DESC"
		}
		order = append(order, names[i]+dir)
		used[i] = true
	}
	for i, k := range names {
		if !used[i] {
			order = append(order, k)
		}
	}
	if len(order) > 0 {
		stmt += " ORDER BY " + strings.Join(order, ",")
	}
	plan, err := q.connector.BoundMetricSQL(stmt+q.rowLimit(q.spec.Limit+1), q.params)
	plan.Guards = q.guards
	plan.GroupTypes = groupTypes
	plan.NumericValue = numeric
	return plan, err
}
