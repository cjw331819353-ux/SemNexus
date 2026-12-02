package app

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/jackc/pgx/v5"
)

// ModelSample preserves the physical type for the subsequent eq/in mapping and the observed frequency.
type ModelSample struct {
	Value any `json:"value"`
	Count int `json:"count"`
}

// samples ranks the bounded connector sample and never returns restricted physical values to a writer.
func (b *modelBuilder) samples(f modelField, top int) ([]ModelSample, error) {
	if top == 0 {
		top = 50
	}
	if top < 1 || top > 500 {
		return nil, domain.Invalid("top_n 必須為 1 至 500")
	}
	field, err := resolveField(b.ctx, b.tx, f.ds.Ref, f.col.Name)
	if err != nil {
		return nil, err
	}
	var restricted bool
	if err = b.tx.QueryRow(b.ctx, `SELECT EXISTS(SELECT FROM field_binding fb JOIN attribute_def a ON a.term_id=fb.term_id WHERE fb.field_id=$1 AND a.sensitivity='restricted')`, field.id).Scan(&restricted); err != nil {
		return nil, err
	}
	if restricted && !b.actor.Has("reviewer") {
		return nil, domain.Forbidden("受限欄位的取值需要 reviewer 權限")
	}
	e := &Evidence{Result: map[string]any{}}
	rows, err := b.observeColumn(b.ctx, b.tx, field.id, e)
	if err != nil {
		return nil, err
	}
	if e.State == "unsupported" || e.Result["reason"] != nil {
		return nil, domain.Invalid("無法從 %s.%s 抽樣，請明確提供值", f.ds.Ref, f.col.Name)
	}
	counts := map[any]int{}
	typ := domain.LogicalTypeFor(f.ds.Dialect, f.col.Physical).DataType
	for _, v := range rows {
		if v != nil {
			counts[businessValue(typ, v)]++
		}
	}
	out := make([]ModelSample, 0, len(counts))
	for v, n := range counts {
		out = append(out, ModelSample{v, n})
	}
	slices.SortFunc(out, func(a, z ModelSample) int {
		if a.Count != z.Count {
			return cmp.Compare(z.Count, a.Count)
		}
		return strings.Compare(canonical(a.Value), canonical(z.Value))
	})
	return out[:min(len(out), top)], nil
}

// values turns explicit selections (including merged values) into public terms, value_of links and mappings.
// Interactive sampling returns choices first; a v3 values:auto declaration explicitly selects all sampled values.
func (b *modelBuilder) values(it ModelingItem) error {
	dim, err := b.lookup(it.Dimension, domain.AttributeTypes...)
	if err != nil {
		return err
	}
	f, err := b.boundField(dim)
	if err != nil {
		return err
	}
	a, err := loadAttrDef(b.ctx, b.tx, dim.ID)
	if err != nil {
		return err
	}
	if a.Kind != "dimension" && a.Kind != "time" {
		return domain.Invalid("%s 不是維度", dim.Code)
	}
	b.use(dim)
	values, _ := it.Values.([]any)
	if it.FromColumn {
		samples, err := b.samples(f, it.TopN)
		if err != nil {
			return err
		}
		b.out.Samples = samples
		if !b.manifest && len(values) == 0 {
			opts := make([]InferOption, 0, len(samples))
			for _, s := range samples {
				opts = append(opts, InferOption{Value: fmt.Sprint(s.Value), Label: fmt.Sprintf("%v（%d）", s.Value, s.Count)})
			}
			return b.question("values", "選擇要建為維度值的原值", opts)
		}
		if b.manifest && len(values) == 0 {
			for _, s := range samples {
				values = append(values, s.Value)
			}
		}
	}
	if len(values) == 0 || len(values) > 500 {
		return domain.Invalid("請選擇 1 到 500 個維度值")
	}
	for _, v := range values {
		if _, err = b.valueTerm(dim, f, v); err != nil {
			return err
		}
	}
	return b.enumeration(dim)
}

