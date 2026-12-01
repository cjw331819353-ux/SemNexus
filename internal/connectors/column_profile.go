package connectors

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// ColumnSample 只傳回有上限的欄位值與空值，讓應用依業務型別檢查值域及映射。
func (c *SQLConnector) ColumnSample(ctx context.Context, ds DatasetRef) ([]any, error) {
	if len(ds.Columns) != 1 {
		return nil, Errorf("需要一個欄位")
	}
	var out []any
	err := c.readProfile(ctx, func(ctx context.Context, tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, c.sample(ds, []string{c.quoted(ds.Columns[0])}))
		if err != nil {
			return err
		}
		defer rows.Close()
		out = nil // 重新取得快照時，先前交易已讀到的列不可混入本次樣本。
		for rows.Next() {
			var v any
			if err := rows.Scan(&v); err != nil {
				return err
			}
			switch x := v.(type) {
			case []byte:
				v = string(x)
			case time.Time:
				v = x.Format(time.RFC3339Nano)
			case int64:
				v = float64(x)
			case uint64:
				v = float64(x)
			}
			out = append(out, v)
		}
		return rows.Err()
	})
	return out, err
}

// ProfileJoin 表示在同一只讀資料源內的一次受目錄約束的鍵連接。
type ProfileJoin struct {
	Target      DatasetRef
	Left, Right []string
}

// HierarchyPath 在取樣子層鍵後依有向關係串接父表，用不同父層值計算真實函數依賴。
func (c *SQLConnector) HierarchyPath(ctx context.Context, from DatasetRef, parent string, steps []ProfileJoin) (int, int, error) {
	if len(steps) == 0 {
		from.Columns = append(from.Columns, parent)
		return c.ParentMultiplicity(ctx, from)
	}
	cols := []string{c.quoted(from.Columns[0]) + " AS child_key"}
	for i, k := range steps[0].Left {
		cols = append(cols, c.quoted(k)+fmt.Sprintf(" AS k%d", i))
	}
	body := "(" + c.sample(from, cols) + ") s0"
	for i, step := range steps {
		on := ""
		for j, key := range step.Right {
			if j > 0 {
				on += " AND "
			}
			left := fmt.Sprintf("s%d.%s", i, c.quoted(step.Left[j]))
			if i == 0 {
				left = fmt.Sprintf("s0.k%d", j)
			}
			on += fmt.Sprintf("%s=s%d.%s", left, i+1, c.quoted(key))
		}
		body += fmt.Sprintf(" LEFT JOIN %s s%d ON %s", c.tableName(step.Target), i+1, on)
	}
	q := fmt.Sprintf("SELECT count(*),coalesce(max(parents),0) FROM (SELECT s0.child_key,count(DISTINCT s%d.%s) AS parents FROM %s WHERE s0.child_key IS NOT NULL GROUP BY s0.child_key) observed", len(steps), c.quoted(parent), body)
	var n, max int
	err := c.readProfile(ctx, func(ctx context.Context, tx *sql.Tx) error { return tx.QueryRowContext(ctx, q).Scan(&n, &max) })
	return n, max, err
}

// ParentMultiplicity 在相同資料集量測每個子層值含有幾個不同父層值，重複交易行不會被誤算。
func (c *SQLConnector) ParentMultiplicity(ctx context.Context, ds DatasetRef) (int, int, error) {
	if len(ds.Columns) != 2 {
		return 0, 0, Errorf("需要子層與父層字段")
	}
	var keys, maximum int
	q := fmt.Sprintf("SELECT count(*),coalesce(max(parents),0) FROM (SELECT child_key,count(DISTINCT parent_key) AS parents FROM (%s) sampled WHERE child_key IS NOT NULL GROUP BY child_key) groups_seen", c.sample(ds, []string{c.quoted(ds.Columns[0]) + " AS child_key", c.quoted(ds.Columns[1]) + " AS parent_key"}))
	err := c.readProfile(ctx, func(ctx context.Context, tx *sql.Tx) error { return tx.QueryRowContext(ctx, q).Scan(&keys, &maximum) })
	return keys, maximum, err
}
