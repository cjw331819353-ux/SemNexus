package app

// 元模型的完整性與一致性校驗（第二級校驗）：POST /terms/{id}:validate 單獨運行，
// 提交（submit）與審批（approve）時強制運行。保存草稿時只做結構校驗（metamodel.go），
// 因此這裡的規則允許草稿暫時不滿足。規則清單見 docs/11-semantic-metamodel.md 第 5 節。

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/cjw331819353-ux/SemNexus/internal/domain"
)

// Issue 是一條校驗問題；Path 指向 spec 中的字段（如 spec.dimensions[1]）。
type Issue struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

// ValidationOut 是 :validate 的結果。
type ValidationOut struct {
	TermID   int64   `json:"term_id"`
	Valid    bool    `json:"valid"`
	Warnings []Issue `json:"warnings,omitempty"`
	Issues   []Issue `json:"issues"`
	Modeled  bool    `json:"modeled"` // 是否有結構化定義；未建模的舊術語不做元模型校驗
}

// checker 在一次校驗中緩存讀過的術語與詳情，避免重複查詢。
type checker struct {
	ctx           context.Context
	tx            pgx.Tx
	terms         map[int64]*metaTerm
	attrs         map[int64]*attrDef
	entities      map[int64]*entityDef
	metrics       map[int64]*metricDef
	pathsByEntity map[int64]map[int64][][]string
	edges         map[int64][]relationStep // 實體 → 沿 many_to_one / one_to_one 可直接到達的實體
	dims          map[int64][]int64        // 指標的有效可用維度（memo）
	warnings      []Issue
	issues        []Issue
}

// newChecker 構造校驗器。
func newChecker(ctx context.Context, tx pgx.Tx) *checker {
	return &checker{ctx: ctx, tx: tx, terms: map[int64]*metaTerm{}, attrs: map[int64]*attrDef{},
		entities: map[int64]*entityDef{}, metrics: map[int64]*metricDef{}, dims: map[int64][]int64{}}
}

// add 記錄一條問題。
func (c *checker) add(path, format string, args ...any) {
	c.issues = append(c.issues, Issue{Path: path, Message: fmt.Sprintf(format, args...)})
}

// term 讀取術語摘要（緩存）；不存在返回 nil。
func (c *checker) term(id int64) (*metaTerm, error) {
	if t, ok := c.terms[id]; ok {
		return t, nil
	}
	m, err := loadMetaTerms(c.ctx, c.tx, []int64{id})
	if err != nil {
		return nil, err
	}
	c.terms[id] = m[id]
	return m[id], nil
}

// name 返回術語的 domain:code（用於信息），不存在時返回 #id。
func (c *checker) name(id int64) string {
	if t, _ := c.term(id); t != nil {
		return t.label()
	}
	return fmt.Sprintf("#%d", id)
}

// attr 讀取屬性詳情（緩存）；未建模返回 nil。
func (c *checker) attr(id int64) (*attrDef, error) {
	if a, ok := c.attrs[id]; ok {
		return a, nil
	}
	a, err := loadAttrDef(c.ctx, c.tx, id)
	c.attrs[id] = a
	return a, err
}

// entity 在一次校驗內共用實體詳情，亦記住尚未建模的結果。
func (c *checker) entity(id int64) (*entityDef, error) {
	if e, ok := c.entities[id]; ok {
		return e, nil
	}
	e, err := loadEntityDef(c.ctx, c.tx, id)
	if err == nil {
		c.entities[id] = e
	}
	return e, err
}

// metric 讀取指標詳情（緩存）；未建模返回 nil。
func (c *checker) metric(id int64) (*metricDef, error) {
	if m, ok := c.metrics[id]; ok {
		return m, nil
	}
	m, err := loadMetricDef(c.ctx, c.tx, id)
	c.metrics[id] = m
	return m, err
}

