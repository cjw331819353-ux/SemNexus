package app

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cjw331819353-ux/SemNexus/internal/domain"
)

// metricExpr carries the value and a portable error flag for an explicitly failing divisor.
type metricExpr struct{ value, bad string }

// nullOperand 依上層指標的空值政策處理運算元，保留明確的除零行為。
func nullOperand(v metricExpr, m *MetricSpecOut) metricExpr {
	if v.value != "" && optional(m.NullPolicy) == "as_zero" {
		v.value = "COALESCE(" + v.value + ",0)"
	}
	return v
}

// combineErrors preserves only flags that may signal a failing operation.
func combineErrors(args []metricExpr) string {
	var flags []string
	for _, a := range args {
		if a.bad != "" && !slices.Contains(flags, a.bad) {
			flags = append(flags, a.bad)
		}
	}
	return strings.Join(flags, " OR ")
}

// division emits a guarded quotient in every dialect, including engines which return NULL for division by zero.
func division(a, b metricExpr, policy string) (metricExpr, error) {
	if policy != "null" && policy != "zero" && policy != "error" {
		return metricExpr{}, domain.Invalid("除法缺少已發布的除零策略")
	}
	x := "(" + a.value + " / NULLIF(" + b.value + ",0))"
	bad := combineErrors([]metricExpr{a, b})
	if policy == "zero" {
		x = "(CASE WHEN " + b.value + "=0 THEN 0 ELSE " + x + " END)"
	}
	if policy == "error" {
		bad = combineErrors([]metricExpr{{bad: bad}, {bad: b.value + "=0"}})
	}
	return metricExpr{x, bad}, nil
}

// renderFormula 只發射解析器允許的運算、常數及函數；引用由發布閉包解析，CASE 的錯誤遵循選中的分支。
func renderFormula(n *domain.FormulaNode, policy string, ref func(string) (metricExpr, error)) (metricExpr, error) {
	if n == nil {
		return metricExpr{}, domain.Invalid("發布的公式缺少 AST")
	}
	if n.Op == "ref" {
		return ref(n.Value)
	}
	if n.Op == "number" {
		if _, err := strconv.ParseFloat(n.Value, 64); err != nil {
			return metricExpr{}, domain.Invalid("無效的數字常數")
		}
		return metricExpr{value: n.Value}, nil
	}
	if n.Op == "null" {
		return metricExpr{value: "NULL"}, nil
	}
	args := make([]metricExpr, len(n.Args))
	s := make([]string, len(args))
	size := 0
	for i, v := range n.Args {
		x, err := renderFormula(v, policy, ref)
		if err != nil {
			return metricExpr{}, err
		}
		args[i] = x
		s[i] = x.value
		size += len(x.value) + len(x.bad)
		if size > 128000 {
			return metricExpr{}, domain.Invalid("指標公式展開超出上限")
		}
	}
	result := metricExpr{bad: combineErrors(args)}
	switch n.Op {
	case "/":
		if len(args) == 2 {
			return division(args[0], args[1], policy)
		}
	case "+", "-", "*", "=", "!=", "<>", "<", "<=", ">", ">=", "and", "or":
		if len(args) == 2 {
			result.value = "(" + s[0] + " " + strings.ToUpper(n.Op) + " " + s[1] + ")"
		}
	case "neg":
		if len(s) == 1 {
			result.value = "(-" + s[0] + ")"
		}
	case "abs", "round", "greatest", "least", "nullif", "coalesce":
		result.value = strings.ToUpper(n.Op) + "(" + strings.Join(s, ",") + ")"
		if n.Op == "coalesce" && result.bad != "" {
			var terms, prev []string
			for i, arg := range args {
				if arg.bad != "" {
					conditions := append(slices.Clone(prev), "("+arg.bad+")")
					terms = append(terms, "("+strings.Join(conditions, " AND ")+")")
				}
				prev = append(prev, s[i]+" IS NULL")
			}
			result.bad = strings.Join(terms, " OR ")
		}
	case "case":
		var val, flags strings.Builder
		val.WriteString("(CASE")
		flags.WriteString("(CASE")
		for i := 0; i+1 < len(s); i += 2 {
			fmt.Fprintf(&val, " WHEN %s THEN %s", s[i], s[i+1])
			if args[i].bad != "" {
				fmt.Fprintf(&flags, " WHEN %s THEN 1", args[i].bad)
			}
			fmt.Fprintf(&flags, " WHEN %s THEN %s", s[i], flagColumn(args[i+1].bad))
		}
		if len(s)%2 == 1 {
			val.WriteString(" ELSE " + s[len(s)-1])
			flags.WriteString(" ELSE " + flagColumn(args[len(s)-1].bad))
		} else {
			flags.WriteString(" ELSE 0")
		}
		result.value = val.String() + " END)"
		if result.bad != "" {
			result.bad = flags.String() + " END)=1"
		}
	}
	if result.value == "" {
		return metricExpr{}, domain.Invalid("不支援的公式節點 %s", n.Op)
	}
	return result, nil
}

