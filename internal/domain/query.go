package domain

import (
	"bytes"
	"encoding/json"
)

// QueryDimension 用角色與屬性共同識別模型中的維度，同一區域可由多個角色引用。
type QueryDimension struct {
	Role string `json:"role,omitempty"`
	Attr string `json:"attr"`
}

// QueryFilter 只接受模型維度及條件樹已定義的運算符，值由連接器綁定。
type QueryFilter struct {
	QueryDimension
	Op     string `json:"op"`
	Values []any  `json:"values,omitempty"`
}

// QueryOrder 指定已投影維度的排序方向。
type QueryOrder struct {
	QueryDimension
	Desc bool `json:"desc,omitempty"`
}

// QueryRange 是按錨點業務日期解讀、包含首尾的時間範圍。
type QueryRange struct {
	Start string `json:"start"`
	End   string `json:"end"`
}

// QuerySpec 是 REST 與 MCP 共用的發布級查詢輸入。參數以規則編碼分隔命名空間。
type QuerySpec struct {
	DimensionValues []string                  `json:"dimension_values,omitempty"`
	Qualifiers      []string                  `json:"qualifiers,omitempty"`
	Model           string                    `json:"model,omitempty"`
	Metric          string                    `json:"metric"`
	Release         string                    `json:"release,omitempty"`
	Dimensions      []QueryDimension          `json:"dimensions,omitempty"`
	Filters         []QueryFilter             `json:"filters,omitempty"`
	TimeRange       *QueryRange               `json:"time_range,omitempty"`
	Order           []QueryOrder              `json:"order_by,omitempty"`
	Parameters      map[string]map[string]any `json:"parameters,omitempty"`
	Limit           int                       `json:"limit,omitempty"`
}

// UnmarshalJSON 讓 REST 和 MCP 保留數值參數的原始精度，並以相同規則拒絕未知的查詢欄位。
func (q *QuerySpec) UnmarshalJSON(raw []byte) error {
	type wireQuery QuerySpec
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	d.DisallowUnknownFields()
	return d.Decode((*wireQuery)(q))
}