// reachable 返回從實體出發、沿 many_to_one / one_to_one 方向可到達的實體集合（含自身）。
// 只沿這個方向關聯不會把一行擴展成多行，因此指標的維度、規則的條件只能取自可到達的實體。
func (c *checker) reachable(entity int64) (map[int64]bool, error) {
	paths, err := c.paths(entity)
	if err != nil {
		return nil, err
	}
	out := map[int64]bool{}
	for id := range paths {
		out[id] = true
	}
	return out, nil
}

// attrEntity 返回屬性所屬實體；屬性未建模或未指定實體時返回 nil。
func (c *checker) attrEntity(id int64) (*int64, error) {
	a, err := c.attr(id)
	if err != nil || a == nil {
		return nil, err
	}
	return a.Entity, nil
}

// metricEntity 返回指標的主體實體：原子指標為度量所屬實體，派生指標沿用基礎指標；複合指標沒有單一主體。
func (c *checker) metricEntity(id int64, depth int) (*int64, error) {
	m, err := c.metric(id)
	if err != nil || m == nil || depth > 16 {
		return nil, err
	}
	switch m.Kind {
	case "atomic":
		if m.Measure != nil {
			return c.attrEntity(*m.Measure)
		}
	case "derived", "comparison":
		if m.Base != nil {
			return c.metricEntity(*m.Base, depth+1)
		}
	}
	return nil, nil
}

// effectiveDims 計算指標的有效可用維度：顯式列出的優先；派生沿用基礎指標；複合取各引用指標的交集。
func (c *checker) effectiveDims(id int64, depth int) ([]int64, error) {
	if d, ok := c.dims[id]; ok {
		return d, nil
	}
	m, err := c.metric(id)
	if err != nil || m == nil || depth > 16 {
		return []int64{}, err
	}
	out, _, err := c.expandedDims(m)
	if err != nil {
		return nil, err
	}
	if len(out) == 0 {
		switch m.Kind {
		case "derived", "comparison":
			if m.Base != nil {
				if out, err = c.effectiveDims(*m.Base, depth+1); err != nil {
					return nil, err
				}
			}
		case "composite":
			refs, err := c.formulaRefs(id)
			if err != nil {
				return nil, err
			}
			for i, ref := range refs {
				d, err := c.effectiveDims(ref, depth+1)
				if err != nil {
					return nil, err
				}
				if i == 0 {
					out = slices.Clone(d)
				} else {
					out = slices.DeleteFunc(out, func(x int64) bool { return !slices.Contains(d, x) })
				}
			}
		}
	}
	if out == nil {
		out = []int64{}
	}
	c.dims[id] = out
	return out, nil
}

// upstreamDims 返回派生 / 複合指標「未顯式指定時」會繼承的維度，用於校驗顯式維度是否越界。
func (c *checker) upstreamDims(id int64, m *metricDef) ([]int64, error) {
	saved := m.Dimensions
	m.Dimensions = nil
	delete(c.dims, id)
	d, err := c.effectiveDims(id, 0)
	m.Dimensions = saved
	delete(c.dims, id)
	return d, err
}

// formulaRefs 返回複合指標公式引用的指標 id（取自依賴圖）。
func (c *checker) formulaRefs(id int64) ([]int64, error) {
	return int64Column(c.ctx, c.tx,
		`SELECT depends_on FROM term_dependency WHERE term_id = $1 AND kind = 'formula' ORDER BY depends_on`, id)
}

