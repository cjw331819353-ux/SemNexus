package domain

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

// 統一語義元模型的領域規則（docs/11-semantic-metamodel.md）：
// 枚舉取值、複合指標公式的解析、業務規則條件樹的解析與取值類型校驗。
// 這裡只做與數據庫無關的純結構校驗；引用是否存在、類型是否正確由 app 層完成。

// 元模型枚舉。
var (
	EntityKinds       = []string{"master", "transaction", "event", "reference", "snapshot", "association", "virtual"}
	TemporalModes     = []string{"static", "event", "effective_dated", "snapshot"}
	Sensitivities     = []string{"public", "internal", "confidential", "restricted"}
	Capabilities      = []string{"filter", "group", "sort"}
	ValueDomainKinds  = []string{"free", "enumeration", "range", "pattern"}
	NullPolicies      = []string{"ignore", "as_zero"}
	ZeroDivisions     = []string{"null", "zero", "error"}
	ComparisonOffsets = []string{"yoy", "mom", "wow", "dod", "custom"}
	ComparisonOutputs = []string{"value", "diff", "ratio"}
	ModelKinds        = []string{"analytical", "entity"}
	ModelRoleKinds    = []string{"fact", "dimension", "bridge", "time"}
	ExecutionModes    = []string{"documentation_only", "compile_to_filter", "quality_check"}
	HitPolicies       = []string{"first", "unique"}
	ConceptKinds      = []string{"object", "event", "state", "classification", "quantitative", "process", "abstract"}
	AttributeKinds    = []string{"identifier", "dimension", "measure", "time", "descriptive", "derived"}
	DataTypes         = []string{"string", "integer", "decimal", "boolean", "date", "datetime", "timestamp", "currency", "percentage"}
	TimeGrains        = []string{"day", "week", "month", "quarter", "year"}
	MetricKinds       = []string{"atomic", "derived", "composite", "comparison"}
	Aggregations      = []string{"sum", "count", "count_distinct", "avg", "min", "max", "first", "last"}
	Additivities      = []string{"additive", "semi_additive", "non_additive"}
	Directions        = []string{"higher_better", "lower_better", "neutral"}
	RuleKinds         = []string{"filter", "constraint", "classification"}
	Severities        = []string{"error", "warning"}
	Cardinalities     = []string{"one_to_one", "one_to_many", "many_to_one", "many_to_many"}
	RelationTypes     = []string{"is_a", "part_of", "related", "antonym", "value_of", "denotes", "equivalent_in_scope"}
	ConditionOps      = []string{"ge", "gt", "le", "lt", "eq", "ne", "in", "not_in", "between", "like", "is_null", "not_null"}
	AttributeTypes    = []string{"attribute", "dimension"} // 帶 attribute_def 的術語類型
	NumericDataTypes  = []string{"integer", "decimal", "currency", "percentage"}
)

// SpecKind 返回術語類型對應的 spec 種類（entity / attribute / metric / rule）；沒有 spec 的類型返回空串。
func SpecKind(termType string) string {
	switch termType {
	case "entity", "metric", "rule", "concept", "hierarchy", "model":
		return termType
	case "attribute", "dimension":
		return "attribute"
	}
	return ""
}

// DefaultAdditivity 按聚合方式給出原子指標的默認可加性：sum / count 可加，其餘不可加。
func DefaultAdditivity(aggregation string) string {
	if aggregation == "first" || aggregation == "last" {
		return "semi_additive"
	}
	if aggregation == "sum" || aggregation == "count" {
		return "additive"
	}
	return "non_additive"
}

// AggregationFits 判斷聚合方式能否用於該數據類型的度量：
// sum / avg 只能用於數值；min / max 可用於數值與日期；count / count_distinct 不限。
func AggregationFits(aggregation, dataType string) bool {
	switch aggregation {
	case "sum", "avg":
		return slices.Contains(NumericDataTypes, dataType)
	case "min", "max":
		return slices.Contains(NumericDataTypes, dataType) || dataType == "date" || dataType == "datetime" || dataType == "timestamp"
	}
	return true
}