// enumeration edits only the dimension's value_domain, preserving the existing published revision and attributes.
func (b *modelBuilder) enumeration(dim *TermOut) error {
	a, err := loadAttrDef(b.ctx, b.tx, dim.ID)
	if err != nil {
		return err
	}
	if a.ValueDomain != nil && a.ValueDomain.Kind == "enumeration" {
		return nil
	}
	b.use(dim)
	spec := b.in.Terms[b.entries[dim.Code]].Spec
	if spec == nil {
		out, err := b.loadSpec(b.ctx, b.tx, dim)
		if err != nil {
			return err
		}
		spec, err = specMap(out)
		if err != nil {
			return err
		}
		if a.Entity != nil {
			owner, err := termRefByID(b.ctx, b.tx, *a.Entity)
			if err != nil {
				return err
			}
			spec["entity"] = owner.Code
		}
	}
	spec["value_domain"] = map[string]any{"kind": "enumeration"}
	return b.define(dim, spec, true)
}

// valueTerm resolves codes, display names and mapped raw values within the selected dimension before creating a term.
func (b *modelBuilder) valueTerm(dim *TermOut, f modelField, selection any) (*TermOut, error) {
	raw := []any{selection}
	name := fmt.Sprint(selection)
	code := ""
	var aliases []string
	if obj, ok := selection.(map[string]any); ok {
		raw, _ = obj["values"].([]any)
		if len(raw) == 0 && obj["value"] != nil {
			raw = []any{obj["value"]}
		}
		if len(raw) == 0 {
			return nil, domain.Invalid("合併的維度值需要 values")
		}
		name, _ = obj["name"].(string)
		if name == "" {
			name = fmt.Sprint(raw[0])
		}
		code, _ = obj["code"].(string)
		if vs, ok := obj["aliases"].([]any); ok {
			for _, v := range vs {
				s, ok := v.(string)
				if !ok {
					return nil, domain.Invalid("別名必須是文字")
				}
				aliases = append(aliases, s)
			}
		}
	}
	field, err := resolveField(b.ctx, b.tx, f.ds.Ref, f.col.Name)
	if err != nil {
		return nil, err
	}
	var found int64
	for _, v := range raw {
		switch v.(type) {
		case string, bool, float64:
		default:
			return nil, domain.Invalid("維度原值必須為純量")
		}
		ids, err := int64Column(b.ctx, b.tx, `SELECT DISTINCT t.id FROM term_relation r JOIN term t ON t.id=r.from_term_id LEFT JOIN value_mapping m ON m.term_id=t.id AND m.field_id=$3 WHERE r.to_term_id=$1 AND r.rel_type='value_of' AND t.status<>'deprecated' AND (t.code=$2 OR t.name=$2 OR m.match_values @> $4::jsonb) ORDER BY t.id`, dim.ID, fmt.Sprint(v), field.id, []any{v})
		if err != nil {
			return nil, err
		}
		if len(ids) > 1 || len(ids) == 1 && found != 0 && found != ids[0] {
			return nil, domain.Conflict("原值 %v 已有不同的維度值映射", v)
		}
		if len(ids) == 1 {
			found = ids[0]
		}
	}
	if found != 0 {
		t, err := b.GetTerm(b.ctx, b.tx, found)
		if err != nil {
			return nil, err
		}
		if code != "" && t.Code != code {
			return nil, domain.Conflict("原值已映射到 %s", t.Code)
		}
		var mapped bool
		if err = b.tx.QueryRow(b.ctx, "SELECT EXISTS(SELECT FROM value_mapping WHERE term_id=$1 AND field_id=$2 AND operator IN ('eq','in'))", found, field.id).Scan(&mapped); err != nil {
			return nil, err
		}
		if !mapped {
			return nil, domain.Invalid("維度值 %s 缺少此欄位的 eq 或 in 映射，請先補上值映射", t.Code)
		}
		if len(raw) > 1 {
			var same bool
			if err = b.tx.QueryRow(b.ctx, "SELECT EXISTS(SELECT FROM value_mapping WHERE term_id=$1 AND field_id=$2 AND match_values @> $3::jsonb)", found, field.id, raw).Scan(&same); err != nil {
				return nil, err
			}
			if !same {
				return nil, domain.Conflict("合併會改動既有值映射 %s，請編輯該映射", t.Code)
			}
		}
		b.use(t)
		return t, nil
	}
	typ := domain.LogicalTypeFor(f.ds.Dialect, f.col.Physical).DataType
	for _, v := range raw {
		if !domain.ValueFits(typ, "eq", v) {
			return nil, domain.Invalid("%v 不符合維度類型 %s", v, typ)
		}
	}
	if code == "" {
		code = modelCode("value", dim.Code+"."+modelCode("v", fmt.Sprint(raw[0])))
	}
	// A normalized code may already belong to an unrelated value, especially for letter case.
	if _, err = b.lookup(code); err == nil {
		return nil, domain.Conflict("維度值編碼 %s 已被使用，請指定其他編碼", code)
	} else if !missingTerm(err) {
		return nil, err
	}
	t, err := b.primary(ModelingItem{Code: code, Name: name, Aliases: aliases}, "dim_value")
	if err != nil {
		return nil, err
	}
	rel := ManifestTermRelation{From: t.Code, TermRelationIn: TermRelationIn{RelType: "value_of", To: dim.Code}}
	if err = b.importTermRelation(b.ctx, b.tx, b.actor, b.in.Domain, rel); err != nil {
		return nil, err
	}
	b.in.TermRelations = append(b.in.TermRelations, rel)
	op := "eq"
	if len(raw) > 1 {
		op = "in"
	}
	if err = b.bind(ManifestBinding{Term: b.in.Domain + "/" + t.Code, Dataset: f.ds.Ref, Field: f.col.Name, Operator: op, Values: raw}); err != nil {
		return nil, err
	}
	return t, nil
}