// ValidateTerm 對術語運行完整性與一致性校驗。
func (s *Service) ValidateTerm(ctx context.Context, tx pgx.Tx, id int64) (*ValidationOut, error) {
	t, err := getMetaTerm(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	c := newChecker(ctx, tx)
	c.terms[id] = t
	out := &ValidationOut{TermID: id}
	switch domain.SpecKind(t.TermType) {
	case "model":
		out.Modeled, err = c.checkAnalysisModel(id)
	case "hierarchy":
		out.Modeled, err = c.checkHierarchy(id)
	case "concept":
		err = tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM concept_def WHERE term_id=$1)", id).Scan(&out.Modeled)
	case "entity":
		out.Modeled, err = c.checkEntity(t)
	case "attribute":
		out.Modeled, err = c.checkAttribute(t)
	case "metric":
		out.Modeled, err = c.checkMetric(t)
	case "rule":
		out.Modeled, err = c.checkRule(t)
	}
	if err == nil && t.TermType == "dim_value" {
		out.Modeled, err = c.checkDimValue(t)
	}
	if err == nil && out.Modeled {
		err = c.checkDeprecatedDeps(t)
	}
	if err != nil {
		return nil, err
	}
	if err := c.checkDrift(id); err != nil {
		return nil, err
	}
	var needsAlias bool
	if err := tx.QueryRow(ctx, "SELECT visibility='public' AND NOT EXISTS(SELECT FROM alias_binding WHERE term_id=$1 AND status IN ('draft','published')) FROM term WHERE id=$1", id).Scan(&needsAlias); err != nil {
		return nil, err
	}
	if needsAlias {
		c.warnings = append(c.warnings, Issue{Path: "aliases", Message: "公開術語尚未設定別名"})
	}
	out.Warnings = c.warnings
	out.Issues = c.issues
	if out.Issues == nil {
		out.Issues = []Issue{}
	}
	out.Valid = len(out.Issues) == 0
	return out, nil
}

// checkEntity 實體：只要有詳情或有屬性指向它，就必須至少有一個主鍵屬性。
func (c *checker) checkEntity(t *metaTerm) (bool, error) {
	def, err := c.entity(t.ID)
	if err != nil {
		return false, err
	}
	var attrs, keys int
	if err := c.tx.QueryRow(c.ctx, `SELECT count(*), count(*) FILTER (WHERE is_key) FROM attribute_def
		WHERE entity_term_id = $1`, t.ID).Scan(&attrs, &keys); err != nil {
		return false, err
	}
	if def == nil && attrs == 0 {
		return false, nil
	}
	if def != nil {
		if err := c.checkEntityRoles(t.ID, def); err != nil {
			return false, err
		}
	}
	if keys == 0 {
		c.add("spec.keys", "實體至少需要一個主鍵屬性（is_key=true 的屬性）")
	}
	return true, nil
}

// checkAttribute 屬性：必須指定實體與數據類型；時間屬性與主鍵的約束；字段綁定只能落在實體的數據集上。
func (c *checker) checkAttribute(t *metaTerm) (bool, error) {
	a, err := c.attr(t.ID)
	if err != nil {
		return false, err
	}
	if a == nil {
		if t.TermType == "attribute" {
			c.add("spec", "attribute 類型的術語必須有結構化定義（所屬實體、種類、數據類型）")
			return true, nil
		}
		return false, nil
	}
	if a.Entity == nil {
		c.add("spec.entity", "必須指定所屬實體")
	}
	if a.DataType == nil {
		c.add("spec.data_type", "必須指定數據類型")
	}
	if a.Kind == "time" && a.DataType != nil && *a.DataType != "date" && *a.DataType != "datetime" && *a.DataType != "timestamp" {
		c.add("spec.data_type", "時間屬性的數據類型必須是 date 或 datetime")
	}
	if a.Kind != "time" && len(a.TimeGrains) > 0 {
		c.add("spec.time_grains", "只有 kind=time 的屬性可以設置時間粒度")
	}
	if a.IsKey && a.Kind != "identifier" {
		c.add("spec.is_key", "主鍵屬性的種類必須是 identifier")
	}
	var physical *string
	if err = c.tx.QueryRow(c.ctx, "SELECT extra->>'inferred_physical_type' FROM term WHERE id=$1", t.ID).Scan(&physical); err != nil {
		return false, err
	}
	if physical != nil && a.DataType != nil && *a.DataType == "string" {
		c.warnings = append(c.warnings, Issue{Path: "spec.data_type", Message: "未知物理類型 " + *physical + "，採用 string"})
	}
	if err := c.checkAttributeSemantics(t.ID, a); err != nil {
		return false, err
	}
	if a.Entity != nil {
		if err := c.checkAttributeBindings(t, *a.Entity); err != nil {
			return false, err
		}
	}
	return true, nil
}

