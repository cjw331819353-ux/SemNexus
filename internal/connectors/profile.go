package connectors

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/sijms/go-ora/v2/network"
)

// ProfileLimit 限制每側納入統計的來源列數；目標關聯使用完整鍵查找以免漏算孤立鍵。
const ProfileLimit = 1000

// DatasetRef 只接受已同步目錄中的表與欄位名稱。複合鍵依 join_keys 宣告順序配對。
type DatasetRef struct {
	Schema, Table string
	Columns       []string
}

// KeyProfile 記錄抽樣行數、含空鍵及無匹配鍵的行數，以及單列的最大匹配數。
type KeyProfile struct {
	Rows       int64   `json:"rows"`
	Nulls      int64   `json:"null_keys"`
	Orphans    int64   `json:"orphan_keys"`
	MaxMatches int64   `json:"max_matches"`
	NullRate   float64 `json:"null_rate"`
	OrphanRate float64 `json:"orphan_rate"`
}

// quoted 以來源資料庫引用規則逐一包住識別字，保留目錄中合法的空格與引號。
func (c *SQLConnector) quoted(name string) string {
	q := "`"
	if c.d.name() == "oracle" {
		q = "\""
	}
	return q + strings.ReplaceAll(name, q, q+q) + q
}

// tableName 分別引用 schema 與表名，防止點號改變目錄層級。
func (c *SQLConnector) tableName(ds DatasetRef) string {
	if ds.Schema == "" {
		return c.quoted(ds.Table)
	}
	return c.quoted(ds.Schema) + "." + c.quoted(ds.Table)
}

// sample 依方言限制從來源資料集讀取的列數。
func (c *SQLConnector) sample(ds DatasetRef, cols []string) string {
	q := "SELECT " + strings.Join(cols, ",") + " FROM " + c.tableName(ds)
	if c.d.name() == "oracle" {
		return fmt.Sprintf("%s FETCH FIRST %d ROWS ONLY", q, ProfileLimit)
	}
	return fmt.Sprintf("%s LIMIT %d", q, ProfileLimit)
}

// readProfile 在限時的唯讀交易內完成所有統計，保持同一次查證的數據視圖。
func (c *SQLConnector) readProfile(ctx context.Context, fn func(context.Context, *sql.Tx) error) error {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	db, err := c.open(ctx)
	if err != nil {
		return err
	}
	defer db.Close()
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	flavor := c.d.name()
	// StarRocks 的 START TRANSACTION 不接受 READ ONLY 修飾，唯讀模式須設定在同一連線。
	if flavor == "starrocks" {
		if _, err := conn.ExecContext(ctx, "SET transaction_read_only = true"); err != nil {
			return err
		}
	}
	err = profileTransaction(ctx, conn, flavor, fn)
	var oracleErr *network.OracleError
	if flavor != "oracle" || !errors.As(err, &oracleErr) || oracleErr.ErrCode != 1466 {
		return err
	}
	// 新建或變更表後，Oracle 可能暫時無法以舊 SCN 讀取定義。只對 ORA-01466 重建一次唯讀快照。
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return profileTransaction(ctx, conn, flavor, fn)
	}
}

// profileTransaction 把一次完整抽樣限制在同一個唯讀交易內，釋放快照後才允許重查。
func profileTransaction(ctx context.Context, conn *sql.Conn, flavor string, fn func(context.Context, *sql.Tx) error) error {
	tx, err := conn.BeginTx(ctx, &sql.TxOptions{ReadOnly: flavor == "mysql"})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// go-ora 不接受 ReadOnly 旗標，Oracle 以交易第一條語句宣告唯讀快照。
	if flavor == "oracle" {
		if _, err := tx.ExecContext(ctx, "SET TRANSACTION READ ONLY"); err != nil {
			return err
		}
	}
	return fn(ctx, tx)
}

// keyProfile 以樣本中每個來源鍵的實際目標行數計算扇出與孤立；任一鍵成分為空時另行計數。
func (c *SQLConnector) keyProfile(ctx context.Context, tx *sql.Tx, from, to DatasetRef) (KeyProfile, error) {
	var p KeyProfile
	cols, joins, nulls := []string{}, []string{}, []string{}
	for i, n := range from.Columns {
		name := fmt.Sprintf("k%d", i)
		cols = append(cols, c.quoted(n)+" AS "+name)
		joins = append(joins, "t."+c.quoted(to.Columns[i])+"=s."+name)
		nulls = append(nulls, "s."+name+" IS NULL")
	}
	sample := c.sample(from, cols)
	q := "SELECT count(*),coalesce(sum(missing),0),coalesce(sum(CASE WHEN missing=0 AND matches=0 THEN 1 ELSE 0 END),0),coalesce(max(matches),0) FROM (SELECT CASE WHEN " + strings.Join(nulls, " OR ") + " THEN 1 ELSE 0 END AS missing,(SELECT count(*) FROM " + c.tableName(to) + " t WHERE " + strings.Join(joins, " AND ") + ") AS matches FROM (" + sample + ") s) observed"
	err := tx.QueryRowContext(ctx, q).Scan(&p.Rows, &p.Nulls, &p.Orphans, &p.MaxMatches)
	if p.Rows > 0 {
		p.NullRate = float64(p.Nulls) / float64(p.Rows)
		p.OrphanRate = float64(p.Orphans) / float64(p.Rows)
	}
	return p, err
}

// ProfileRelation 使用相同快照分別量測正向與反向最大基數，可核對四種宣告與複合鍵。
func (c *SQLConnector) ProfileRelation(ctx context.Context, from, to DatasetRef) (KeyProfile, KeyProfile, error) {
	var f, r KeyProfile
	if len(from.Columns) == 0 || len(from.Columns) != len(to.Columns) {
		return f, r, Errorf("需要成對的關聯鍵")
	}
	err := c.readProfile(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var err error
		f, err = c.keyProfile(ctx, tx, from, to)
		if err != nil {
			return err
		}
		r, err = c.keyProfile(ctx, tx, to, from)
		return err
	})
	return f, r, err
}
