package app

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/jackc/pgx/v5"
	"regexp"
	"slices"
	"strings"
)

// RuleOptions 保留規則的執行方式、參數與有序決策表，跟隨版本凍結。
type RuleOptions struct {
	Mode        string             `json:"execution_mode"`
	Parameters  []domain.Parameter `json:"parameters,omitempty"`
	Decision    *domain.Decision   `json:"decision,omitempty"`
	Explanation *string            `json:"explanation,omitempty"`
}

var templateField = regexp.MustCompile(`\{([a-z][a-z0-9_.]*)\}`)

// decodePart 將自由形狀的 spec 字段映射到嚴格結構，報告不認得的鍵及錯誤型別。
func decodePart(sr *specReader, key string, target any) bool {
	raw, ok := sr.get(key)
	if !ok {
		return false
	}
	data, err := json.Marshal(raw)
	if err == nil {
		d := json.NewDecoder(strings.NewReader(string(data)))
		d.DisallowUnknownFields()
		err = d.Decode(target)
	}
	if err != nil {
		sr.r.fail(sr.key(key), "%v", err)
		return false
	}
	return true
}

// readRuleOptions 保存決策輸入輸出的依賴，將引用轉為穩定 ID，預設執行方式按規則種類決定。
func readRuleOptions(ctx context.Context, tx pgx.Tx, id int64, sr *specReader, kind string) (RuleOptions, *metaTerm, error) {
	o := RuleOptions{Mode: optional(sr.str("execution_mode", domain.ExecutionModes, 0)), Explanation: sr.str("explanation", nil, 2000)}
	if o.Mode == "" {
		o.Mode = map[string]string{"filter": "compile_to_filter", "constraint": "quality_check", "classification": "documentation_only"}[kind]
	}
	decodePart(sr, "parameters", &o.Parameters)
	seen := map[string]bool{}
	for _, p := range o.Parameters {
		if !domain.CodePattern.MatchString(p.Code) || seen[p.Code] || !slices.Contains(domain.DataTypes, p.Type) || p.Default != nil && !domain.ValueFits(p.Type, "eq", p.Default) {
			sr.r.fail("spec.parameters", "重複編碼、型別或預設值錯誤：%s", p.Code)
		}
		seen[p.Code] = true
	}
	target, err := sr.ref("target_attr", domain.AttributeTypes...)
	if err != nil {
		return o, nil, err
	}
	if err = addDeps(ctx, tx, id, "rule_output", target); err != nil {
		return o, nil, err
	}
	if !decodePart(sr, "decision", &o.Decision) || o.Decision == nil {
		return o, target, nil
	}
	d := o.Decision
	if kind != "classification" || !slices.Contains(domain.HitPolicies, d.Policy) || len(d.Input) != 1 || len(d.Rows) == 0 {
		sr.r.fail("spec.decision", "需要分類規則、單一輸入、決策列與合法的命中策略")
	}
	resolve := func(v any, path, dep string, types ...string) (any, error) {
		m, err := sr.r.resolve(v, path, types...)
		if err != nil || m == nil {
			return nil, err
		}
		return m.ID, addDeps(ctx, tx, id, dep, m)
	}
	for k, v := range d.Input {
		types := domain.AttributeTypes
		if k == "metric" {
			types = []string{"metric"}
		} else if k != "attr" {
			sr.r.fail("spec.decision.input", "只支援 attr 或 metric")
			continue
		}
		d.Input[k], err = resolve(v, "spec.decision.input", "rule_input", types...)
		if err != nil {
			return o, nil, err
		}
	}
	for i := range d.Rows {
		row := &d.Rows[i]
		if err := domain.CheckPredicate(row.When); err != nil {
			sr.r.fail(fmt.Sprintf("spec.decision.rows[%d]", i), "%v", err)
		}
		row.Output, err = resolve(row.Output, "spec.decision.rows.output", "rule_output", "dim_value")
		if err != nil {
			return o, nil, err
		}
	}
	if d.Default != nil {
		d.Default, err = resolve(d.Default, "spec.decision.default_output", "rule_output", "dim_value")
	}
	return o, target, err
}