// checkAttributeBindings 屬性的字段綁定只能落在其實體的數據集上：主數據集，或登記了實體主鍵綁定（role=key）的數據集。
// 實體還沒有任何數據集信息時跳過（尚未綁定，不算錯）。
func (c *checker) checkAttributeBindings(t *metaTerm, entity int64) error {
	allowed, err := int64Column(c.ctx, c.tx, `
		SELECT primary_dataset_id FROM entity_def WHERE term_id = $1 AND primary_dataset_id IS NOT NULL
		UNION
		SELECT f.dataset_id FROM field_binding b JOIN dataset_field f ON f.id = b.field_id
		  JOIN attribute_def a ON a.term_id = b.term_id
		 WHERE a.entity_term_id = $1 AND a.is_key AND b.role = 'key'`, entity)
	if err != nil || len(allowed) == 0 {
		return err
	}
	used, err := int64Column(c.ctx, c.tx, `SELECT DISTINCT f.dataset_id FROM field_binding b
		JOIN dataset_field f ON f.id = b.field_id WHERE b.term_id = $1 ORDER BY 1`, t.ID)
	if err != nil {
		return err
	}
	for _, ds := range used {
		if !slices.Contains(allowed, ds) {
			label, err := datasetLabel(c.ctx, c.tx, ds)
			if err != nil {
				return err
			}
			c.add("field_bindings", "字段綁定落在數據集 %s，它不是實體 %s 的數據集（主數據集或登記了主鍵綁定的數據集）",
				label, c.name(entity))
		}
	}
	return nil
}

// checkMetric 指標：按種類檢查必填項、引用指標的種類、維度可達性與可加性。
func (c *checker) checkMetric(t *metaTerm) (bool, error) {
	m, err := c.metric(t.ID)
	if err != nil || m == nil {
		return false, err
	}
	var entity *int64
	switch m.Kind {
	case "atomic":
		if entity, err = c.checkAtomic(m); err != nil {
			return false, err
		}
	case "derived":
		if entity, err = c.checkDerived(t, m); err != nil {
			return false, err
		}
	case "composite":
		if err = c.checkComposite(t, m); err != nil {
			return false, err
		}
	}
	if m.Kind == "comparison" {
		entity, err = c.metricEntity(t.ID, 0)
		if err != nil {
			return true, err
		}
	}
	if err := c.checkPolicies(t.ID, m, entity); err != nil {
		return true, err
	}
	return true, c.checkDims(t, m, entity)
}

// checkAtomic 原子指標：度量與聚合必填，聚合方式要與度量的種類、數據類型匹配；返回主體實體。
func (c *checker) checkAtomic(m *metricDef) (*int64, error) {
	if m.Measure == nil {
		c.add("spec.measure", "原子指標必須指定度量屬性")
	}
	if m.Aggregation == nil {
		c.add("spec.aggregation", "原子指標必須指定聚合方式")
	}
	if m.Measure == nil {
		return nil, nil
	}
	a, err := c.attr(*m.Measure)
	if err != nil {
		return nil, err
	}
	if a == nil || a.Entity == nil {
		c.add("spec.measure", "度量屬性 %s 尚未建模（缺少所屬實體）", c.name(*m.Measure))
		return nil, nil
	}
	e, err := c.entity(*a.Entity)
	if err != nil {
		return nil, err
	}
	if e != nil && e.Abstract {
		c.add("spec.measure", "抽象實體不可作為原子指標的度量實體")
	}
	if m.Aggregation != nil {
		agg := *m.Aggregation
		switch {
		case (agg == "sum" || agg == "avg") && a.Kind != "measure":
			c.add("spec.measure", "%s 只能用於 kind=measure 的屬性，%s 是 %s", agg, c.name(*m.Measure), a.Kind)
		case (agg == "min" || agg == "max") && a.Kind != "measure" && a.Kind != "time":
			c.add("spec.measure", "%s 只能用於 measure 或 time 屬性，%s 是 %s", agg, c.name(*m.Measure), a.Kind)
		case a.DataType != nil && !domain.AggregationFits(agg, *a.DataType):
			c.add("spec.aggregation", "%s 不能用於 %s 類型的度量", agg, *a.DataType)
		}
		if m.Additivity != nil && *m.Additivity == "additive" && domain.DefaultAdditivity(agg) != "additive" {
			c.add("spec.additivity", "%s 聚合的指標不可加，不能聲明為 additive", agg)
		}
	}
	return a.Entity, nil
}

