// Package connectors 讀取物理數據源的元數據：Oracle、MySQL、StarRocks 的表 / 視圖 / 列，
// 以及 OpenAPI 3 文檔中的接口、參數與響應字段。連接器只讀元數據、不寫平台數據庫；
// 落庫與差異比對由 app 層完成。
package connectors

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

// FieldSpec 是一個字段（表的列、或 API 的參數 / 響應字段）。
type FieldSpec struct {
	Name        string
	DataType    *string
	Description *string
	Location    string // column | query | path | header | cookie | body | response
	JSONPath    *string
	Required    bool
	Ordinal     *int
	Props       map[string]any
}

// DatasetSpec 是一個數據集：表、視圖或 API 接口（operation）。
type DatasetSpec struct {
	Name        string  // 表名 / operationId
	Schema      *string // SQL 的 schema（MySQL / StarRocks 為庫名，Oracle 為 owner）；API 為空
	Kind        string  // table | view | api
	Description *string
	Fields      []FieldSpec
	Props       map[string]any
}

// Key 返回數據集在數據源內的唯一鍵（schema + 名稱）。
func (d DatasetSpec) Key() string {
	if d.Schema == nil {
		return "\x00" + d.Name
	}
	return *d.Schema + "\x00" + d.Name
}

// Connector 是數據源連接器。
type Connector interface {
	// Test 驗證連通性並返回服務端信息。
	Test(ctx context.Context) (map[string]any, error)
	// Introspect 讀取（按配置過濾後的）全部數據集及字段。
	Introspect(ctx context.Context) ([]DatasetSpec, error)
}

// Error 是連接 / 解析失敗。Message 可能包含驅動原始信息，返回給調用方前必須經過 Redact。
type Error struct{ Message string }

// Error 實現 error 接口。
func (e *Error) Error() string { return e.Message }

// Errorf 構造連接器錯誤。
func Errorf(format string, args ...any) *Error { return &Error{Message: fmt.Sprintf(format, args...)} }

// strPtr 返回非空字符串的指針，空串返回 nil（數據庫中空註釋視為沒有註釋）。
func strPtr(s string) *string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return &s
}

// stringList 讀取配置中的字符串數組；類型不符的元素忽略。
func stringList(v any) []string {
	items, _ := v.([]any)
	out := make([]string, 0, len(items))
	for _, it := range items {
		if s, ok := it.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}

// intOption 讀取配置中的正整數（JSON 數字為 float64）。
func intOption(v any, def int) int {
	switch n := v.(type) {
	case float64:
		if n > 0 {
			return int(n)
		}
	case int:
		if n > 0 {
			return n
		}
	}
	return def
}

// boolOption 讀取配置中的布爾值。
func boolOption(v any, def bool) bool {
	if b, ok := v.(bool); ok {
		return b
	}
	return def
}

// sortSpecs 按名稱排序，保證同步結果與數據集 id 順序穩定。
func sortSpecs(specs []DatasetSpec) {
	slices.SortStableFunc(specs, func(a, b DatasetSpec) int { return strings.Compare(a.Name, b.Name) })
}
