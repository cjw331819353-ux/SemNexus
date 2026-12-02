package domain

import (
	"slices"
	"testing"
)

// TestLogicalType 覆蓋 MySQL / StarRocks / Oracle / OpenAPI 的常見物理類型。
func TestLogicalType(t *testing.T) {
	cases := []struct{ dialect, physical, want, conf string }{
		{"mysql", "BIGINT", "integer", ConfidenceHigh},
		{"mysql", "BIGINT UNSIGNED", "integer", ConfidenceHigh},
		{"mysql", "INT(11)", "integer", ConfidenceHigh},
		{"mysql", "TINYINT(1)", "boolean", ConfidenceHigh},
		{"mysql", "TINYINT(4)", "integer", ConfidenceHigh},
		{"mysql", "DECIMAL(18,2)", "decimal", ConfidenceHigh},
		{"mysql", "DOUBLE", "decimal", ConfidenceHigh},
		{"mysql", "VARCHAR(16)", "string", ConfidenceHigh},
		{"mysql", "CHAR(7)", "string", ConfidenceHigh},
		{"mysql", "DATE", "date", ConfidenceHigh},
		{"mysql", "DATETIME", "datetime", ConfidenceHigh},
		{"mysql", "TIMESTAMP(3)", "datetime", ConfidenceHigh},
		{"mysql", "JSON", "string", ConfidenceHigh},
		{"starrocks", "LARGEINT", "integer", ConfidenceHigh},
		{"starrocks", "DECIMALV3(18,2)", "decimal", ConfidenceHigh},
		{"starrocks", "DATETIME", "datetime", ConfidenceHigh},
		{"starrocks", "VARCHAR(65533)", "string", ConfidenceHigh},
		{"oracle", "NUMBER(10)", "integer", ConfidenceHigh},
		{"oracle", "NUMBER(18,0)", "integer", ConfidenceHigh},
		{"oracle", "NUMBER(18,2)", "decimal", ConfidenceHigh},
		{"oracle", "NUMBER", "decimal", ConfidenceHigh},
		{"oracle", "INTEGER", "integer", ConfidenceHigh},
		{"oracle", "VARCHAR2(32)", "string", ConfidenceHigh},
		{"oracle", "DATE", "datetime", ConfidenceHigh},
		{"oracle", "TIMESTAMP(6) WITH TIME ZONE", "datetime", ConfidenceHigh},
		{"oracle", "CLOB", "string", ConfidenceHigh},
		{"openapi", "integer(int64)", "integer", ConfidenceHigh},
		{"openapi", "number(double)", "decimal", ConfidenceHigh},
		{"openapi", "string(date)", "date", ConfidenceHigh},
		{"openapi", "string(date-time)", "datetime", ConfidenceHigh},
		{"openapi", "boolean", "boolean", ConfidenceHigh},
		{"openapi", "array", "string", ConfidenceLow},
		{"mysql", "GEOMETRY", "string", ConfidenceLow},
		{"mysql", "", "string", ConfidenceLow},
	}
	for _, c := range cases {
		got := LogicalTypeFor(c.dialect, c.physical)
		if got.DataType != c.want || got.Confidence != c.conf {
			t.Errorf("%s %q = %+v，期望 %s/%s", c.dialect, c.physical, got, c.want, c.conf)
		}
	}
}

// TestTableStem 驗證數倉分層前綴與後綴的剝除。
func TestTableStem(t *testing.T) {
	for in, want := range map[string]string{
		"dw.dim_customer": "customer", "v_order_detail": "order", "dwd_order": "order",
		"inventory": "inventory", "dim_date": "date", "DW.FACT_SALES_DI": "sales", "v_": "v_",
	} {
		if got := TableStem(in); got != want {
			t.Errorf("TableStem(%q) = %q，期望 %q", in, got, want)
		}
	}
}