// checkDerived 派生指標：基礎指標必須是已建模的原子指標；時間週期與修飾規則至少一項；
// 修飾規則必須是 filter，且作用的實體要從指標主體可到達。返回主體實體。
func (c *checker) checkDerived(t *metaTerm, m *metricDef) (*int64, error) {
	if m.Base == nil {
		c.add("spec.base", "派生指標必須指定基礎指標")
		return nil, nil
	}
	base, err := c.metric(*m.Base)
	if err != nil {
		return nil, err
	}
	if base == nil || base.Kind != "atomic" {
		c.add("spec.base", "派生指標的基礎指標必須是已建模的原子指標：%s", c.name(*m.Base))
	}
	if m.TimePeriod == nil && len(m.Modifiers) == 0 {
		c.add("spec", "派生指標至少需要時間週期（time_period）或修飾規則（modifiers）之一")
	}
	entity, err := c.metricEntity(t.ID, 0)
	if err != nil {
		return nil, err
	}
	var reach map[int64]bool
	if entity != nil {
		if reach, err = c.reachable(*entity); err != nil {
			return nil, err
		}
	}
	for i, ruleID := range m.Modifiers {
		path := fmt.Sprintf("spec.modifiers[%d]", i)
		r, err := loadRuleDef(c.ctx, c.tx, ruleID)
		if err != nil {
			return nil, err
		}
		switch {
		case r == nil:
			c.add(path, "規則 %s 尚未建模", c.name(ruleID))
		case r.Mode != "compile_to_filter" || r.Kind == "classification":
			c.add(path, "修飾規則必須是 filter 規則：%s 是 %s", c.name(ruleID), r.Kind)
		case r.Entity != nil && reach != nil && !reach[*r.Entity]:
			c.add(path, "規則 %s 作用於實體 %s，從指標主體 %s 不可到達", c.name(ruleID), c.name(*r.Entity), c.name(*entity))
		}
	}
	return entity, nil
}

// checkComposite 複合指標：公式必填，引用的指標都要已建模。
func (c *checker) checkComposite(t *metaTerm, m *metricDef) error {
	if m.Formula == nil {
		c.add("spec.formula", "複合指標必須指定公式")
		return nil
	}
	refs, err := c.formulaRefs(t.ID)
	if err != nil {
		return err
	}
	for _, ref := range refs {
		d, err := c.metric(ref)
		if err != nil {
			return err
		}
		if d == nil {
			c.add("spec.formula", "公式引用的指標 %s 尚未建模", c.name(ref))
		}
	}
	return nil
}

// checkDims 維度校驗：原子指標的維度必須屬於主體可到達的實體；派生 / 複合顯式列出的維度必須是上游維度的子集。
func (c *checker) checkDims(t *metaTerm, m *metricDef, entity *int64) error {
	if len(m.Dimensions) == 0 {
		return nil
	}
	dims, via, err := c.expandedDims(m)
	if err != nil {
		return err
	}
	for i, id := range dims {
		a, err := c.attr(id)
		if err != nil {
			return err
		}
		if a != nil && !a.groupable() {
			if slices.Contains(a.Capabilities, "filter") {
				allowed, err := c.inferredMetric(t.ID)
				if err != nil {
					return err
				}
				if allowed {
					continue
				}
			}
			c.add(fmt.Sprintf("spec.dimensions[%d]", i), "屬性未開放 group")
		}
	}
	if m.Kind == "atomic" {
		if entity == nil {
			return nil
		}
		reach, err := c.reachable(*entity)
		if err != nil {
			return err
		}
		for i, dim := range dims {
			path := fmt.Sprintf("spec.dimensions[%d]", i)
			owner, err := c.attrEntity(dim)
			if err != nil {
				return err
			}
			if owner != nil && reach[*owner] {
				if err := c.checkPath(*entity, *owner, via[dim], path); err != nil {
					return err
				}
			}
			switch {
			case owner == nil:
				c.add(path, "維度 %s 尚未建模（缺少所屬實體）", c.name(dim))
			case !reach[*owner]:
				c.add(path, "維度 %s 屬於實體 %s，從指標主體 %s 不可到達（只能沿 many_to_one / one_to_one 關係取維度）",
					c.name(dim), c.name(*owner), c.name(*entity))
			}
		}
		return nil
	}
	upstream, err := c.upstreamDims(t.ID, m)
	if err != nil {
		return err
	}
	for i, dim := range dims {
		if !slices.Contains(upstream, dim) {
			c.add(fmt.Sprintf("spec.dimensions[%d]", i), "維度 %s 不在上游指標的可用維度中", c.name(dim))
		}
	}
	return nil
}

