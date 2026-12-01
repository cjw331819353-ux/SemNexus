package connectors

import (
	"context"
	"database/sql"
	"net/url"
	"strings"
	"time"
)

// SQL 數據源使用分欄連線設定，或從 credential_ref 解析完整連接 URL：
//
//	mysql://user:pwd@host:3306/db           MySQL（亦接受 mysql+pymysql:// 等 SQLAlchemy 寫法）
//	starrocks://user:pwd@fe-host:9030/db    StarRocks（MySQL 協議，FE 查詢端口）
//	oracle://user:pwd@host:1521/SERVICE     Oracle（服務名，如 FREEPDB1 / ORCLPDB1）
//
// config（全部可選）：
//
//	schemas:        ["dw"]          讀取哪些 schema（Oracle 為 owner，自動轉大寫）；默認連接的默認庫 / 當前用戶
//	include:        ["dws_*"]       表名通配（忽略大小寫），默認全部
//	exclude:        ["tmp_*"]
//	include_views:  true
//	max_tables:     2000            防止一次同步過大
type sqlOptions struct {
	schemas      []string
	include      []string
	exclude      []string
	includeViews bool
	maxTables    int
}

// parseSQLOptions 從數據源 config 讀取過濾選項。
func parseSQLOptions(cfg map[string]any) sqlOptions {
	schemas := stringList(cfg["schemas"])
	if schema, ok := cfg["schema"].(string); ok {
		schemas = []string{schema}
	}
	return sqlOptions{
		schemas:      schemas,
		include:      stringList(cfg["include"]),
		exclude:      stringList(cfg["exclude"]),
		includeViews: boolOption(cfg["include_views"], true),
		maxTables:    intOption(cfg["max_tables"], 2000),
	}
}

// wanted 判斷表名是否通過 include / exclude 過濾。
func (o sqlOptions) wanted(name string) bool {
	include := o.include
	if len(include) == 0 {
		include = []string{"*"}
	}
	return anyMatch(include, name, true) && !anyMatch(o.exclude, name, true)
}

// tableInfo 是方言查詢返回的表 / 視圖。
type tableInfo struct {
	name    string
	kind    string // table | view
	comment string
}

// columnInfo 是方言查詢返回的列。
type columnInfo struct {
	table, name, dataType, comment string
	nullable, primaryKey           bool
	defaultValue                   *string
}

// dialect 封裝各數據庫的元數據查詢差異。
type dialect interface {
	name() string
	driver() string
	defaultSchema(ctx context.Context, db *sql.DB) (string, error)
	normalizeSchema(s string) string
	tables(ctx context.Context, db *sql.DB, schema string) ([]tableInfo, error)
	columns(ctx context.Context, db *sql.DB, schema string) ([]columnInfo, error)
	version(ctx context.Context, db *sql.DB) (string, error)
}

// SQLConnector 讀取 Oracle / MySQL / StarRocks 的元數據。
type SQLConnector struct {
	d    dialect
	dsn  string
	opts sqlOptions
}

// NewSQL 按連接 URL 的 scheme 選擇方言並構造連接器。
func NewSQL(rawURL string, cfg map[string]any) (*SQLConnector, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return nil, Errorf("連接 URL 無效，格式如 mysql://user:pwd@host:3306/db、oracle://user:pwd@host:1521/SERVICE")
	}
	return newSQLConnector(u, cfg)
}

// newSQLConnector 讓分欄設定與完整 URL 共用方言、驅動選項及元數據過濾。
func newSQLConnector(u *url.URL, cfg map[string]any) (*SQLConnector, error) {
	scheme, _, _ := strings.Cut(strings.ToLower(u.Scheme), "+") // 兼容 SQLAlchemy 的 dialect+driver 寫法
	var d dialect
	var dsn string
	var err error
	switch scheme {
	case "mysql":
		d = &mysqlDialect{flavor: "mysql"}
		dsn, err = mysqlDSN(u, 3306)
	case "starrocks":
		d = &mysqlDialect{flavor: "starrocks"}
		dsn, err = mysqlDSN(u, 9030)
	case "oracle":
		d = &oracleDialect{}
		dsn, err = oracleDSN(u)
	default:
		return nil, Errorf("不支持的數據庫類型：%s（SQL 數據源只支持 Oracle / MySQL / StarRocks）", u.Scheme)
	}
	if err != nil {
		return nil, err
	}
	return &SQLConnector{d: d, dsn: dsn, opts: parseSQLOptions(cfg)}, nil
}

