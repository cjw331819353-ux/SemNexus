package domain

import (
	"cmp"
	"fmt"
	"math"
	"slices"
)

// Parameter 保存宣告型別與可覆寫的預設值。
type Parameter struct {
	Code     string `json:"code"`
	Type     string `json:"data_type"`
	Default  any    `json:"default,omitempty"`
	Required bool   `json:"required,omitempty"`
}

// Predicate 是決策表共用輸入上的一個比較。
type Predicate struct {
	Op     string `json:"op"`
	Values []any  `json:"values,omitempty"`
}

// DecisionRow 保留作者指定順序，first 策略依此順序取結果。
type DecisionRow struct {
	When   Predicate `json:"when"`
	Output any       `json:"output"`
}

// Decision 的引用在資料庫用 ID，服務輸出時展開為術語。
type Decision struct {
	Policy  string         `json:"hit_policy"`
	Input   map[string]any `json:"input"`
	Rows    []DecisionRow  `json:"rows"`
	Default any            `json:"default_output,omitempty"`
}

// span 表示可開閉的數值區間，點和集合也拆成區間。
type span struct {
	lo, hi         float64
	openLo, openHi bool
}

// intervals 將數字比較正規化，保留邊界以免相鄰區間被誤判重疊。
func (p Predicate) intervals() []span {
	var ns []float64
	for _, v := range p.Values {
		f, ok := v.(float64)
		if !ok {
			return nil
		}
		ns = append(ns, f)
	}
	if len(ns) == 0 {
		return nil
	}
	var out []span
	switch p.Op {
	case "ge", "gt":
		return []span{{ns[0], math.Inf(1), p.Op == "gt", true}}
	case "le", "lt":
		return []span{{math.Inf(-1), ns[0], true, p.Op == "lt"}}
	case "between":
		if len(ns) == 2 {
			return []span{{ns[0], ns[1], false, false}}
		}
	case "eq", "in":
		for _, n := range ns {
			out = append(out, span{n, n, false, false})
		}
	}
	return out
}

// includes 測試一個已知的枚舉值，集合的比較保留型別。
func (p Predicate) includes(v any) bool {
	if f, ok := v.(float64); ok {
		for _, i := range p.intervals() {
			if (f > i.lo || f == i.lo && !i.openLo) && (f < i.hi || f == i.hi && !i.openHi) {
				return true
			}
		}
	}
	return (p.Op == "eq" || p.Op == "in") && slices.ContainsFunc(p.Values, func(x any) bool { return fmt.Sprint(x) == fmt.Sprint(v) })
}

// overlap 判定兩個區間是否共享至少一點。
func (a span) overlap(b span) bool {
	return !(a.hi < b.lo || b.hi < a.lo || a.hi == b.lo && (a.openHi || b.openLo) || b.hi == a.lo && (b.openHi || a.openLo))
}

// AnalyzeDecision 在可判定的值域內求重疊與缺口，樣式或參數只產生警告。
func AnalyzeDecision(d *Decision, typ string, vd *ValueDomain, members []string) (issues, warnings []string) {
	var spans []span
	uncertain := false
	for i, row := range d.Rows {
		p := row.When
		if p.Op == "like" || slices.ContainsFunc(p.Values, func(v any) bool { _, ok := v.(map[string]any); return ok }) {
			uncertain = true
			warnings = append(warnings, fmt.Sprintf("第 %d 行的樣式或參數需人工確認", i+1))
			continue
		}
		interval := p.intervals()
		if typ == "integer" {
			for j, v := range interval {
				if v.openLo {
					interval[j].lo = math.Floor(v.lo) + 1
					interval[j].openLo = false
				}
				if v.openHi {
					interval[j].hi = math.Ceil(v.hi) - 1
					interval[j].openHi = false
				}
			}
		}
		if d.Policy == "unique" {
			overlaps := false
			for _, a := range interval {
				for _, b := range spans {
					if a.overlap(b) {
						overlaps = true
					}
				}
			}
			if len(interval) == 0 {
				for _, prior := range d.Rows[:i] {
					for _, v := range p.Values {
						if prior.When.includes(v) {
							overlaps = true
						}
					}
				}
			}
			if overlaps {
				issues = append(issues, fmt.Sprintf("第 %d 行與先前區間或集合重疊", i+1))
			}
		}
		spans = append(spans, interval...)
	}
	if d.Default != nil || uncertain || vd == nil {
		return
	}
	if vd.Kind == "enumeration" {
		for _, v := range members {
			if !slices.ContainsFunc(d.Rows, func(row DecisionRow) bool { return row.When.includes(v) }) {
				issues = append(issues, "缺少覆蓋值 "+v)
			}
		}
	}
	if vd.Kind == "range" {
		lo, a := vd.Min.(float64)
		hi, b := vd.Max.(float64)
		if !a || !b {
			return
		}
		slices.SortFunc(spans, func(a, b span) int {
			if x := cmp.Compare(a.lo, b.lo); x != 0 {
				return x
			}
			if a.openLo != b.openLo && a.openLo {
				return 1
			}
			if a.openLo != b.openLo {
				return -1
			}
			return 0
		})
		cursor := lo
		open := true
		for _, v := range spans {
			if v.hi < cursor {
				continue
			}
			adjacent := typ == "integer" && !open && v.lo == cursor+1
			if !adjacent && (v.lo > cursor || v.lo == cursor && open && v.openLo) {
				break
			}
			if v.hi > cursor || v.hi == cursor && !v.openHi {
				cursor = v.hi
				open = v.openHi
			}
		}
		if cursor < hi || cursor == hi && open {
			issues = append(issues, "數值區間存在覆蓋缺口")
		}
	}
	return
}

// CheckPredicate 檢查決策列的操作、參數數量與方向，避免空或逆向區間。
func CheckPredicate(p Predicate) error {
	if !slices.Contains([]string{"eq", "in", "ge", "gt", "le", "lt", "between", "like"}, p.Op) {
		return fmt.Errorf("不支援的決策比較 %s", p.Op)
	}
	if err := checkArity(p.Op, len(p.Values)); err != nil {
		return err
	}
	if spans := p.intervals(); len(spans) == 1 && spans[0].lo > spans[0].hi {
		return fmt.Errorf("區間起點大於終點")
	}
	return nil
}
