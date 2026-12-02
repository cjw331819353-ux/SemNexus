// Command semnexus-migrate 執行平台庫遷移（取代 Alembic）。
//
//	semnexus-migrate          執行所有未執行的遷移後退出
//	semnexus-migrate --list   列出嵌入的遷移與執行狀態
//
// 以 PGDATABASE 等 PostgreSQL 環境變數或 SEMNEXUS_DATABASE_URL 選擇平台庫。
// SEMNEXUS_EMBEDDING_DIM 決定首次建表的向量列維度。
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/cjw331819353-ux/SemNexus/internal/config"
	"github.com/cjw331819353-ux/SemNexus/internal/store"
)

// run 連接數據庫並執行遷移或列出狀態。
func run(ctx context.Context) error {
	list := flag.Bool("list", false, "列出遷移與執行狀態")
	flag.Parse()
	cfg := config.Load()
	pool, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	if *list {
		migrations, err := store.Migrations()
		if err != nil {
			return err
		}
		applied := map[string]bool{}
		if rows, err := pool.Query(ctx, `SELECT version FROM schema_migrations`); err == nil {
			for rows.Next() {
				var v string
				_ = rows.Scan(&v)
				applied[v] = true
			}
			rows.Close()
		}
		for _, m := range migrations {
			state := "pending"
			if applied[m.Version] {
				state = "applied"
			}
			fmt.Printf("%s  %-8s %s\n", m.Version, state, m.Name)
		}
		return nil
	}
	done, err := store.Migrate(ctx, pool, cfg.EmbeddingDim)
	if err != nil {
		return err
	}
	slog.Info("migrations up to date", "applied_now", done)
	return nil
}

// main 遷移失敗時以非零狀態退出，讓 compose 中依賴它的服務不啟動。
func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		slog.Error("semnexus-migrate", "err", err)
		os.Exit(1)
	}
}
