package connectors

import (
	"context"
	"database/sql"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
)

// mysqlDialect 同時服務 MySQL 與 StarRocks：兩者都通過 MySQL 協議提供 information_schema。
// 差異：StarRocks 用 current_version() 報版本；表類型多了 MATERIALIZED VIEW 等（按視圖處理）。
type mysqlDialect struct{ flavor string }

func (d *mysqlDialect) name() string   { return d.flavor }
func (d *mysqlDialect) driver() string { return "mysql" }

// normalizeSchema MySQL / StarRocks 的庫名大小寫敏感與否取決於服務端，原樣使用。
func (d *mysqlDialect) normalizeSchema(s string) string { return s }

// defaultSchema 連接 URL 路徑中的默認庫。
func (d *mysqlDialect) defaultSchema(ctx context.Context, db *sql.DB) (string, error) {
	return queryString(ctx, db, "SELECT DATABASE()")
}

// version 返回服務端版本；StarRocks 的 VERSION() 只是兼容號，改用 current_version()。
func (d *mysqlDialect) version(ctx context.Context, db *sql.DB) (string, error) {
	if d.flavor == "starrocks" {
		if v, err := queryString(ctx, db, "SELECT current_version()"); err == nil {
			return v, nil
		}
	}
	return queryString(ctx, db, "SELECT VERSION()")
}

// tables 讀取庫中的表與視圖；系統視圖跳過。
func (d *mysqlDialect) tables(ctx context.Context, db *sql.DB, schema string) ([]tableInfo, error) {
	rows, err := db.QueryContext(ctx,
		`SELECT TABLE_NAME, TABLE_TYPE, TABLE_COMMENT FROM information_schema.TABLES WHERE TABLE_SCHEMA = ?`, schema)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []tableInfo
	for rows.Next() {
		var name, typ string
		var comment sql.NullString
		if err := rows.Scan(&name, &typ, &comment); err != nil {
			return nil, err
		}
		t := tableInfo{name: name, comment: comment.String}
		switch upper := strings.ToUpper(typ); {
		case upper == "BASE TABLE":
			t.kind = "table"
		case strings.Contains(upper, "SYSTEM"):
			continue
		case strings.Contains(upper, "VIEW"): // VIEW / MATERIALIZED VIEW
			t.kind = "view"
			if strings.EqualFold(t.comment, "VIEW") { // MySQL 給視圖的佔位註釋
				t.comment = ""
			}
		default:
			continue
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// columns 讀取庫中全部列（按表、列序排序），COLUMN_KEY=PRI 視為主鍵。
func (d *mysqlDialect) columns(ctx context.Context, db *sql.DB, schema string) ([]columnInfo, error) {
	rows, err := db.QueryContext(ctx, `SELECT TABLE_NAME, COLUMN_NAME, COLUMN_TYPE, IS_NULLABLE, COLUMN_DEFAULT,
		COLUMN_COMMENT, COLUMN_KEY FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = ?
		ORDER BY TABLE_NAME, ORDINAL_POSITION`, schema)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []columnInfo
	for rows.Next() {
		var c columnInfo
		var typ, nullable, comment, key, def sql.NullString
		if err := rows.Scan(&c.table, &c.name, &typ, &nullable, &def, &comment, &key); err != nil {
			return nil, err
		}
		c.dataType = strings.ToUpper(typ.String)
		c.nullable = !strings.EqualFold(nullable.String, "NO")
		c.comment = comment.String
		c.primaryKey = strings.EqualFold(key.String, "PRI")
		if def.Valid {
			c.defaultValue = &def.String
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// mysqlDSN 把 mysql:// / starrocks:// URL 轉成 go-sql-driver 的 DSN。
// 查詢參數原樣透傳（如 tls=true）；默認連接超時 10 秒、讀超時 60 秒。
func mysqlDSN(u *url.URL, defaultPort int) (string, error) {
	cfg := mysql.NewConfig()
	cfg.User = u.User.Username()
	cfg.Passwd, _ = u.User.Password()
	cfg.Net = "tcp"
	host, port := u.Hostname(), u.Port()
	if port == "" {
		port = strconv.Itoa(defaultPort)
	}
	cfg.Addr = net.JoinHostPort(host, port)
	cfg.DBName = strings.TrimPrefix(u.Path, "/")
	cfg.Timeout = 10 * time.Second
	cfg.ReadTimeout = 60 * time.Second
	cfg.InterpolateParams = true // 客戶端插值：StarRocks 對服務端預處理語句支持有限
	cfg.Params = map[string]string{}
	for k, v := range u.Query() {
		if k == "tls" {
			cfg.TLSConfig = v[0]
			continue
		}
		cfg.Params[k] = v[0]
	}
	return cfg.FormatDSN(), nil
}
