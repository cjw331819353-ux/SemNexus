package connectors

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"

	"gopkg.in/yaml.v3"
)

// omap 是保持鍵順序的 JSON / YAML 對象。OpenAPI 文檔中 paths、properties 的順序決定數據集與字段順序，
// Go 的 map 無序，因此解析時保留原始順序。
type omap struct {
	keys []string
	vals map[string]any
}

// newOmap 創建空的有序對象。
func newOmap() *omap { return &omap{vals: map[string]any{}} }

// get 讀取鍵值。
func (m *omap) get(k string) (any, bool) {
	if m == nil {
		return nil, false
	}
	v, ok := m.vals[k]
	return v, ok
}

// val 讀取鍵值，不存在時返回 nil。
func (m *omap) val(k string) any { v, _ := m.get(k); return v }

// set 寫入鍵值；已存在的鍵保持原位置（與 Python dict.update 一致）。
func (m *omap) set(k string, v any) {
	if _, ok := m.vals[k]; !ok {
		m.keys = append(m.keys, k)
	}
	m.vals[k] = v
}

// len 返回鍵數量。
func (m *omap) len() int {
	if m == nil {
		return 0
	}
	return len(m.keys)
}

// asMap 把任意值轉成有序對象（非對象返回 nil）。
func asMap(v any) *omap { m, _ := v.(*omap); return m }

// asList 把任意值轉成數組（非數組返回 nil）。
func asList(v any) []any { l, _ := v.([]any); return l }

// asString 把任意值轉成字符串（非字符串返回空串與 false）。
func asString(v any) (string, bool) { s, ok := v.(string); return s, ok }

// truthy 與 Python 的真值判斷一致：nil、false、0、空串、空數組、空對象為假。
func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case []any:
		return len(x) > 0
	case *omap:
		return x.len() > 0
	case json.Number:
		f, _ := x.Float64()
		return f != 0
	case int:
		return x != 0
	case float64:
		return x != 0
	}
	return true
}

// plain 把有序結構轉成普通 Go 值（用於寫入 JSONB）。
func plain(v any) any {
	switch x := v.(type) {
	case *omap:
		out := make(map[string]any, len(x.keys))
		for _, k := range x.keys {
			out[k] = plain(x.vals[k])
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, it := range x {
			out[i] = plain(it)
		}
		return out
	}
	return v
}

// ---------------- JSON ----------------

// decodeOrderedJSON 解析 JSON 並保留對象鍵順序。數字保留為 json.Number。
func decodeOrderedJSON(raw []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	v, err := decodeJSONValue(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, fmt.Errorf("JSON 結尾有多餘內容")
	}
	return v, nil
}

// decodeJSONValue 遞歸讀取一個 JSON 值。
func decodeJSONValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			m := newOmap()
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				k, _ := kt.(string)
				v, err := decodeJSONValue(dec)
				if err != nil {
					return nil, err
				}
				m.set(k, v)
			}
			_, err := dec.Token() // }
			return m, err
		case '[':
			list := []any{}
			for dec.More() {
				v, err := decodeJSONValue(dec)
				if err != nil {
					return nil, err
				}
				list = append(list, v)
			}
			_, err := dec.Token() // ]
			return list, err
		}
	}
	return tok, nil
}

// ---------------- YAML ----------------

// decodeOrderedYAML 解析 YAML（JSON 是其子集）並保留映射鍵順序；鍵一律轉成字符串（如未加引號的 200）。
func decodeOrderedYAML(raw []byte) (any, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	if doc.Kind == 0 {
		return nil, nil
	}
	return yamlValue(&doc, 0)
}

// yamlValue 遞歸轉換 YAML 節點；depth 防止惡意的深層嵌套 / 別名炸彈。
func yamlValue(n *yaml.Node, depth int) (any, error) {
	if depth > 200 {
		return nil, fmt.Errorf("YAML 嵌套過深")
	}
	switch n.Kind {
	case yaml.DocumentNode:
		if len(n.Content) == 0 {
			return nil, nil
		}
		return yamlValue(n.Content[0], depth+1)
	case yaml.AliasNode:
		return yamlValue(n.Alias, depth+1)
	case yaml.MappingNode:
		m := newOmap()
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := n.Content[i]
			if k.Kind == yaml.AliasNode {
				k = k.Alias
			}
			v, err := yamlValue(n.Content[i+1], depth+1)
			if err != nil {
				return nil, err
			}
			m.set(k.Value, v)
		}
		return m, nil
	case yaml.SequenceNode:
		list := make([]any, 0, len(n.Content))
		for _, c := range n.Content {
			v, err := yamlValue(c, depth+1)
			if err != nil {
				return nil, err
			}
			list = append(list, v)
		}
		return list, nil
	case yaml.ScalarNode:
		var v any
		if err := n.Decode(&v); err != nil {
			return nil, err
		}
		return v, nil
	}
	return nil, nil
}