// TestKeyCandidates 覆蓋主鍵約束、複合主鍵與無約束時的命名候選。
func TestKeyCandidates(t *testing.T) {
	got := KeyCandidates("dim_region", []ColumnMeta{{Name: "id", PrimaryKey: true}, {Name: "province"}})
	if len(got) != 1 || !slices.Equal(got[0].Columns, []string{"id"}) || got[0].Source != SourceMetadata {
		t.Fatalf("主鍵約束：%+v", got)
	}
	got = KeyCandidates("t", []ColumnMeta{{Name: "a", PrimaryKey: true}, {Name: "b", PrimaryKey: true}})
	if len(got) != 1 || !slices.Equal(got[0].Columns, []string{"a", "b"}) {
		t.Fatalf("複合主鍵：%+v", got)
	}
	// 視圖沒有約束：v_order_detail 的詞根是 order，order_id 為候選；buyer_id 不是。
	got = KeyCandidates("v_order_detail", []ColumnMeta{{Name: "order_id"}, {Name: "buyer_id"}, {Name: "pay_amt"}})
	if len(got) != 1 || got[0].Columns[0] != "order_id" || got[0].Source != SourceHeuristic || got[0].Confidence != ConfidenceMedium {
		t.Fatalf("命名候選：%+v", got)
	}
	got = KeyCandidates("dim_customer", []ColumnMeta{{Name: "customer_key"}, {Name: "ID"}})
	if len(got) != 2 || got[0].Columns[0] != "ID" || got[1].Columns[0] != "customer_key" {
		t.Fatalf("候選排序：%+v", got)
	}
	if got := KeyCandidates("x", []ColumnMeta{{Name: "name"}}); len(got) != 0 {
		t.Fatalf("無候選：%+v", got)
	}
}

// TestTimeCandidates 驗證唯一業務時間給高信心、多個按命名排序、審計欄位低信心。
func TestTimeCandidates(t *testing.T) {
	got := TimeCandidates("mysql", []ColumnMeta{{Name: "pay_time", Physical: "DATETIME"}, {Name: "pay_amt", Physical: "DECIMAL(18,2)"}})
	if len(got) != 1 || got[0].Confidence != ConfidenceHigh {
		t.Fatalf("唯一時間：%+v", got)
	}
	got = TimeCandidates("mysql", []ColumnMeta{{Name: "created_at", Physical: "DATETIME"}, {Name: "order_time", Physical: "DATETIME"},
		{Name: "pay_time", Physical: "DATETIME"}, {Name: "ship_date", Physical: "DATE"}})
	names := []string{}
	for _, c := range got {
		names = append(names, c.Columns[0])
	}
	if !slices.Equal(names, []string{"pay_time", "order_time", "ship_date", "created_at"}) {
		t.Fatalf("排序：%v", names)
	}
	if got[0].Confidence != ConfidenceMedium || got[3].Confidence != ConfidenceLow {
		t.Fatalf("信心：%+v", got)
	}
	// Oracle DATE 也是時間候選。
	if got := TimeCandidates("oracle", []ColumnMeta{{Name: "BIZ_DATE", Physical: "DATE"}}); len(got) != 1 {
		t.Fatalf("Oracle DATE：%+v", got)
	}
}

// TestGuessEntityShape 覆蓋主數據、交易、快照三種形態。
func TestGuessEntityShape(t *testing.T) {
	cases := []struct {
		table string
		cols  []ColumnMeta
		kind  string
	}{
		{"dim_customer", []ColumnMeta{{Name: "id", Physical: "BIGINT"}, {Name: "level", Physical: "VARCHAR(8)"}, {Name: "created_at", Physical: "DATETIME"}}, "master"},
		{"v_order_detail", []ColumnMeta{{Name: "order_id", Physical: "BIGINT"}, {Name: "buyer_id", Physical: "BIGINT"}, {Name: "pay_amt", Physical: "DECIMAL(18,2)"}, {Name: "pay_time", Physical: "DATETIME"}}, "transaction"},
		{"inventory", []ColumnMeta{{Name: "id", Physical: "BIGINT"}, {Name: "stock_day", Physical: "DATE"}, {Name: "qty", Physical: "INT"}}, "snapshot"},
		{"login_log", []ColumnMeta{{Name: "user_id", Physical: "BIGINT"}, {Name: "login_time", Physical: "DATETIME"}}, "event"},
	}
	for _, c := range cases {
		if got := GuessEntityShape("mysql", c.table, c.cols, []string{c.cols[0].Name}); got.EntityKind != c.kind {
			t.Errorf("%s = %+v，期望 %s", c.table, got, c.kind)
		}
	}
}

