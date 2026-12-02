package app

import (
	"crypto/sha256"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/cjw331819353-ux/SemNexus/internal/domain"
)

var formulaNames = regexp.MustCompile(`\{([^{}]+)\}`)

// metric resolves formula names, applies time policy and turns a filtered aggregation into
// a derived metric over an internal atomic base. Every input ultimately uses the existing metric validator.
func (b *modelBuilder) metric(it ModelingItem) error {
	t, err := b.primary(it, "metric")
	if err != nil {
		return err
	}
	if !b.created[t.Code] && !b.manifest {
		return nil
	}
	n := 0
	for _, v := range []string{it.Base, it.Aggregation, it.Formula} {
		if v != "" {
			n++
		}
	}
	if n != 1 || (it.Column != "" && it.Aggregation == "") {
		return domain.Invalid("指標需要選擇一種口徑：欄位聚合、公式或基礎指標")
	}
	spec := map[string]any{}
	base := it.Base
	if it.Aggregation != "" || it.Formula != "" {
		output := t
		if it.TimePeriod != "" || len(it.Filters) > 0 || it.Comparison != nil {
			output, err = b.declare(TermCreate{Code: modelCode("metric", t.Code+".base"), Name: t.Name + "（基礎口徑）", TermType: "metric", Governance: Governance{Visibility: "internal"}, GovernanceKeys: []string{"visibility"}}, t.Code, "heuristic", "high")
			if err != nil {
				return err
			}
			base = output.Code
		}
		if it.Aggregation != "" {
			spec, err = b.atomicMetric(it, output, t.Code)
		} else {
			formula := it.Formula
			for _, match := range formulaNames.FindAllStringSubmatch(it.Formula, -1) {
				ref, err := b.lookup(match[1], "metric")
				if err != nil {
					return err
				}
				formula = strings.ReplaceAll(formula, match[0], "{"+ref.Code+"}")
			}
			spec = map[string]any{"kind": "composite", "formula": formula}
			if strings.Contains(formula, "/") {
				spec["zero_division"] = "null"
			}
		}
		if err != nil {
			return err
		}
		if output != t {
			if err = b.define(output, spec, false); err != nil {
				return err
			}
			spec = map[string]any{}
		}
	}
	if base != "" {
		parent, err := b.lookup(base, "metric")
		if err != nil {
			return err
		}
		spec = map[string]any{"kind": "derived", "base": parent.Code}
		if it.Comparison != nil {
			if len(it.Filters) > 0 || it.TimePeriod != "" {
				return domain.Invalid("比較指標請引用已套用週期或條件的基礎指標")
			}
			spec["kind"] = "comparison"
			v := it.Comparison
			if s, ok := v.(string); ok {
				v = map[string]any{"offset": s, "output": "ratio"}
			}
			spec["comparison"] = v
			if obj, ok := v.(map[string]any); ok && obj["output"] == "ratio" {
				spec["zero_division"] = "null"
			}
		}
		if it.TimePeriod != "" {
			period, err := b.lookup(it.TimePeriod, "time_expr")
			if missingTerm(err) && relativeCode.MatchString(it.TimePeriod) {
				period, err = b.declare(TermCreate{Code: it.TimePeriod, Name: it.TimePeriod, TermType: "time_expr", Governance: Governance{Visibility: "internal"}, GovernanceKeys: []string{"visibility"}}, t.Code, "heuristic", "high")
			}
			if err != nil {
				return err
			}
			spec["time_period"] = period.Code
		}
		var filters []any
		for _, r := range it.Filters {
			rule, err := b.lookup(r, "rule")
			if err != nil {
				return err
			}
			def, err := loadRuleDef(b.ctx, b.tx, rule.ID)
			if err != nil {
				return err
			}
			if def == nil || def.Mode != "compile_to_filter" || def.Kind != "filter" {
				return domain.Invalid("%s 不是可編譯的限定條件", r)
			}
			filters = append(filters, rule.Code)
		}
		if len(filters) > 0 {
			spec["modifiers"] = filters
		}
	}
	routes := it.DimensionPaths
	if routes == nil {
		routes = map[string][]string{}
	}
	if len(it.Via) > 0 {
		routes[""] = it.Via
	}
	b.metricRoutes[t.Code] = routes
	if base != "" && base == modelCode("metric", t.Code+".base") {
		b.metricRoutes[base] = routes
		b.newMetrics[base] = true
	}
	b.newMetrics[t.Code] = true
	return b.define(t, mergeSpec(spec, it.Spec), b.manifest)
}

