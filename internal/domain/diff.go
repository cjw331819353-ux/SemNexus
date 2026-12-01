package domain

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
)

// Change 是兩份 JSON 文檔之間的一處差異。From / To 為 nil 分別表示新增 / 刪除。
type Change struct {
	Path string `json:"path"`
	From any    `json:"from"`
	To   any    `json:"to"`
}

// DiffJSON 比較兩個可序列化為 JSON 的值，按路徑返回葉子級差異（按路徑排序）。
// 對象按鍵比較，數組按下標比較；ignore 中的頂層或任意層鍵名不參與比較（如 id、updated_at）。
// 兩邊先經過 JSON 往返，保證結構體與 map、整數與浮點數的比較口徑一致。
func DiffJSON(a, b any, ignore ...string) ([]Change, error) {
	na, err := normalizeJSON(a)
	if err != nil {
		return nil, err
	}
	nb, err := normalizeJSON(b)
	if err != nil {
		return nil, err
	}
	skip := map[string]bool{}
	for _, k := range ignore {
		skip[k] = true
	}
	out := []Change{}
	diffValue("", na, nb, skip, &out)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

// normalizeJSON 經 JSON 往返得到 map[string]any / []any / 基本類型組成的值。
func normalizeJSON(v any) (any, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var out any
	err = json.Unmarshal(raw, &out)
	return out, err
}

// diffValue 遞歸比較兩個已規範化的值。
func diffValue(path string, a, b any, skip map[string]bool, out *[]Change) {
	ma, aIsMap := a.(map[string]any)
	mb, bIsMap := b.(map[string]any)
	if aIsMap && bIsMap {
		keys := map[string]bool{}
		for k := range ma {
			keys[k] = true
		}
		for k := range mb {
			keys[k] = true
		}
		for k := range keys {
			if skip[k] {
				continue
			}
			diffValue(join(path, k), ma[k], mb[k], skip, out)
		}
		return
	}
	la, aIsList := a.([]any)
	lb, bIsList := b.([]any)
	if aIsList && bIsList {
		n := max(len(la), len(lb))
		for i := range n {
			var x, y any
			if i < len(la) {
				x = la[i]
			}
			if i < len(lb) {
				y = lb[i]
			}
			diffValue(fmt.Sprintf("%s[%d]", path, i), x, y, skip, out)
		}
		return
	}
	if !reflect.DeepEqual(a, b) {
		if path == "" {
			path = "."
		}
		*out = append(*out, Change{Path: path, From: a, To: b})
	}
}

// join 拼接對象路徑。
func join(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}