// TestRelationCandidates 以演示庫的訂單、買家、區域、門店驗證命名匹配與類型限制。
func TestRelationCandidates(t *testing.T) {
	order := EntityMeta{ID: 1, Code: "order", Table: "v_order_detail", Key: []string{"order_id"}, Columns: []ColumnMeta{
		{Name: "order_id", Physical: "BIGINT"}, {Name: "buyer_id", Physical: "BIGINT"}, {Name: "region_id", Physical: "BIGINT"},
		{Name: "store_id", Physical: "BIGINT"}, {Name: "order_status", Physical: "VARCHAR(16)"}, {Name: "pay_amt", Physical: "DECIMAL(18,2)"},
		{Name: "seller_no", Physical: "VARCHAR(8)", Comment: "店鋪編號"}}}
	buyer := EntityMeta{ID: 2, Code: "buyer", Name: "買家", Table: "dim_customer", Key: []string{"id"}, Columns: []ColumnMeta{{Name: "id", Physical: "BIGINT"}}}
	region := EntityMeta{ID: 3, Code: "region", Table: "dim_region", Key: []string{"id"}, Columns: []ColumnMeta{{Name: "id", Physical: "BIGINT"}}}
	store := EntityMeta{ID: 4, Code: "ecommerce.store", Name: "店鋪", Table: "dim_store", Key: []string{"id"}, Columns: []ColumnMeta{{Name: "id", Physical: "VARCHAR(8)"}}}
	got := RelationCandidates("mysql", order, []EntityMeta{order, buyer, region, store})
	pairs := map[string]int64{}
	for _, c := range got {
		pairs[c.FromColumn] = c.ToEntity
	}
	// store_id 是 BIGINT、店鋪主鍵是 VARCHAR，類型不符被排除；seller_no 依註解匹配店鋪，類型相同。
	want := map[string]int64{"buyer_id": 2, "region_id": 3, "seller_no": 4}
	if len(pairs) != len(want) {
		t.Fatalf("候選：%+v", got)
	}
	for col, to := range want {
		if pairs[col] != to {
			t.Errorf("%s → %d，期望 %d", col, pairs[col], to)
		}
	}
	if got[len(got)-1].FromColumn != "seller_no" || got[0].Name != "buyer" {
		t.Errorf("排序或命名：%+v", got)
	}
	// 客戶表詞根 customer：customer_id 依表詞根匹配到買家。
	got = RelationCandidates("mysql", EntityMeta{ID: 9, Code: "ticket", Table: "t", Columns: []ColumnMeta{{Name: "customer_id", Physical: "BIGINT"}}}, []EntityMeta{buyer})
	if len(got) != 1 || got[0].ToEntity != 2 {
		t.Fatalf("表詞根：%+v", got)
	}
}

// TestRelationNameAndValueCode 驗證關係名與維度值編碼的安全化。
func TestRelationNameAndValueCode(t *testing.T) {
	for in, want := range map[string]string{"buyer_id": "buyer", "Region_Key": "region", "seller": "seller", "2nd_id": "rel_2nd"} {
		if got := RelationName(in); got != want {
			t.Errorf("RelationName(%q) = %q，期望 %q", in, got, want)
		}
	}
	for _, c := range []struct {
		raw  string
		n    int
		want string
	}{{"PAID", 1, "paid"}, {"VIP 3", 2, "vip_3"}, {"已付款", 3, "v3"}, {"2026", 4, "v2026"}} {
		if got := ValueCode(c.raw, c.n); got != c.want {
			t.Errorf("ValueCode(%q) = %q，期望 %q", c.raw, got, c.want)
		}
	}
}
