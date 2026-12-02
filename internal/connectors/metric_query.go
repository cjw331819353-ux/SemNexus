package connectors

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cjw331819353-ux/SemNexus/internal/domain"
)

// MetricSQL 保存編譯器生成的 SELECT 和原生參數。Guards 在同一唯讀交易檢查實際關聯鍵。
type MetricSQL struct {
	Statement    string
	Args         []any
	Guards       []string
	GroupTypes   []string
	NumericValue bool
}

// ErrMetricFanout 代表實際來源資料已違反此次查詢使用的基數。
var ErrMetricFanout = errors.New("關係目標鍵不唯一，查詢會重複聚合")

// ErrMetricDivision 在所有方言一致執行已發布的 error 除零政策。
var ErrMetricDivision = errors.New("依指標的除零策略，本次計算遇到零分母")

// MetricDialect 返回現有連接器選定的編譯方言。
func (c *SQLConnector) MetricDialect() string { return c.d.name() }

// QuoteIdentifier 引用一個來源目錄識別字，呼叫者分別處理 schema、表名和欄位。
func (c *SQLConnector) QuoteIdentifier(s string) string { return c.quoted(s) }

// ExecuteMetric 在同一限時唯讀快照上檢查鍵並執行聚合，讀取隱藏的除零旗標與一筆額外的截斷標記。
func (c *SQLConnector) ExecuteMetric(ctx context.Context, plan MetricSQL, limit int) ([][]any, bool, error) {
	var result [][]any
	err := c.readProfile(ctx, func(ctx context.Context, tx *sql.Tx) error {
		result = [][]any{}
		for _, guard := range plan.Guards {
			var marker int
			err := tx.QueryRowContext(ctx, guard).Scan(&marker)
			if err == nil {
				return ErrMetricFanout
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		rows, err := tx.QueryContext(ctx, plan.Statement, plan.Args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		cols, err := rows.Columns()
		if err != nil {
			return err
		}
		for rows.Next() {
			vals := make([]any, len(cols))
			dest := make([]any, len(cols))
			for i := range vals {
				dest[i] = &vals[i]
			}
			if err := rows.Scan(dest...); err != nil {
				return err
			}
			if fmt.Sprint(cellValue(vals[len(cols)-1])) == "1" {
				return ErrMetricDivision
			}
			vals = vals[:len(cols)-1]
			for i, v := range vals {
				value := cellValue(v)
				numeric := plan.NumericValue
				if i < len(plan.GroupTypes) {
					typ := plan.GroupTypes[i]
					numeric = slices.Contains(domain.NumericDataTypes, typ)
					if typ == "boolean" && value != nil {
						switch fmt.Sprint(value) {
						case "1", "true":
							value = true
						case "0", "false":
							value = false
						}
					}
				}
				if numeric && value != nil {
					value = decimalCell(value)
				}
				vals[i] = value
			}
			result = append(result, vals)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, false, err
	}
	if len(result) > limit {
		return result[:limit], true, nil
	}
	return result, false, nil
}

// decimalCell 將 SQL 數值統一為 JSON 十進位數字，補上 Oracle 對小於一的數值省略的前導零。
func decimalCell(v any) any {
	s := strings.TrimPrefix(fmt.Sprint(v), "+")
	if strings.HasPrefix(s, ".") {
		s = "0" + s
	} else if strings.HasPrefix(s, "-.") {
		s = "-0" + s[1:]
	}
	if len(s) > 0 && (s[0] == '-' || s[0] >= '0' && s[0] <= '9') && json.Valid([]byte(s)) {
		return json.Number(s)
	}
	return v
}

// cellValue 統一驅動回傳的日期與文字。日期分組使用 ISO 格式，金額由呼叫者保留數字精度。
func cellValue(v any) any {
	switch x := v.(type) {
	case []byte:
		return string(x)
	case time.Time:
		if x.Hour() == 0 && x.Minute() == 0 && x.Second() == 0 && x.Nanosecond() == 0 {
			return x.Format(time.DateOnly)
		}
		return x.Format(time.RFC3339Nano)
	default:
		return v
	}
}

// BoundMetricSQL 將編譯器內部的參數槽依最終 SQL 順序換成驅動參數；同一子式可安全重複引用。
func (c *SQLConnector) BoundMetricSQL(stmt string, values []any) (MetricSQL, error) {
	var out strings.Builder
	args := []any{}
	parts := strings.Split(stmt, "\x00")
	for i, p := range parts {
		if i%2 == 0 {
			out.WriteString(p)
			continue
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || n >= len(values) {
			return MetricSQL{}, fmt.Errorf("無效的 SQL 參數位置")
		}
		args = append(args, values[n])
		if c.d.name() == "oracle" {
			fmt.Fprintf(&out, ":%d", len(args))
		} else {
			out.WriteByte('?')
		}
	}
	return MetricSQL{Statement: out.String(), Args: args}, nil
}