// open 建立連接並驗證可達（最多 15 秒）。調用方負責 Close。
func (c *SQLConnector) open(ctx context.Context) (*sql.DB, error) {
	db, err := sql.Open(c.d.driver(), c.dsn)
	if err != nil {
		return nil, Errorf("無法創建連接：%v", err)
	}
	db.SetMaxOpenConns(2)
	db.SetConnMaxLifetime(time.Minute)
	pingCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := db.PingContext(pingCtx); err != nil {
		_ = db.Close()
		return nil, Errorf("連接失敗：%v", err)
	}
	return db, nil
}

// Test 驗證連通性，返回方言與服務端版本。
func (c *SQLConnector) Test(ctx context.Context) (map[string]any, error) {
	db, err := c.open(ctx)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	info := map[string]any{"dialect": c.d.name(), "server_version": nil}
	if v, err := c.d.version(ctx, db); err == nil && v != "" {
		info["server_version"] = v
	}
	return info, nil
}

// Introspect 讀取配置的 schema 中的表 / 視圖及其列、主鍵、註釋。
func (c *SQLConnector) Introspect(ctx context.Context) ([]DatasetSpec, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	db, err := c.open(ctx)
	if err != nil {
		return nil, err
	}
	defer db.Close()

	schemas := make([]string, 0, len(c.opts.schemas))
	for _, s := range c.opts.schemas {
		schemas = append(schemas, c.d.normalizeSchema(s))
	}
	if len(schemas) == 0 {
		def, err := c.d.defaultSchema(ctx, db)
		if err != nil {
			return nil, Errorf("讀取默認 schema 失敗：%v", err)
		}
		if def == "" {
			return nil, Errorf("連接 URL 未指定默認庫，請在 config.schemas 中列出要讀取的 schema")
		}
		schemas = []string{def}
	}

	var out []DatasetSpec
	for _, schema := range schemas {
		tables, err := c.d.tables(ctx, db, schema)
		if err != nil {
			return nil, Errorf("讀取表清單失敗（%s）：%v", schema, err)
		}
		cols, err := c.d.columns(ctx, db, schema)
		if err != nil {
			return nil, Errorf("讀取列信息失敗（%s）：%v", schema, err)
		}
		byTable := map[string][]columnInfo{}
		for _, col := range cols {
			byTable[col.table] = append(byTable[col.table], col)
		}
		var specs []DatasetSpec
		for _, t := range tables {
			if (t.kind == "view" && !c.opts.includeViews) || !c.opts.wanted(t.name) {
				continue
			}
			if len(out)+len(specs) >= c.opts.maxTables {
				return nil, Errorf("表數量超過 max_tables=%d，請收窄 include 或調大上限", c.opts.maxTables)
			}
			specs = append(specs, buildTableSpec(schema, t, byTable[t.name]))
		}
		sortSpecs(specs)
		out = append(out, specs...)
	}
	return out, nil
}

// buildTableSpec 把方言查詢結果組裝成數據集描述。
func buildTableSpec(schema string, t tableInfo, cols []columnInfo) DatasetSpec {
	fields := make([]FieldSpec, 0, len(cols))
	for i, col := range cols {
		props := map[string]any{}
		if col.primaryKey {
			props["primary_key"] = true
		}
		if col.defaultValue != nil {
			props["default"] = *col.defaultValue
		}
		ordinal := i
		dataType := col.dataType
		fields = append(fields, FieldSpec{
			Name: col.name, DataType: &dataType, Description: strPtr(col.comment), Location: "column",
			Required: !col.nullable, Ordinal: &ordinal, Props: props,
		})
	}
	s := schema
	return DatasetSpec{Name: t.name, Schema: &s, Kind: t.kind, Description: strPtr(t.comment),
		Fields: fields, Props: map[string]any{}}
}

// queryString 執行單列查詢並返回第一行的字符串（NULL 為空串）。
func queryString(ctx context.Context, db *sql.DB, q string, args ...any) (string, error) {
	var v sql.NullString
	if err := db.QueryRowContext(ctx, q, args...).Scan(&v); err != nil {
		return "", err
	}
	return v.String, nil
}
