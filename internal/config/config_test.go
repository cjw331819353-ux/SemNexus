package config

import (
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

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

// TestDatabaseSettings 透過實際的 pgx 解析器驗證開發預設值、單改庫名、分項設定與完整連線字串的優先順序。
func TestDatabaseSettings(t *testing.T) {
	for _, key := range []string{"SEMNEXUS_DATABASE_URL", "PGHOST", "PGPORT", "PGUSER", "PGPASSWORD", "PGDATABASE", "PGSERVICE"} {
		t.Setenv(key, "")
	}
	// 比對驅動最終收到的連線欄位，涵蓋密碼中的空白與 URL 保留字元。
	check := func(host string, port uint16, user, password, database string) {
		t.Helper()
		pool, err := pgxpool.ParseConfig(Load().DatabaseURL)
		if err != nil {
			t.Fatal(err)
		}
		cfg := pool.ConnConfig
		if cfg.Host != host || cfg.Port != port || cfg.User != user || cfg.Password != password || cfg.Database != database {
			t.Fatalf("got host=%q port=%d user=%q database=%q password matches=%t", cfg.Host, cfg.Port, cfg.User, cfg.Database, cfg.Password == password)
		}
	}

	check("localhost", 5432, "semnexus", "semnexus", "semnexus")
	t.Setenv("PGDATABASE", "平台 / 設定")
	check("localhost", 5432, "semnexus", "semnexus", "平台 / 設定")

	t.Setenv("PGHOST", "config-db")
	t.Setenv("PGPORT", "5544")
	t.Setenv("PGUSER", "service@team")
	t.Setenv("PGPASSWORD", " p@ss:/?#% ")
	check("config-db", 5544, "service@team", " p@ss:/?#% ", "平台 / 設定")

	t.Setenv("SEMNEXUS_DATABASE_URL", "postgresql+psycopg://admin:secret@other-db:5555/catalog?sslmode=disable")
	check("other-db", 5555, "admin", "secret", "catalog")
}
