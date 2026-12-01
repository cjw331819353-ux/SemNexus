package config

import "testing"

// TestParseAPIKeys 驗證 API Key 配置的解析與默認值（與 Python 版一致）。
func TestParseAPIKeys(t *testing.T) {
	keys := ParseAPIKeys(" k1:admin:alice , k2:writer ,k3,, ")
	if keys["k1"] != (KeyInfo{Role: "admin", Name: "alice"}) {
		t.Errorf("k1: %+v", keys["k1"])
	}
	if keys["k2"] != (KeyInfo{Role: "writer", Name: "key-k2"}) {
		t.Errorf("k2: %+v", keys["k2"])
	}
	if keys["k3"] != (KeyInfo{Role: "reader", Name: "key-k3"}) {
		t.Errorf("k3: %+v", keys["k3"])
	}
	if len(keys) != 3 {
		t.Errorf("want 3 keys, got %d", len(keys))
	}
}

// TestNormalizeDatabaseURL 驗證 SQLAlchemy 連接串轉換為 pgx 格式。
func TestNormalizeDatabaseURL(t *testing.T) {
	got := NormalizeDatabaseURL("postgresql+psycopg://u:p@db:5432/x")
	if got != "postgres://u:p@db:5432/x" {
		t.Fatal(got)
	}
	if NormalizeDatabaseURL("postgres://a") != "postgres://a" {
		t.Fatal("plain url changed")
	}
}