// qualifier builds the AND tree, resolves or creates its values, and infers the fact owner and parameter types.
func (b *modelBuilder) qualifier(it ModelingItem) error {
	t, err := b.primary(it, "rule")
	if err != nil {
		return err
	}
	if !b.created[t.Code] && !b.manifest {
		return nil
	}
	if len(it.Conditions) == 0 || len(it.Conditions) > 100 {
		return domain.Invalid("限定條件需要 1 到 100 列")
	}
	params := map[string]domain.Parameter{}
	for _, p := range it.Parameters {
		if _, dup := params[p.Code]; dup {
			return domain.Invalid("參數 %s 重複", p.Code)
		}
		params[p.Code] = p
	}
	var leaves []any
	var owners []int64
	var preview []string
	used := map[string]string{}
	for _, c := range it.Conditions {
		if (c.Dimension == "") == (c.Column == "") {
			return domain.Invalid("每列需要維度或欄位其中一項")
		}
		if c.Dimension != "" {
			dim, err := b.lookup(c.Dimension, domain.AttributeTypes...)
			if err != nil {
				return err
			}
			field, err := b.boundField(dim)
			if err != nil {
				return err
			}
			var choices []any
			for _, v := range c.Values {
				value, err := b.valueTerm(dim, field, v)
				if err != nil {
					return err
				}
				choices = append(choices, map[string]any{"term": value.Code})
			}
			if len(choices) == 0 {
				return domain.Invalid("%s 需要至少一個值", dim.Name)
			}
			if err = b.enumeration(dim); err != nil {
				return err
			}
			leaf := choices[0]
			if len(choices) > 1 {
				leaf = map[string]any{"or": choices}
			}
			leaves = append(leaves, leaf)
			owners = append(owners, field.owner.ID)
			preview = append(preview, field.col.Name+" IN ("+strings.TrimSuffix(strings.Repeat("?, ", len(choices)), ", ")+")")
			continue
		}
		field, err := b.field(c.Dataset, c.Column, "")
		if err != nil {
			return err
		}
		a, err := b.attribute(field, "descriptive", "filter", t.Code, false)
		if err != nil {
			return err
		}
		vals := c.Values
		if c.Value != nil {
			if len(vals) > 0 {
				return domain.Invalid("比較值不可同時提供 value 與 values")
			}
			vals = []any{c.Value}
		}
		typ := domain.LogicalTypeFor(field.ds.Dialect, field.col.Physical).DataType
		for _, v := range vals {
			if p, ok := v.(map[string]any); ok {
				name, ok := p["param"].(string)
				if !ok || !domain.CodePattern.MatchString(name) || len(p) != 1 {
					return domain.Invalid("參數引用需要合法的 param")
				}
				if prev := used[name]; prev != "" && prev != typ {
					return domain.Invalid("參數 %s 的欄位型別不一致", name)
				}
				used[name] = typ
				if params[name].Default == nil {
					return b.question("parameters."+name+".default", "請設定 "+name+" 的預設值", nil)
				}
			}
		}
		leaf := map[string]any{"attr": a.Code, "op": c.Op, "values": vals}
		if _, err := domain.ParseCondition(leaf, "conditions"); err != nil {
			return domain.Invalid("%v", err)
		}
		leaves = append(leaves, leaf)
		owners = append(owners, field.owner.ID)
		op := map[string]string{"ge": ">=", "gt": ">", "le": "<=", "lt": "<", "eq": "=", "ne": "<>", "in": "IN", "not_in": "NOT IN", "between": "BETWEEN", "like": "LIKE", "is_null": "IS NULL", "not_null": "IS NOT NULL"}[c.Op]
		slots := strings.TrimSuffix(strings.Repeat("?, ", len(vals)), ", ")
		if c.Op == "between" {
			slots = "? AND ?"
		} else if c.Op == "in" || c.Op == "not_in" {
			slots = "(" + slots + ")"
		}
		preview = append(preview, strings.TrimSpace(field.col.Name+" "+op+" "+slots))
	}
	check := newChecker(b.ctx, b.tx)
	slices.Sort(owners)
	owners = slices.Compact(owners)
	var candidates []*TermOut
	for _, id := range owners {
		reach, err := check.reachable(id)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(owners, func(target int64) bool { return !reach[target] }) {
			e, err := b.GetTerm(b.ctx, b.tx, id)
			if err != nil {
				return err
			}
			candidates = append(candidates, e)
		}
	}
	if len(candidates) == 0 {
		return domain.Invalid("條件分屬不可達的業務對象，請先採用關係或拆分條件")
	}
	owner := candidates[0]
	if it.Entity != "" {
		i := slices.IndexFunc(candidates, func(t *TermOut) bool { return t.Code == it.Entity })
		if i < 0 {
			return domain.Invalid("指定對象無法到達所有條件")
		}
		owner = candidates[i]
	} else if len(candidates) > 1 {
		var opts []InferOption
		for _, e := range candidates {
			opts = append(opts, InferOption{Value: e.Code, Label: e.Name})
		}
		return b.question("entity", "請選限定條件的作用對象", opts)
	}
	cond := leaves[0]
	if len(leaves) > 1 {
		cond = map[string]any{"and": leaves}
	}
	spec := map[string]any{"kind": "filter", "execution_mode": "compile_to_filter", "entity": owner.Code, "condition": cond}
	if len(params) > 0 {
		var ps []domain.Parameter
		for _, p := range it.Parameters {
			typ := used[p.Code]
			if typ == "" || p.Type != "" && p.Type != typ {
				return domain.Invalid("參數 %s 沒有相符的欄位引用", p.Code)
			}
			p.Type = typ
			ps = append(ps, p)
		}
		spec["parameters"] = ps
	}
	b.out.Predicate = strings.Join(preview, " AND ")
	return b.define(t, mergeSpec(it.Spec, spec), b.manifest)
}

// ModelColumnSamples resolves the selected catalog column before requesting its five most frequent sample values.
func (s *Service) ModelColumnSamples(ctx context.Context, tx pgx.Tx, p domain.Principal, dataset, name string) ([]ModelSample, error) {
	ds, err := s.loadInferDataset(ctx, tx, dataset)
	if err != nil {
		return nil, err
	}
	c, err := column(ds, name)
	if err != nil {
		return nil, err
	}
	b := modelBuilder{Service: s, ctx: ctx, tx: tx, actor: p}
	return b.samples(modelField{ds: ds, col: c}, 5)
}