// atomicMetric resolves count(*) against the entity key and chooses an explicit time anchor
// when two physical time columns are available. The original column's metadata governs all generated fields.
func (b *modelBuilder) atomicMetric(it ModelingItem, output *TermOut, parent string) (map[string]any, error) {
	if !slices.Contains(domain.Aggregations, it.Aggregation) {
		return nil, domain.Invalid("不支援的聚合 %s", it.Aggregation)
	}
	ds, col := it.Dataset, it.Column
	if it.Aggregation == "count" && (col == "" || col == "*" || strings.HasSuffix(col, ".*") || ds == "" && !strings.Contains(col, ".")) {
		if ds == "" {
			ds = strings.TrimSuffix(col, ".*")
			if it.Entity != "" && (col == "" || col == "*") {
				e, err := b.lookup(it.Entity, "entity")
				if err != nil {
					return nil, err
				}
				_, d, err := b.entityProfile(b.ctx, b.tx, e.ID)
				if err != nil {
					return nil, err
				}
				if d == nil {
					return nil, domain.Invalid("對象沒有主表")
				}
				ds = d.Ref
			}
		}
		d, err := b.loadInferDataset(b.ctx, b.tx, ds)
		if err != nil {
			return nil, err
		}
		if len(d.Columns) == 0 {
			return nil, domain.Invalid("數據集沒有欄位")
		}
		field, err := b.field(ds, d.Columns[0].Name, it.Entity)
		if err != nil {
			return nil, err
		}
		meta, _, err := b.entityProfile(b.ctx, b.tx, field.owner.ID)
		if err != nil {
			return nil, err
		}
		if len(meta.Key) == 0 {
			return nil, domain.Invalid("count 需要已綁定的主鍵")
		}
		col = meta.Key[0]
	}
	f, err := b.field(ds, col, it.Entity)
	if err != nil {
		return nil, err
	}
	kind, role := "measure", "metric"
	if it.Aggregation == "count" || it.Aggregation == "count_distinct" {
		kind, role = "identifier", "key"
	}
	if it.Aggregation == "min" || it.Aggregation == "max" {
		typ := domain.LogicalTypeFor(f.ds.Dialect, f.col.Physical).DataType
		if typ == "date" || typ == "datetime" {
			kind, role = "time", "dimension"
		}
	}
	measure, err := b.attribute(f, kind, role, parent, false)
	if err != nil {
		return nil, err
	}
	spec := map[string]any{"kind": "atomic", "measure": measure.Code, "aggregation": it.Aggregation}
	times := domain.TimeCandidates(f.ds.Dialect, f.ds.Columns)
	timeName := it.TimeAttr
	if timeName == "" && len(times) > 1 {
		var opts []InferOption
		for _, v := range times {
			c, err := column(f.ds, v.Columns[0])
			if err != nil {
				return nil, err
			}
			label := c.Comment
			if label == "" {
				label = c.Name
			}
			opts = append(opts, InferOption{Value: c.Name, Label: label, Reason: v.Reason})
		}
		return nil, b.question("time_attr", it.Name+" 按哪個時間統計？", opts)
	}
	if timeName == "" && len(times) == 1 {
		timeName = times[0].Columns[0]
	}
	if timeName != "" {
		name := strings.TrimPrefix(timeName, f.owner.Code+".")
		c, err := column(f.ds, name)
		var a *TermOut
		if err == nil {
			a, err = b.attribute(modelField{f.ds, c, f.owner}, "time", "dimension", parent, false)
		} else {
			a, err = b.lookup(timeName, domain.AttributeTypes...)
		}
		if err != nil {
			return nil, err
		}
		spec["time_attr"] = a.Code
		if it.Aggregation == "first" || it.Aggregation == "last" {
			spec["non_additive_dimensions"] = []any{a.Code}
			spec["dimensions"] = []any{a.Code}
		}
	}
	return spec, nil
}

// portableSpec rewrites expanded database IDs as domain-qualified term codes. The resulting
// references remain valid after rollback and can be exported to another installation.
func portableSpec(v any) any {
	switch x := v.(type) {
	case map[string]any:
		if code, ok := x["code"].(string); ok && x["id"] != nil && x["domain"] != nil {
			ref := fmt.Sprint(x["domain"]) + ":" + code
			if via := x["via"]; via != nil {
				return map[string]any{"attr": ref, "via": via}
			}
			return ref
		}
		if ref, ok := x["ref"].(string); ok && x["id"] != nil {
			return ref
		}
		for k, child := range x {
			x[k] = portableSpec(child)
		}
	case []any:
		for i, child := range x {
			x[i] = portableSpec(child)
		}
	}
	return v
}

