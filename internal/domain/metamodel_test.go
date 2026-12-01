package domain

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// TestParseFormula 覆蓋合法公式的引用收集與各類語法錯誤。
func TestParseFormula(t *testing.T) {
	ok := map[string][]string{
		"{pay_amount} / {pay_buyers}":  {"pay_amount", "pay_buyers"},
		"({a} - {b}) / {b} * 100":      {"a", "b"},
		"-{a} + 0.5 * { common:days }": {"a", "common:days"},
		"{gmv.total}":                  {"gmv.total"},
		"case when coalesce({a}, 0) > 0 then round(abs({a}) / nullif({b}, 0), 2) else least(greatest({a}, 0), 1) end": {"a", "b"},
		"{a}*{a}":   {"a"},
		"(( {x} ))": {"x"},
		"{ecommerce:pay_amount} / {ecommerce:buyers}": {"ecommerce:pay_amount", "ecommerce:buyers"},
	}
	for expr, want := range ok {
		got, err := ParseFormula(expr)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("ParseFormula(%q) = %v, %v; want %v", expr, got, err, want)
		}
	}
	bad := map[string]string{
		"":                          "不能為空",
		"1 + 2":                     "至少要引用一個指標",
		"{a} +":                     "不完整",
		"{a} {b}":                   "無法解析",
		"({a}":                      "右括號",
		"{a":                        "右花括號",
		"{Bad-Code}":                "格式不正確",
		"{a} % 2":                   "無法解析",
		"{a} / 1.2.3":               "格式不正確",
		"abs({a}, {a})":             "參數數量",
		"nullif({a})":               "參數數量",
		"case when {a} > 0 {a} end": "缺少 then",
		"SUM({a})":                  "不允許出現",
		"{a:b:c}":                   "格式不正確",
		"{a} + )":                   "不允許出現",
		"{a} ^ 2":                   "無法解析",
		"{ecommerce:}":              "格式不正確",
		"{:pay_amount}":             "格式不正確",
	}
	for expr, want := range bad {
		_, err := ParseFormula(expr)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("ParseFormula(%q) err = %v; want contains %q", expr, err, want)
		}
	}
}

// decode 把 JSON 文本解碼為 any（與 HTTP 層解碼方式一致）。
func decode(t *testing.T, raw string) any {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// TestParseCondition 覆蓋合法條件樹的遍歷與結構錯誤。
func TestParseCondition(t *testing.T) {
	c, err := ParseCondition(decode(t, `{"and":[
		{"attr":"order.status","op":"in","values":["PAID","DONE"]},
		{"not":{"attr":"order.is_test","op":"eq","values":[true]}},
		{"or":[{"term":"vip"},{"attr":"order.amt","op":"between","values":[1,2]},{"attr":"order.note","op":"is_null"}]}
	]}`), "condition")
	if err != nil {
		t.Fatal(err)
	}
	var leaves []string
	err = c.Walk(func(leaf *Condition, path string) error {
		if leaf.Term != nil {
			leaves = append(leaves, path+"=term:"+leaf.Term.(string))
		} else {
			leaves = append(leaves, path+"="+leaf.Attr.(string)+":"+leaf.Op)
		}
		return nil
	}, "condition")
	want := []string{
		"condition.and[0]=order.status:in",
		"condition.and[1].not=order.is_test:eq",
		"condition.and[2].or[0]=term:vip",
		"condition.and[2].or[1]=order.amt:between",
		"condition.and[2].or[2]=order.note:is_null",
	}
	if err != nil || !slices.Equal(leaves, want) {
		t.Fatalf("leaves = %v, %v", leaves, err)
	}
	// 解析結果重新序列化後仍可解析（存儲形態可回讀）
	raw, _ := json.Marshal(c)
	if _, err := ParseCondition(decode(t, string(raw)), "condition"); err != nil {
		t.Fatalf("roundtrip: %v (%s)", err, raw)
	}

	bad := map[string]string{
		`[]`:                 "必須是對象",
		`{}`:                 "必須且只能是",
		`{"and":[],"or":[]}`: "必須且只能是",
		`{"and":[]}`:         "非空數組",
		`{"and":null}`:       "不能為 null",
		`{"attr":"a","op":"invalid","values":[1]}`:                             "op",
		`{"attr":"a","op":"eq"}`:                                               "需要 1 個取值",
		`{"attr":"a","op":"in","values":[]}`:                                   "至少需要 1 個取值",
		`{"attr":"a","op":"between","values":[1]}`:                             "需要 2 個取值",
		`{"attr":"a","op":"is_null","values":[1]}`:                             "不帶取值",
		`{"attr":"a","op":"eq","values":1}`:                                    "必須是數組",
		`{"attr":"a","op":"eq","values":[1],"x":1}`:                            "不支持的字段",
		`{"not":{"attr":"a","op":"eq","values":[]}}`:                           "condition.not.values",
		`{"and":[{"attr":"a","op":"eq","values":[1]},{"term":"v","op":"eq"}]}`: "condition.and[1]: 不支持的字段",
	}
	for raw, want := range bad {
		_, err := ParseCondition(decode(t, raw), "condition")
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("ParseCondition(%s) err = %v; want contains %q", raw, err, want)
		}
	}
}

// TestValueFits 覆蓋各數據類型的取值判斷。
func TestValueFits(t *testing.T) {
	cases := []struct {
		dataType, op string
		v            any
		want         bool
	}{
		{"string", "eq", "PAID", true}, {"string", "eq", 1.0, false},
		{"integer", "eq", 3.0, true}, {"integer", "eq", 3.5, false}, {"integer", "eq", "3", false},
		{"decimal", "between", 3.5, true}, {"boolean", "eq", true, true}, {"boolean", "eq", "true", false},
		{"date", "eq", "2026-12-01", true}, {"date", "eq", "2026-13-01", false},
		{"datetime", "eq", "2026-12-01T08:00:00Z", true}, {"datetime", "eq", "2026-12-01 08:00:00", true},
		{"datetime", "eq", "yesterday", false},
		{"string", "like", "VIP%", true}, {"integer", "like", "1%", false},
	}
	for _, c := range cases {
		if got := ValueFits(c.dataType, c.op, c.v); got != c.want {
			t.Errorf("ValueFits(%s, %s, %v) = %v; want %v", c.dataType, c.op, c.v, got, c.want)
		}
	}
}

// TestMetricRules 覆蓋聚合適用性、默認可加性與 spec 種類映射。
func TestMetricRules(t *testing.T) {
	if !AggregationFits("sum", "decimal") || AggregationFits("sum", "string") || !AggregationFits("max", "date") ||
		AggregationFits("avg", "date") || !AggregationFits("count_distinct", "string") {
		t.Error("AggregationFits")
	}
	if DefaultAdditivity("sum") != "additive" || DefaultAdditivity("count") != "additive" ||
		DefaultAdditivity("count_distinct") != "non_additive" || DefaultAdditivity("avg") != "non_additive" {
		t.Error("DefaultAdditivity")
	}
	for termType, want := range map[string]string{"entity": "entity", "dimension": "attribute", "attribute": "attribute",
		"metric": "metric", "rule": "rule", "concept": "concept", "dim_value": "", "time_expr": ""} {
		if got := SpecKind(termType); got != want {
			t.Errorf("SpecKind(%s) = %q; want %q", termType, got, want)
		}
	}
	for _, tt := range []string{"attribute", "rule"} {
		if !slices.Contains(TermTypes, tt) {
			t.Errorf("TermTypes 缺少 %s", tt)
		}
	}
}