// checkRule 規則：實體與條件必填；條件中的屬性要從規則實體可到達，取值要符合屬性的數據類型。
func (c *checker) checkRule(t *metaTerm) (bool, error) {
	r, err := loadRuleDef(c.ctx, c.tx, t.ID)
	if err != nil {
		return false, err
	}
	if r == nil {
		c.add("spec", "rule 類型的術語必須有結構化定義（種類、實體、條件）")
		return true, nil
	}
	if r.Entity == nil {
		c.add("spec.entity", "必須指定規則作用的實體")
	}
	if err := c.checkDecision(r); err != nil {
		return true, err
	}
	if r.Kind == "classification" {
		return true, nil
	}
	if r.Condition == nil {
		c.add("spec.condition", "必須指定條件")
		return true, nil
	}
	cond, err := domain.ParseCondition(r.Condition, "spec.condition")
	if err != nil {
		c.add("spec.condition", "%v", err)
		return true, nil
	}
	var reach map[int64]bool
	if r.Entity != nil {
		if reach, err = c.reachable(*r.Entity); err != nil {
			return false, err
		}
	}
	return true, cond.Walk(func(leaf *domain.Condition, path string) error {
		if leaf.Term != nil {
			return nil
		}
		id := toID(leaf.Attr)
		a, err := c.attr(id)
		if err != nil {
			return err
		}
		if a == nil || a.Entity == nil {
			c.add(path+".attr", "屬性 %s 尚未建模（缺少所屬實體）", c.name(id))
			return nil
		}
		if r.Entity != nil && reach[*a.Entity] {
			if err := c.checkPath(*r.Entity, *a.Entity, leaf.Via, path+".via"); err != nil {
				return err
			}
		}
		if reach != nil && !reach[*a.Entity] {
			c.add(path+".attr", "屬性 %s 屬於實體 %s，從規則實體 %s 不可到達", c.name(id), c.name(*a.Entity), c.name(*r.Entity))
		}
		if a.DataType != nil {
			members, err := c.enumValues(id, a)
			if err != nil {
				return err
			}
			for i, v := range leaf.Values {
				if p, ok := v.(map[string]any); ok {
					code, _ := p["param"].(string)
					if len(p) != 1 || !slices.ContainsFunc(r.Parameters, func(x domain.Parameter) bool { return x.Code == code && x.Type == *a.DataType }) {
						c.add(path, "參數未宣告或型別錯誤：%s", code)
					}
					continue
				}
				if !domain.ValueFits(*a.DataType, leaf.Op, v) {
					c.add(fmt.Sprintf("%s.values[%d]", path, i), "取值 %v 不符合屬性 %s 的數據類型 %s", v, c.name(id), *a.DataType)
				} else if leaf.Op != "like" && !a.ValueDomain.Contains(*a.DataType, v, members) {
					c.add(fmt.Sprintf("%s.values[%d]", path, i), "取值 %v 超出屬性值域", v)
				}
			}
		}
		return nil
	}, "spec.condition")
}