// ---------------- 複合指標公式 ----------------

// validRef 判斷 code 或 domain:code 形式的術語引用是否合法。
func validRef(ref string) bool {
	d, code, cross := strings.Cut(ref, ":")
	if cross {
		return CodePattern.MatchString(d) && TermCodePattern.MatchString(code)
	}
	return TermCodePattern.MatchString(ref)
}

// ---------------- 業務規則條件樹 ----------------

// Condition 是業務規則條件樹的一個節點，四種形態互斥：
// {"and":[...]} / {"or":[...]} / {"not":{...}} / 葉子 {"attr":ref,"op":op,"values":[...]} / 取值引用 {"term":ref}。
// 引用（Attr / Term）在解析時保持原始 JSON 值，由 app 層解析成 term id 後回寫。
type Condition struct {
	Via    []string     `json:"via,omitempty"`
	And    []*Condition `json:"and,omitempty"`
	Or     []*Condition `json:"or,omitempty"`
	Not    *Condition   `json:"not,omitempty"`
	Attr   any          `json:"attr,omitempty"`
	Op     string       `json:"op,omitempty"`
	Values []any        `json:"values,omitempty"`
	Term   any          `json:"term,omitempty"`
}

// ParseCondition 把 JSON 解碼後的值解析為條件樹，校驗結構、運算符與取值個數；path 用於錯誤定位。
func ParseCondition(v any, path string) (*Condition, error) {
	m, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s: 必須是對象", path)
	}
	shape := ""
	for _, k := range []string{"and", "or", "not", "attr", "term"} {
		if _, ok := m[k]; ok {
			if shape != "" {
				return nil, fmt.Errorf("%s: 必須且只能是 and / or / not / attr / term 之一", path)
			}
			shape = k
		}
	}
	if shape == "" {
		return nil, fmt.Errorf("%s: 必須且只能是 and / or / not / attr / term 之一", path)
	}
	if m[shape] == nil {
		return nil, fmt.Errorf("%s.%s: 不能為 null", path, shape)
	}
	c := &Condition{}
	switch shape {
	case "and", "or":
		key := shape
		items, ok := m[key].([]any)
		if !ok || len(items) == 0 {
			return nil, fmt.Errorf("%s.%s: 必須是非空數組", path, key)
		}
		children := make([]*Condition, 0, len(items))
		for i, it := range items {
			child, err := ParseCondition(it, fmt.Sprintf("%s.%s[%d]", path, key, i))
			if err != nil {
				return nil, err
			}
			children = append(children, child)
		}
		if key == "and" {
			c.And = children
		} else {
			c.Or = children
		}
		return c, checkKeys(m, path, key)
	case "not":
		child, err := ParseCondition(m["not"], path+".not")
		if err != nil {
			return nil, err
		}
		c.Not = child
		return c, checkKeys(m, path, "not")
	case "term":
		c.Term = m["term"]
		return c, checkKeys(m, path, "term")
	}
	c.Attr = m["attr"]
	op, _ := m["op"].(string)
	if !slices.Contains(ConditionOps, op) {
		return nil, fmt.Errorf("%s.op: 取值必須是 %s 之一", path, strings.Join(ConditionOps, " / "))
	}
	c.Op = op
	if raw, has := m["values"]; has && raw != nil {
		values, ok := raw.([]any)
		if !ok {
			return nil, fmt.Errorf("%s.values: 必須是數組", path)
		}
		c.Values = values
	}
	if err := checkArity(op, len(c.Values)); err != nil {
		return nil, fmt.Errorf("%s.values: %v", path, err)
	}
	if raw := m["via"]; raw != nil {
		seq, err := ParseVia(raw)
		if err != nil {
			return nil, fmt.Errorf("%s.via: %w", path, err)
		}
		c.Via = seq
	}
	return c, checkKeys(m, path, "attr", "op", "values", "via")
}