// roleCode generates a stable role per unique route while respecting the 64-character role limit.
func roleCode(route []string) string {
	if len(route) == 0 {
		return "fact"
	}
	sum := sha256.Sum256([]byte(strings.Join(route, "/")))
	return fmt.Sprintf("via_%x", sum[:8])
}

// modelScope limits inferred contracts to published vocabulary, the current change set and
// declarations in this request. Unrelated drafts cannot enter a metric's review or authorization matrix.
const modelScope = `(t.status='published' OR t.code=ANY($2::text[]) OR EXISTS(SELECT FROM change_set_item i JOIN change_set g ON g.id=i.change_set_id WHERE i.term_id=t.id AND i.pending AND g.code=$3))`

// plannedCodes lists the scratch declarations that are eligible before they acquire change-set membership.
func (b *modelBuilder) plannedCodes() []string {
	codes := make([]string, 0, len(b.created))
	for code := range b.created {
		codes = append(codes, code)
	}
	return codes
}

// refreshContracts builds ordinary internal analytical models for simplified metrics, so
// execution keeps using released authorization matrices. Existing hand-authored models are left to their authors.
func (b *modelBuilder) refreshContracts() error {
	ids, err := int64Column(b.ctx, b.tx, `SELECT t.id FROM term t JOIN metric_def m ON m.term_id=t.id WHERE t.domain_id=$1 AND t.visibility='public' AND `+modelScope+` ORDER BY CASE m.metric_kind WHEN 'atomic' THEN 0 ELSE 1 END,t.id`, b.domainID, b.plannedCodes(), b.in.ChangeSet)
	if err != nil {
		return err
	}
	for _, id := range ids {
		t, err := b.GetTerm(b.ctx, b.tx, id)
		if err != nil {
			return err
		}
		code := modelCode("model", t.Code+".analysis")
		var managed, customized bool
		if err = b.tx.QueryRow(b.ctx, `SELECT count(*)>0,coalesce(bool_or(extra->>'modeling_custom'='true'),false) FROM term WHERE domain_id=$1 AND code=$2 AND origin='generated' AND generated_by=$3 AND term_type='model' AND status<>'deprecated'`, b.domainID, code, id).Scan(&managed, &customized); err != nil {
			return err
		}
		if customized || !managed && !b.newMetrics[t.Code] {
			continue
		}
		if err = b.contractFor(t, code, managed, false); err != nil {
			return err
		}
	}
	return nil
}