// decisionIDs 收集決策表內所有引用，讓展開只需一批查詢。
func decisionIDs(d *domain.Decision) []int64 {
	var ids []int64
	if d != nil {
		for _, v := range d.Input {
			ids = append(ids, toID(v))
		}
		for _, r := range d.Rows {
			ids = append(ids, toID(r.Output))
		}
		if d.Default != nil {
			ids = append(ids, toID(d.Default))
		}
	}
	return ids
}

// expandDecision 以此讀取視圖中的名稱取代內部 ID，快照保留解釋當時的詞彙。
func expandDecision(d *domain.Decision, m map[int64]*metaTerm) {
	if d == nil {
		return
	}
	ref := func(v any) any {
		if t := m[toID(v)]; t != nil {
			return t.ref()
		}
		return nil
	}
	for k, v := range d.Input {
		d.Input[k] = ref(v)
	}
	for i := range d.Rows {
		d.Rows[i].Output = ref(d.Rows[i].Output)
	}
	if d.Default != nil {
		d.Default = ref(d.Default)
	}
}

// checkDecision 核對規則目標、粒度、輸出成員與可判定的覆蓋範圍。
func (c *checker) checkDecision(r *ruleDef) error {
	fields := map[string]bool{}
	for _, p := range r.Parameters {
		fields[p.Code] = true
	}
	d := r.Decision
	if r.Kind == "classification" {
		if d == nil || r.Target == nil {
			c.add("spec.decision", "需要決策表與 target_attr")
			return nil
		}
		if r.Entity != nil {
			if err := c.checkOwnedAttr(*r.Entity, *r.Target, "spec.target_attr", false); err != nil {
				return err
			}
		}
		fields["input"] = true
		fields["output"] = true
		if t, err := c.term(*r.Target); err != nil {
			return err
		} else if t != nil {
			fields[t.Code] = true
		}
		typ := "decimal"
		var vd *domain.ValueDomain
		var members []string
		for kind, v := range d.Input {
			id := toID(v)
			t, err := c.term(id)
			if err != nil {
				return err
			}
			if t != nil {
				fields[t.Code] = true
			}
			if kind == "metric" && r.Entity != nil {
				dims, err := c.effectiveDims(id, 0)
				if err != nil {
					return err
				}
				keys, err := int64Column(c.ctx, c.tx, "SELECT term_id FROM attribute_def WHERE entity_term_id=$1 AND is_key", *r.Entity)
				if err != nil {
					return err
				}
				if len(keys) == 0 || slices.ContainsFunc(keys, func(k int64) bool { return !slices.Contains(dims, k) }) {
					c.add("spec.decision.input", "指標有效維度必須包含實體主鍵")
				}
			}
			if kind == "attr" {
				a, err := c.attr(id)
				if err != nil {
					return err
				}
				if a == nil || a.DataType == nil {
					c.add("spec.decision.input", "輸入屬性缺少型別")
					continue
				}
				typ = *a.DataType
				vd = a.ValueDomain
				members, err = c.enumValues(id, a)
				if err != nil {
					return err
				}
				if r.Entity != nil && a.Entity != nil {
					if err := c.checkPath(*r.Entity, *a.Entity, nil, "spec.decision.input"); err != nil {
						return err
					}
				}
			}
		}
		var outputs []any
		for _, row := range d.Rows {
			outputs = append(outputs, row.Output)
			for _, v := range row.When.Values {
				if p, ok := v.(map[string]any); ok {
					if !slices.ContainsFunc(r.Parameters, func(x domain.Parameter) bool { return p["param"] == x.Code && x.Type == typ }) {
						c.add("spec.decision.rows", "未宣告的參數或型別不符")
					}
					continue
				}
				if !domain.ValueFits(typ, row.When.Op, v) {
					c.add("spec.decision.rows", "輸入值不符合 %s 型別", typ)
				}
			}
		}
		if d.Default != nil {
			outputs = append(outputs, d.Default)
		}
		for _, v := range outputs {
			var ok bool
			err := c.tx.QueryRow(c.ctx, "SELECT EXISTS(SELECT FROM term_relation WHERE from_term_id=$1 AND to_term_id=$2 AND rel_type='value_of')", toID(v), *r.Target).Scan(&ok)
			if err != nil {
				return err
			}
			if !ok {
				c.add("spec.decision.rows.output", "決策輸出必須是 target_attr 的 value_of 成員")
			}
		}
		issues, warnings := domain.AnalyzeDecision(d, typ, vd, members)
		for _, msg := range issues {
			c.add("spec.decision.rows", "%s", msg)
		}
		for _, msg := range warnings {
			c.warnings = append(c.warnings, Issue{"spec.decision.rows", msg})
		}
	} else if r.Condition != nil {
		if tree, err := domain.ParseCondition(r.Condition, "spec.condition"); err == nil {
			err = tree.Walk(func(l *domain.Condition, _ string) error {
				if l.Attr != nil {
					t, e := c.term(toID(l.Attr))
					if e != nil {
						return e
					}
					if t != nil {
						fields[t.Code] = true
					}
				}
				return nil
			}, "spec.condition")
			if err != nil {
				return err
			}
		}
	}
	if r.Explanation != nil {
		for _, m := range templateField.FindAllStringSubmatch(*r.Explanation, -1) {
			if !fields[m[1]] {
				c.add("spec.explanation", "未知的佔位符 %s", m[1])
			}
		}
	}
	return nil
}