// checkDimValue 維度取值：通過 value_of 指向屬性時，其值映射必須落在該屬性綁定的字段上（屬性尚未綁定時跳過）。
func (c *checker) checkDimValue(t *metaTerm) (bool, error) {
	attrs, err := int64Column(c.ctx, c.tx, `SELECT to_term_id FROM term_relation
		WHERE from_term_id = $1 AND rel_type = 'value_of' ORDER BY to_term_id`, t.ID)
	if err != nil || len(attrs) == 0 {
		return false, err
	}
	fields, err := int64Column(c.ctx, c.tx, `SELECT field_id FROM field_binding WHERE term_id = ANY($1)`, attrs)
	if err != nil || len(fields) == 0 {
		return true, err
	}
	rows, err := c.tx.Query(c.ctx, `SELECT DISTINCT f.name FROM value_mapping v JOIN dataset_field f ON f.id = v.field_id
		WHERE v.term_id = $1 AND NOT (v.field_id = ANY($2)) ORDER BY 1`, t.ID, fields)
	if err != nil {
		return false, err
	}
	stray, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return false, err
	}
	if len(stray) > 0 {
		names := make([]string, 0, len(attrs))
		for _, a := range attrs {
			names = append(names, c.name(a))
		}
		c.add("value_mappings", "值映射落在字段 %s 上，不是所屬屬性 %s 綁定的字段",
			strings.Join(stray, ", "), strings.Join(names, ", "))
	}
	return true, nil
}

// checkDeprecatedDeps 依賴的術語不能是已廢棄的。
func (c *checker) checkDeprecatedDeps(t *metaTerm) error {
	deps, err := int64Column(c.ctx, c.tx, `SELECT DISTINCT d.depends_on FROM term_dependency d
		JOIN term x ON x.id = d.depends_on WHERE d.term_id = $1 AND x.status = 'deprecated' ORDER BY 1`, t.ID)
	for _, id := range deps {
		c.add("dependencies", "引用了已廢棄的術語 %s，請改用替代術語", c.name(id))
	}
	return err
}

// toID 把條件樹存儲形態中的引用（JSON 數字）轉為 term id。
func toID(v any) int64 {
	switch x := v.(type) {
	case float64:
		return int64(x)
	case int64:
		return x
	}
	return 0
}

// unpublishedDeps 返回尚未發布的依賴（審批時要求依賴已就緒）。
func unpublishedDeps(ctx context.Context, tx pgx.Tx, id int64) ([]string, error) {
	rows, err := tx.Query(ctx, `SELECT DISTINCT d.code || ':' || x.code || '（' || x.status || '）'
		FROM term_dependency dep JOIN term x ON x.id = dep.depends_on JOIN business_domain d ON d.id = x.domain_id
		WHERE dep.term_id = $1 AND x.status <> 'published' ORDER BY 1`, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// requireValid 提交 / 審批前運行校驗，有問題時返回 422 並列出全部問題。
func (s *Service) requireValid(ctx context.Context, tx pgx.Tx, id int64) error {
	v, err := s.ValidateTerm(ctx, tx, id)
	if err != nil || v.Valid {
		return err
	}
	return validationError(v.Issues)
}

// validationError 將阻擋提交或匯入的校驗問題連同欄位位置回傳給作者。
func validationError(issues []Issue) error {
	msgs := make([]string, 0, len(issues))
	for _, i := range issues {
		msgs = append(msgs, i.Path+": "+i.Message)
	}
	return domain.Invalid("元模型校驗未通過：%s", strings.Join(msgs, "; "))
}

// inferredMetric identifies a published or draft simplified contract that can authorize filter-only dimensions.
func (c *checker) inferredMetric(id int64) (bool, error) {
	var yes bool
	err := c.tx.QueryRow(c.ctx, `SELECT EXISTS(SELECT FROM term model JOIN term metric ON metric.id=$1 WHERE model.origin='generated' AND model.term_type='model' AND (model.generated_by=metric.id OR model.generated_by=metric.generated_by))`, id).Scan(&yes)
	return yes, err
}
