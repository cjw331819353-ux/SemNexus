package connectors

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	go_ora "github.com/sijms/go-ora/v2"
)

// oracleDialect 通過 ALL_* 數據字典讀取元數據（只需目標 schema 的 SELECT 權限，不需要 DBA 視圖）。
// Oracle 未加引號的標識符存為大寫，因此 config.schemas 會轉成大寫；字段名保持數據字典中的寫法。
type oracleDialect struct{}

func (d *oracleDialect) name() string   { return "oracle" }
func (d *oracleDialect) driver() string { return "oracle" }

// normalizeSchema Oracle owner 默認大寫。
func (d *oracleDialect) normalizeSchema(s string) string { return strings.ToUpper(s) }

// defaultSchema 當前登錄用戶即默認 schema。
func (d *oracleDialect) defaultSchema(ctx context.Context, db *sql.DB) (string, error) {
	return queryString(ctx, db, "SELECT USER FROM DUAL")
}

// version 讀取數據庫版本（VERSION_FULL 需 18c+，失敗時退回 VERSION）。
func (d *oracleDialect) version(ctx context.Context, db *sql.DB) (string, error) {
	if v, err := queryString(ctx, db, "SELECT VERSION_FULL FROM PRODUCT_COMPONENT_VERSION WHERE ROWNUM = 1"); err == nil {
		return v, nil
	}
	return queryString(ctx, db, "SELECT VERSION FROM PRODUCT_COMPONENT_VERSION WHERE ROWNUM = 1")
}

// tables 讀取表與視圖；回收站、嵌套表、二級對象與 IOT 溢出段跳過。
func (d *oracleDialect) tables(ctx context.Context, db *sql.DB, schema string) ([]tableInfo, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT t.TABLE_NAME, 'table', c.COMMENTS
		  FROM ALL_TABLES t
		  LEFT JOIN ALL_TAB_COMMENTS c ON c.OWNER = t.OWNER AND c.TABLE_NAME = t.TABLE_NAME
		 WHERE t.OWNER = :1 AND t.DROPPED = 'NO' AND t.NESTED = 'NO' AND t.SECONDARY = 'N' AND t.IOT_NAME IS NULL
		UNION ALL
		SELECT v.VIEW_NAME, 'view', c.COMMENTS
		  FROM ALL_VIEWS v
		  LEFT JOIN ALL_TAB_COMMENTS c ON c.OWNER = v.OWNER AND c.TABLE_NAME = v.VIEW_NAME
		 WHERE v.OWNER = :2`, schema, schema)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []tableInfo
	for rows.Next() {
		var t tableInfo
		var comment sql.NullString
		if err := rows.Scan(&t.name, &t.kind, &comment); err != nil {
			return nil, err
		}
		t.comment = comment.String
		out = append(out, t)
	}
	return out, rows.Err()
}

// columns 讀取列、註釋與主鍵（主鍵單獨查詢後合併）。
func (d *oracleDialect) columns(ctx context.Context, db *sql.DB, schema string) ([]columnInfo, error) {
	pk := map[string]bool{}
	pkRows, err := db.QueryContext(ctx, `
		SELECT cc.TABLE_NAME, cc.COLUMN_NAME
		  FROM ALL_CONSTRAINTS k
		  JOIN ALL_CONS_COLUMNS cc ON cc.OWNER = k.OWNER AND cc.CONSTRAINT_NAME = k.CONSTRAINT_NAME
		 WHERE k.OWNER = :1 AND k.CONSTRAINT_TYPE = 'P'`, schema)
	if err != nil {
		return nil, err
	}
	for pkRows.Next() {
		var table, col string
		if err := pkRows.Scan(&table, &col); err != nil {
			pkRows.Close()
			return nil, err
		}
		pk[table+"\x00"+col] = true
	}
	pkRows.Close()

	rows, err := db.QueryContext(ctx, `
		SELECT c.TABLE_NAME, c.COLUMN_NAME, c.DATA_TYPE, c.DATA_LENGTH, c.DATA_PRECISION, c.DATA_SCALE,
		       c.CHAR_LENGTH, c.NULLABLE, cc.COMMENTS
		  FROM ALL_TAB_COLUMNS c
		  LEFT JOIN ALL_COL_COMMENTS cc
		    ON cc.OWNER = c.OWNER AND cc.TABLE_NAME = c.TABLE_NAME AND cc.COLUMN_NAME = c.COLUMN_NAME
		 WHERE c.OWNER = :1
		 ORDER BY c.TABLE_NAME, c.COLUMN_ID`, schema)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []columnInfo
	for rows.Next() {
		var c columnInfo
		var dataType, nullable, comment sql.NullString
		var length, precision, scale, charLen sql.NullInt64
		if err := rows.Scan(&c.table, &c.name, &dataType, &length, &precision, &scale, &charLen, &nullable, &comment); err != nil {
			return nil, err
		}
		c.dataType = oracleType(dataType.String, length, precision, scale, charLen)
		c.nullable = nullable.String != "N"
		c.comment = comment.String
		c.primaryKey = pk[c.table+"\x00"+c.name]
		out = append(out, c)
	}
	return out, rows.Err()
}

// oracleType 組裝帶長度 / 精度的類型名，如 VARCHAR2(16)、NUMBER(18,2)。
func oracleType(dt string, length, precision, scale, charLen sql.NullInt64) string {
	switch dt {
	case "VARCHAR2", "NVARCHAR2", "CHAR", "NCHAR":
		if charLen.Valid && charLen.Int64 > 0 {
			return fmt.Sprintf("%s(%d)", dt, charLen.Int64)
		}
	case "RAW":
		if length.Valid {
			return fmt.Sprintf("RAW(%d)", length.Int64)
		}
	case "NUMBER":
		switch {
		case precision.Valid && scale.Valid && scale.Int64 != 0:
			return fmt.Sprintf("NUMBER(%d,%d)", precision.Int64, scale.Int64)
		case precision.Valid:
			return fmt.Sprintf("NUMBER(%d)", precision.Int64)
		case scale.Valid && scale.Int64 == 0:
			return "INTEGER"
		}
	case "FLOAT":
		if precision.Valid {
			return fmt.Sprintf("FLOAT(%d)", precision.Int64)
		}
	}
	return dt
}

// oracleDSN 把 oracle://user:pwd@host:1521/SERVICE 轉成 go-ora 連接串；查詢參數作為 go-ora 選項透傳。
func oracleDSN(u *url.URL) (string, error) {
	service := strings.Trim(u.Path, "/")
	if service == "" {
		return "", Errorf("Oracle 連接 URL 需要服務名，如 oracle://user:pwd@host:1521/FREEPDB1")
	}
	port := 1521
	if p := u.Port(); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil {
			return "", Errorf("Oracle 端口無效：%s", p)
		}
		port = n
	}
	pwd, _ := u.User.Password()
	opts := map[string]string{"TIMEOUT": "15"}
	for k, v := range u.Query() {
		opts[strings.ToUpper(k)] = v[0]
	}
	return go_ora.BuildUrl(u.Hostname(), port, service, u.User.Username(), pwd, opts), nil
}