// flagColumn 將布林錯誤投影成各方言皆能傳回的整數。
func flagColumn(bad string) string {
	if bad == "" {
		return "0"
	}
	return "CASE WHEN " + bad + " THEN 1 ELSE 0 END"
}

// queryWindow 保留包含首尾的兩個日曆日期；零值表示未限制日期。
type queryWindow struct{ start, end time.Time }
type queryOffset struct{ months, days int }

// parseWindow validates the public ISO calendar range before any source is opened.
func parseWindow(r *domain.QueryRange) (queryWindow, error) {
	if r == nil {
		return queryWindow{}, nil
	}
	start, e := time.Parse(time.DateOnly, r.Start)
	end, f := time.Parse(time.DateOnly, r.End)
	if e != nil || f != nil || end.Before(start) || start.Year() < 1 || end.Year() >= 9999 {
		return queryWindow{}, domain.Invalid("time_range 需要有效的起訖日期 YYYY-MM-DD")
	}
	return queryWindow{start, end}, nil
}

// shiftCalendar clamps month offsets at month end instead of rolling an invalid day into the next month.
func shiftCalendar(t time.Time, o queryOffset) time.Time {
	if o.months != 0 {
		first := time.Date(t.Year(), t.Month()+time.Month(o.months), 1, 0, 0, 0, 0, time.UTC)
		last := first.AddDate(0, 1, -1).Day()
		t = first.AddDate(0, 0, min(t.Day(), last)-1)
	}
	return t.AddDate(0, 0, o.days)
}

// shiftWindow 對完整月區間保持月界，其餘區間逐一平移兩個日期並在短月月底截取。
func shiftWindow(w queryWindow, o queryOffset) queryWindow {
	start := shiftCalendar(w.start, o)
	end := shiftCalendar(w.end, o)
	next := w.end.AddDate(0, 0, 1)
	if o.months != 0 && w.start.Day() == 1 && next.Day() == 1 {
		end = shiftCalendar(next, o).AddDate(0, 0, -1)
	}
	return queryWindow{start, end}
}

// offsetFor maps the frozen comparison contract to a signed shift, with custom offsets expressed in days.
func offsetFor(c *Comparison) (queryOffset, error) {
	if c != nil {
		switch c.Offset {
		case "yoy":
			return queryOffset{months: -12}, nil
		case "mom":
			return queryOffset{months: -1}, nil
		case "wow":
			return queryOffset{days: -7}, nil
		case "dod":
			return queryOffset{days: -1}, nil
		case "custom":
			if c.N != nil && *c.N != 0 && *c.N >= -36500 && *c.N <= 36500 {
				return queryOffset{days: -*c.N}, nil
			}
		}
	}
	return queryOffset{}, domain.Invalid("缺少可執行的比較期偏移")
}

var relativeCode = regexp.MustCompile(`^last_([1-9][0-9]{0,3})_(days|weeks|months|years)$`)

// narrowWindow reads a machine-readable rolling period; existing canonical last_N_units terms use the same calendar.
func narrowWindow(t *TermOut, w queryWindow) (queryWindow, error) {
	if w.end.IsZero() {
		return w, domain.Invalid("週期指標 %s 需要 time_range 指定基準日", t.Code)
	}
	unit := ""
	n := 0
	if raw, ok := t.Extra["window"].(map[string]any); ok {
		unit, _ = raw["unit"].(string)
		n, _ = strconv.Atoi(fmt.Sprint(raw["count"]))
	} else if m := relativeCode.FindStringSubmatch(t.Code); m != nil {
		n, _ = strconv.Atoi(m[1])
		unit = strings.TrimSuffix(m[2], "s")
	}
	if n < 1 || n > 9999 {
		return w, domain.Invalid("週期 %s 需要結構化 extra.window 定義", t.Code)
	}
	start := w.end.AddDate(0, 0, 1)
	switch unit {
	case "day":
		start = start.AddDate(0, 0, -n)
	case "week":
		start = start.AddDate(0, 0, -7*n)
	case "month":
		start = shiftCalendar(start, queryOffset{months: -n})
	case "year":
		start = shiftCalendar(start, queryOffset{months: -12 * n})
	default:
		return w, domain.Invalid("週期 %s 的單位無法執行", t.Code)
	}
	if start.After(w.start) {
		w.start = start
	}
	return w, nil
}