// describeRule 按型別合併參數與覆寫，使用宣告的行順序與術語名稱展開解釋。
func describeRule(r *RuleSpecOut, overrides map[string]any) (map[string]any, error) {
	vals := map[string]any{}
	for _, p := range r.Parameters {
		v := p.Default
		if override, ok := overrides[p.Code]; ok {
			v = override
		}
		if v != nil && !domain.ValueFits(p.Type, "eq", v) {
			return nil, domain.Invalid("參數 %s 需要 %s", p.Code, p.Type)
		}
		vals[p.Code] = v
	}
	for k := range overrides {
		if _, ok := vals[k]; !ok {
			return nil, domain.Invalid("未宣告參數 %s", k)
		}
	}
	msg := optional(r.Explanation)
	for k, v := range vals {
		if v != nil {
			msg = strings.ReplaceAll(msg, "{"+k+"}", fmt.Sprint(v))
		}
	}
	out := map[string]any{"execution_mode": r.Mode, "parameters": r.Parameters, "parameter_values": vals, "explanation": msg, "condition": r.Condition}
	if d := r.Decision; d != nil {
		lines := []string{}
		for _, row := range d.Rows {
			label := fmt.Sprint(row.Output)
			switch v := row.Output.(type) {
			case *TermRefOut:
				label = v.Name
			case map[string]any:
				label = fmt.Sprint(v["name"])
			}
			lines = append(lines, fmt.Sprintf("%s %v → %s", row.When.Op, row.When.Values, label))
		}
		out["rows"] = lines
		out["decision"] = d
	}
	return out, nil
}

// ExplainRule 以即時或指定發布的同一份規則及預設參數回答，允許來自使用者的型別化覆寫。
func (s *Service) ExplainRule(ctx context.Context, tx pgx.Tx, ref, release string, params map[string]any) (map[string]any, error) {
	rid, err := s.termReleaseID(ctx, tx, release, ref)
	if err != nil {
		return nil, err
	}
	m := s.newModelReader(ctx, tx, rid)
	id, err := m.ref(ref, "rule")
	if err != nil {
		return nil, err
	}
	t, err := m.term(id)
	if err != nil {
		return nil, err
	}
	r, ok := t.Spec.(*RuleSpecOut)
	if !ok || t.Status != "published" {
		return nil, domain.NotFound("找不到已發布的規則")
	}
	out, err := describeRule(r, params)
	if err != nil {
		return nil, err
	}
	out["rule"] = t
	return out, nil
}
