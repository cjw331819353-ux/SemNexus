package domain

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// ValueDomain 宣告自由值、枚舉、區間或樣式，枚舉成員另由 value_of 關係提供。
type ValueDomain struct {
	Kind    string `json:"kind"`
	Min     any    `json:"min,omitempty"`
	Max     any    `json:"max,omitempty"`
	Pattern string `json:"pattern,omitempty"`
	Unknown any    `json:"unknown_value,omitempty"`
}

// compareDomainValue 以資料型別比較數值、日期、時間或字串；兩端在比較前均須通過型別校驗。
func compareDomainValue(typ string, a, b any) int {
	if x, ok := a.(float64); ok {
		return cmp.Compare(x, b.(float64))
	}
	x, y := a.(string), b.(string)
	if typ == "datetime" || typ == "timestamp" {
		parse := func(s string) time.Time {
			for _, layout := range []string{time.RFC3339, time.DateTime, "2006-01-02T15:04:05"} {
				if t, err := time.Parse(layout, s); err == nil {
					return t
				}
			}
			return time.Time{}
		}
		return parse(x).Compare(parse(y))
	}
	return strings.Compare(x, y)
}

// Validate 檢查界限型別與順序，編譯樣式並要求列舉至少登記一個成員。
func (v *ValueDomain) Validate(typ string, members []string) error {
	if v == nil {
		return nil
	}
	switch v.Kind {
	case "free":
		return nil
	case "enumeration":
		if len(members) == 0 {
			return fmt.Errorf("enumeration 至少需要一個 value_of 取值")
		}
	case "range":
		if !slices.Contains([]string{"decimal", "integer", "currency", "percentage", "date", "datetime", "timestamp", "string"}, typ) || !ValueFits(typ, "eq", v.Min) || !ValueFits(typ, "eq", v.Max) {
			return fmt.Errorf("min 與 max 必須符合 %s 型別", typ)
		}
		if compareDomainValue(typ, v.Min, v.Max) > 0 {
			return fmt.Errorf("min 不得大於 max")
		}
	case "pattern":
		if typ != "string" || v.Pattern == "" {
			return fmt.Errorf("pattern 需要文字型別與非空樣式")
		}
		if _, err := regexp.Compile(v.Pattern); err != nil {
			return err
		}
	default:
		return fmt.Errorf("未知的值域種類 %s", v.Kind)
	}
	return nil
}

// Contains 以同一份值域檢查規則字面值。枚舉對照術語編碼、名稱或已登記的物理值。
func (v *ValueDomain) Contains(typ string, value any, members []string) bool {
	if v == nil {
		return true
	}
	if !ValueFits(typ, "eq", value) || v.Validate(typ, members) != nil {
		return false
	}
	switch v.Kind {
	case "enumeration":
		return slices.Contains(members, fmt.Sprint(value))
	case "range":
		return compareDomainValue(typ, value, v.Min) >= 0 && compareDomainValue(typ, value, v.Max) <= 0
	case "pattern":
		matched, _ := regexp.MatchString(v.Pattern, fmt.Sprint(value))
		return matched
	}
	return true
}