// contractFor materializes an atomic base's dimensions before computing the public metric's inherited matrix.
func (b *modelBuilder) contractFor(metric *TermOut, code string, managed, baseOnly bool) error {
	check := newChecker(b.ctx, b.tx)
	facts, err := check.measureEntities(metric.ID)
	if err != nil {
		return err
	}
	if len(facts) != 1 {
		return domain.Invalid("指標 %s 涉及多個事實對象，請在進階清單指定分析模型", metric.Code)
	}
	fact, err := termRefByID(b.ctx, b.tx, facts[0])
	if err != nil {
		return err
	}
	routes, err := check.paths(fact.ID)
	if err != nil {
		return err
	}
	md, err := check.metric(metric.ID)
	if err != nil {
		return err
	}
	if md.Base != nil && !baseOnly {
		base, err := b.GetTerm(b.ctx, b.tx, *md.Base)
		if err != nil {
			return err
		}
		if base.Code == modelCode("metric", metric.Code+".base") && base.Visibility == "internal" && (b.in.Parents[base.Code] == metric.Code || base.GeneratedBy != nil && *base.GeneratedBy == metric.ID) {
			def, err := check.metric(base.ID)
			if err != nil {
				return err
			}
			if def != nil && def.Kind == "atomic" {
				if err = b.contractFor(base, "", false, true); err != nil {
					return err
				}
			}
		}
	}
	effective, err := check.effectiveDims(metric.ID, 0)
	if err != nil {
		return err
	}
	var fixed bool
	if managed {
		if err = b.tx.QueryRow(b.ctx, "SELECT coalesce((extra->>'explicit_dimensions')::boolean,false) FROM term WHERE domain_id=$1 AND code=$2", b.domainID, code).Scan(&fixed); err != nil {
			return err
		}
	} else {
		fixed = !baseOnly && len(md.Dimensions) > 0 && len(md.NonAdditive) == 0
	}
	if v, _ := metric.Extra["modeling_fixed_dimensions"].(bool); v {
		fixed = true
	}
	ids, err := int64Column(b.ctx, b.tx, `SELECT t.id FROM term t JOIN attribute_def a ON a.term_id=t.id WHERE t.domain_id=$1 AND ((`+modelScope+` AND t.visibility='public' AND a.kind IN ('time','dimension')) OR t.id=ANY($4::bigint[])) ORDER BY t.code`, b.domainID, b.plannedCodes(), b.in.ChangeSet, append([]int64{}, effective...))
	if err != nil {
		return err
	}
	var dims, roles, matrix []any
	seen := map[string]bool{}
	for _, id := range ids {
		if (fixed || md.Kind != "atomic") && !slices.Contains(effective, id) {
			continue
		}
		attr, err := check.attr(id)
		if err != nil {
			return err
		}
		if attr.Entity == nil || len(routes[*attr.Entity]) == 0 || !attr.groupable() && !slices.Contains(attr.Capabilities, "filter") {
			continue
		}
		d, err := b.GetTerm(b.ctx, b.tx, id)
		if err != nil {
			return err
		}
		paths := routes[*attr.Entity]
		selected := md.Via[id]
		if vs, ok := d.Extra["modeling_via"].([]any); ok && *attr.Entity != fact.ID {
			selected, err = domain.ParseVia(vs)
			if err != nil {
				return domain.Invalid("%v", err)
			}
			if matchPath(paths, selected) != nil {
				continue
			} // A role-specific dimension belongs to the facts that can use this route.
		}
		if len(paths) > 1 && len(selected) == 0 {
			choices := b.metricRoutes[metric.Code]
			selected = choices[d.Code]
			if len(selected) == 0 {
				selected = choices[""]
			}
		}
		if len(paths) > 1 && len(selected) == 0 {
			if _, newDim := b.entries[d.Code]; !newDim && !b.newMetrics[metric.Code] {
				continue
			}
			var opts []InferOption
			for _, p := range paths {
				opts = append(opts, InferOption{Value: strings.Join(p, "/"), Label: strings.Join(p, " → ")})
			}
			b.out.Questions = append(b.out.Questions, InferQuestion{Field: "via", Prompt: fact.Name + " 到 " + d.Name + " 使用哪條關係？", Options: opts, Extra: map[string]any{"dimension": d.Code, "metric": metric.Code}})
			return errModelQuestion
		}
		if len(selected) == 0 {
			selected = paths[0]
		}
		if err := matchPath(paths, selected); err != nil {
			return domain.Invalid("%s：%v", d.Code, err)
		}
		dim := any(d.Code)
		if len(selected) > 0 {
			dim = map[string]any{"attr": d.Code, "via": stringsAny(selected)}
		}
		dims = append(dims, dim)
		role := roleCode(selected)
		if !seen[role] {
			owner, err := termRefByID(b.ctx, b.tx, *attr.Entity)
			if err != nil {
				return err
			}
			kind := "dimension"
			if len(selected) == 0 {
				kind = "fact"
			}
			roles = append(roles, map[string]any{"role_code": role, "entity": owner.Code, "role_kind": kind, "via": stringsAny(selected)})
			seen[role] = true
		}
		ops := attr.Capabilities
		if ops == nil {
			ops = domain.Capabilities
		}
		matrix = append(matrix, map[string]any{"role_code": role, "attr": d.Code, "operations": stringsAny(ops)})
	}
	b.use(metric)
	if md.Kind == "atomic" && !fixed {
		bSpec := b.in.Terms[b.entries[metric.Code]].Spec
		if bSpec == nil {
			out, err := b.loadSpec(b.ctx, b.tx, metric)
			if err != nil {
				return err
			}
			bSpec, err = specMap(out)
			if err != nil {
				return err
			}
			portableSpec(bSpec)
		}
		bSpec["dimensions"] = dims
		if err = b.define(metric, bSpec, true); err != nil {
			return err
		}
	}
	if baseOnly {
		return nil
	}
	if !managed {
		var occupied bool
		if err = b.tx.QueryRow(b.ctx, "SELECT EXISTS(SELECT FROM term WHERE domain_id=$1 AND code=$2)", b.domainID, code).Scan(&occupied); err != nil {
			return err
		}
		if occupied {
			return domain.Conflict("分析模型編碼 %s 已由其他術語使用", code)
		}
	}
	t, err := b.declare(TermCreate{Code: code, Name: metric.Name + "分析模型", TermType: "model", Governance: Governance{Visibility: "internal"}, GovernanceKeys: []string{"visibility"}, Extra: map[string]any{"explicit_dimensions": fixed}}, metric.Code, "heuristic", "high")
	if err != nil {
		return err
	}
	return b.define(t, map[string]any{"model_kind": "analytical", "fact_entity": fact.Code, "metrics": []any{metric.Code}, "roles": roles, "dimensions": matrix}, true)
}