// ParseVia 校驗最多四跳的關係名序列，未提供時由可達性校驗推導唯一路徑。
func ParseVia(raw any) ([]string, error) {
	seq, ok := raw.([]any)
	if !ok || len(seq) > 4 {
		return nil, fmt.Errorf("必須是最多四個關係名稱的陣列")
	}
	out := make([]string, 0, len(seq))
	for _, item := range seq {
		s, ok := item.(string)
		if !ok || !CodePattern.MatchString(s) {
			return nil, fmt.Errorf("無效的關係名稱")
		}
		out = append(out, s)
	}
	return out, nil
}

// checkKeys 拒絕節點中出現未知字段，避免拼錯的字段被靜默忽略。
func checkKeys(m map[string]any, path string, allowed ...string) error {
	for k := range m {
		if !slices.Contains(allowed, k) {
			return fmt.Errorf("%s: 不支持的字段 %q", path, k)
		}
	}
	return nil
}

// checkArity 校驗運算符的取值個數：eq/ne/like 1 個，in/not_in 至少 1 個，between 2 個，is_null/not_null 不帶值。
func checkArity(op string, n int) error {
	switch op {
	case "ge", "gt", "le", "lt", "eq", "ne", "like":
		if n != 1 {
			return fmt.Errorf("%s 需要 1 個取值", op)
		}
	case "in", "not_in":
		if n < 1 {
			return fmt.Errorf("%s 至少需要 1 個取值", op)
		}
	case "between":
		if n != 2 {
			return fmt.Errorf("between 需要 2 個取值（下限、上限）")
		}
	case "is_null", "not_null":
		if n != 0 {
			return fmt.Errorf("%s 不帶取值", op)
		}
	}
	return nil
}

// Walk 深度優先遍歷條件樹，對每個葉子（attr / term）調用 fn；fn 可以改寫節點中的引用。
func (c *Condition) Walk(fn func(leaf *Condition, path string) error, path string) error {
	switch {
	case c.And != nil:
		for i, child := range c.And {
			if err := child.Walk(fn, fmt.Sprintf("%s.and[%d]", path, i)); err != nil {
				return err
			}
		}
	case c.Or != nil:
		for i, child := range c.Or {
			if err := child.Walk(fn, fmt.Sprintf("%s.or[%d]", path, i)); err != nil {
				return err
			}
		}
	case c.Not != nil:
		return c.Not.Walk(fn, path+".not")
	default:
		return fn(c, path)
	}
	return nil
}

// ValueFits 判斷條件取值是否符合屬性的數據類型（like 只允許字符串）。
// JSON 數字解碼為 float64；integer 要求是整數；date / datetime 接受 ISO 8601 字符串。
func ValueFits(dataType, op string, v any) bool {
	if n, ok := v.(json.Number); ok {
		if dataType == "integer" {
			_, err := n.Int64()
			return op != "like" && err == nil
		}
		f, err := n.Float64()
		if err != nil {
			return false
		}
		v = f
	}

	if op == "like" {
		_, ok := v.(string)
		return ok && dataType == "string"
	}
	switch dataType {
	case "string":
		_, ok := v.(string)
		return ok
	case "integer":
		f, ok := v.(float64)
		return ok && f == float64(int64(f))
	case "decimal", "currency", "percentage":
		_, ok := v.(float64)
		return ok
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "date":
		s, ok := v.(string)
		if !ok {
			return false
		}
		_, err := time.Parse(time.DateOnly, s)
		return err == nil
	case "datetime", "timestamp":
		s, ok := v.(string)
		if !ok {
			return false
		}
		for _, layout := range []string{time.RFC3339, time.DateTime, "2006-01-02T15:04:05"} {
			if _, err := time.Parse(layout, s); err == nil {
				return true
			}
		}
		return false
	}
	return true // 數據類型未定義時不做判斷
}
