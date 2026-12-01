package store

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"log/slog"
	"sort"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// 數據庫遷移（M4 起取代 Python 的 Alembic）。
//
// migrations/NNNN_name.sql 按版本號順序執行，每個文件一個事務；已執行的版本記錄在 schema_migrations。
// 從 Alembic 管理的舊庫升級時，按 alembic_version 中的版本把已執行過的遷移直接登記，不重複執行。
// 多個進程同時遷移時用 advisory lock 串行化。

//go:embed migrations/*.sql
var migrationFiles embed.FS

// migrationLock 是 pg_advisory_lock 使用的固定鍵（"semnexus" 的任意哈希值）。
const migrationLock = 7_301_195_604

// Migration 是一個待執行的遷移文件。
type Migration struct {
	Version string // 文件名前綴，如 0001
	Name    string // 文件名（不含 .sql）
	SQL     string
}

// Migrations 返回嵌入的全部遷移，按版本排序。
func Migrations() ([]Migration, error) {
	entries, err := fs.ReadDir(migrationFiles, "migrations")
	if err != nil {
		return nil, err
	}
	var out []Migration
	for _, e := range entries {
		name := strings.TrimSuffix(e.Name(), ".sql")
		version, _, ok := strings.Cut(name, "_")
		if !ok {
			return nil, fmt.Errorf("遷移文件名應為 NNNN_name.sql：%s", e.Name())
		}
		raw, err := migrationFiles.ReadFile("migrations/" + e.Name())
		if err != nil {
			return nil, err
		}
		out = append(out, Migration{Version: version, Name: name, SQL: string(raw)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Version < out[j].Version })
	return out, nil
}

// Migrate 執行所有未執行的遷移，返回本次執行的版本。embeddingDim 替換 SQL 中的 {{EMBEDDING_DIM}}。
func Migrate(ctx context.Context, pool *pgxpool.Pool, embeddingDim int) ([]string, error) {
	if embeddingDim <= 0 {
		return nil, fmt.Errorf("SEMNEXUS_EMBEDDING_DIM 必須為正整數（當前 %d）", embeddingDim)
	}
	migrations, err := Migrations()
	if err != nil {
		return nil, err
	}
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock($1)`, int64(migrationLock)); err != nil {
		return nil, err
	}
	defer func() { _, _ = conn.Exec(context.Background(), `SELECT pg_advisory_unlock($1)`, int64(migrationLock)) }()

	if _, err := conn.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version    VARCHAR(32) PRIMARY KEY,
		name       VARCHAR(128) NOT NULL,
		applied_at TIMESTAMPTZ NOT NULL DEFAULT now())`); err != nil {
		return nil, err
	}
	if err := adoptAlembic(ctx, conn.Conn(), migrations); err != nil {
		return nil, err
	}
	applied := map[string]bool{}
	rows, err := conn.Query(ctx, `SELECT version FROM schema_migrations`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			rows.Close()
			return nil, err
		}
		applied[v] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	var done []string
	dim := strconv.Itoa(embeddingDim)
	for _, m := range migrations {
		if applied[m.Version] {
			continue
		}
		sql := strings.ReplaceAll(m.SQL, "{{EMBEDDING_DIM}}", dim)
		err := pgx.BeginFunc(ctx, conn.Conn(), func(tx pgx.Tx) error {
			// 多語句文件走簡單查詢協議執行。
			if _, err := tx.Conn().PgConn().Exec(ctx, sql).ReadAll(); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `INSERT INTO schema_migrations (version, name) VALUES ($1, $2)`, m.Version, m.Name)
			return err
		})
		if err != nil {
			return done, fmt.Errorf("遷移 %s 失敗：%w", m.Name, err)
		}
		slog.Info("migration applied", "version", m.Version, "name", m.Name)
		done = append(done, m.Version)
	}
	return done, nil
}

// adoptAlembic 首次運行在 Alembic 管理的舊庫上時，把 alembic_version 及之前的遷移登記為已執行。
func adoptAlembic(ctx context.Context, conn *pgx.Conn, migrations []Migration) error {
	var count int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM schema_migrations`).Scan(&count); err != nil || count > 0 {
		return err
	}
	var exists bool
	if err := conn.QueryRow(ctx, `SELECT to_regclass('public.alembic_version') IS NOT NULL`).Scan(&exists); err != nil || !exists {
		return err
	}
	var current string
	err := conn.QueryRow(ctx, `SELECT version_num FROM alembic_version LIMIT 1`).Scan(&current)
	if err == pgx.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	known := false
	for _, m := range migrations {
		if m.Version == current {
			known = true
		}
	}
	if !known {
		return fmt.Errorf("alembic_version 為 %s，不在已知遷移中，請先確認數據庫版本", current)
	}
	for _, m := range migrations {
		if m.Version > current {
			break
		}
		if _, err := conn.Exec(ctx, `INSERT INTO schema_migrations (version, name) VALUES ($1, $2)`, m.Version, m.Name); err != nil {
			return err
		}
	}
	slog.Info("adopted alembic history", "alembic_version", current)
	return nil
}
