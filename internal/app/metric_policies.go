package app

import (
	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"slices"
)

// Comparison 表示基準指標相對另一週期的輸出。custom 以 n 指定偏移的週期數。
type Comparison struct {
	Offset string `json:"offset"`
	N      *int   `json:"n,omitempty"`
	Output string `json:"output"`
}

// MetricPolicies 保留會影響計算與顯示結果的明確約定。
type MetricPolicies struct {
	NullPolicy   *string             `json:"null_policy,omitempty"`
	ZeroDivision *string             `json:"zero_division,omitempty"`
	Comparison   *Comparison         `json:"comparison,omitempty"`
	FormulaAST   *domain.FormulaNode `json:"formula_ast,omitempty"`
	Ratio        bool                `json:"ratio,omitempty"`
}

// readComparison 解析比較參數，保留草稿可缺的基礎指標與時間錨點至提交時校驗。
func readComparison(sr *specReader) *Comparison {
	raw, ok := sr.get("comparison")
	if !ok {
		return nil
	}
	obj, ok := raw.(map[string]any)
	if !ok {
		sr.r.fail("spec.comparison", "必須是對象")
		return nil
	}
	r := newSpecReader(obj, "spec.comparison", sr.r)
	c := &Comparison{Offset: optional(r.str("offset", domain.ComparisonOffsets, 0)), Output: optional(r.str("output", domain.ComparisonOutputs, 0)), N: r.whole("n")}
	r.finish()
	return c
}

// timeAnchor 沿基礎指標繼承，原子指標由度量實體的事件或快照時間決定。
func (c *checker) timeAnchor(id int64, seen map[int64]bool) (*int64, error) {
	if seen[id] {
		return nil, nil
	}
	seen[id] = true
	m, err := c.metric(id)
	if err != nil || m == nil {
		return nil, err
	}
	if m.TimeAttr != nil {
		return m.TimeAttr, nil
	}
	if m.Base != nil {
		return c.timeAnchor(*m.Base, seen)
	}
	if m.Measure == nil {
		return nil, nil
	}
	eid, err := c.attrEntity(*m.Measure)
	if err != nil || eid == nil {
		return nil, err
	}
	e, err := c.entity(*eid)
	if err != nil || e == nil {
		return nil, err
	}
	if optional(e.TemporalMode) == "snapshot" {
		return e.SnapshotTime, nil
	}
	return e.EventTime, nil
}

// measureEntities 沿基礎指標與公式展開全部度量實體，供時間角色與分析模型共用。
func (c *checker) measureEntities(id int64) ([]int64, error) {
	return int64Column(c.ctx, c.tx, `WITH RECURSIVE ms(id) AS(VALUES($1::bigint) UNION SELECT dep.depends_on FROM term_dependency dep JOIN ms ON dep.term_id=ms.id WHERE dep.kind IN ('base_metric','formula')) SELECT DISTINCT a.entity_term_id FROM ms JOIN metric_def m ON m.term_id=ms.id JOIN attribute_def a ON a.term_id=m.measure_attr_id WHERE a.entity_term_id IS NOT NULL`, id)
}

// checkPolicies 合併檢查時間錨點、半可加維度、除零行為與比對口徑。
func (c *checker) checkPolicies(id int64, m *metricDef, entity *int64) error {
	anchor, err := c.timeAnchor(id, map[int64]bool{})
	if err != nil {
		return err
	}
	if anchor == nil && (m.TimePeriod != nil || m.Kind == "comparison") {
		c.add("spec.time_attr", "時間週期或比較指標需要時間錨點")
	}
	if m.TimeAttr != nil {
		a, err := c.attr(*m.TimeAttr)
		if err != nil {
			return err
		}
		if a == nil || a.Kind != "time" || a.Entity == nil {
			c.add("spec.time_attr", "錨點必須是時間屬性")
		} else {
			origins := idsOf(entity)
			if entity == nil {
				origins, err = c.measureEntities(id)
				if err != nil {
					return err
				}
			}
			for _, origin := range origins {
				if err := c.checkPath(origin, *a.Entity, nil, "spec.time_attr"); err != nil {
					return err
				}
			}
		}
	}
	if m.FormulaAST.HasOperator("/") && m.ZeroDivision == nil {
		c.add("spec.zero_division", "公式含除法，需指定除零策略")
	}
	if m.Kind == "comparison" {
		if m.Base == nil {
			c.add("spec.base", "比較指標需要基礎指標")
		} else if base, err := c.metric(*m.Base); err != nil {
			return err
		} else if base == nil {
			c.add("spec.base", "比較使用的基礎指標尚未建模")
		}
		v := m.Comparison
		if v == nil || v.Offset == "" || v.Output == "" || v.Offset == "custom" && (v.N == nil || *v.N == 0) {
			c.add("spec.comparison", "需要 offset、output 與自訂偏移量")
		}
		if v != nil && v.Output == "ratio" && m.ZeroDivision == nil {
			c.add("spec.zero_division", "同比率需要除零策略")
		}
	}
	agg := optional(m.Aggregation)
	snapshot := agg == "last" || agg == "first"
	if snapshot && (anchor == nil || !slices.Contains(m.NonAdditive, *anchor)) {
		c.add("spec.non_additive_dimensions", "期初或期末聚合必須包含時間錨點")
	}
	if snapshot && m.Additivity != nil && *m.Additivity != "semi_additive" {
		c.add("spec.additivity", "期初或期末聚合為 semi_additive")
	}
	if optional(m.Additivity) == "semi_additive" && len(m.NonAdditive) == 0 {
		c.add("spec.non_additive_dimensions", "半可加指標至少需要一個不可加維度")
	}
	if len(m.NonAdditive) > 0 {
		dims, err := c.effectiveDims(id, 0)
		if err != nil {
			return err
		}
		for _, dim := range m.NonAdditive {
			if !slices.Contains(dims, dim) {
				c.add("spec.non_additive_dimensions", "%s 不在有效維度中", c.name(dim))
			}
		}
	}
	return nil
}
