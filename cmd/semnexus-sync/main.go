// Command semnexus-sync 同步物理數據源（MySQL / StarRocks / Oracle / OpenAPI）的元數據。
//
//	semnexus-sync <code> [--dry-run]   同步指定數據源（dry-run 只預演、不落庫）
//	semnexus-sync --due                同步所有到期的數據源一次
//	semnexus-sync --watch [--interval 60]  常駐：按間隔輪詢到期數據源（compose 的 sync 服務）
//
// 同步失敗會寫成 status=failed 的同步記錄（信息已脫敏），不會讓常駐進程退出。
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/cjw331819353-ux/SemNexus/internal/app"
	"github.com/cjw331819353-ux/SemNexus/internal/config"
	"github.com/cjw331819353-ux/SemNexus/internal/store"
)

// syncDue 同步所有到期的數據源，返回失敗條數；單個數據源出錯只記日誌，不影響其他數據源。
func syncDue(ctx context.Context, pool *pgxpool.Pool, svc *app.Service) (int, error) {
	codes, err := app.DueSources(ctx, pool)
	if err != nil {
		return 0, err
	}
	failed := 0
	for _, code := range codes {
		if ctx.Err() != nil {
			break
		}
		run, err := svc.SyncSource(ctx, pool, nil, code, false)
		switch {
		case err != nil:
			failed++
			slog.Error("sync failed", "source", code, "err", err)
		case run.Status != "success":
			failed++
			slog.Warn("sync finished with failure", "source", code, "status", run.Status, "error", run.Error)
		default:
			slog.Info("sync finished", "source", code, "stats", run.Stats)
		}
	}
	return failed, nil
}

// run 解析參數並執行單次 / 到期 / 常駐三種模式之一。
func run(ctx context.Context) (int, error) {
	dryRun := flag.Bool("dry-run", false, "只預演，不寫入數據庫")
	due := flag.Bool("due", false, "同步所有到期的數據源一次")
	watch := flag.Bool("watch", false, "常駐輪詢到期的數據源")
	interval := flag.Int("interval", 60, "--watch 的輪詢間隔（秒）")
	flag.Parse()
	if !*due && !*watch && flag.NArg() != 1 {
		return 2, fmt.Errorf("用法：semnexus-sync <code> [--dry-run] | --due | --watch [--interval 60]")
	}
	cfg := config.Load()
	pool, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return 1, err
	}
	defer pool.Close()
	svc := &app.Service{Config: cfg}

	switch {
	case *watch:
		every := time.Duration(max(*interval, 5)) * time.Second
		slog.Info("sync scheduler started", "interval", every)
		for ctx.Err() == nil {
			if _, err := syncDue(ctx, pool, svc); err != nil && ctx.Err() == nil {
				slog.Error("scan due sources", "err", err)
			}
			select {
			case <-ctx.Done():
			case <-time.After(every):
			}
		}
		return 0, nil
	case *due:
		failed, err := syncDue(ctx, pool, svc)
		if err != nil {
			return 1, err
		}
		if failed > 0 {
			return 1, nil
		}
		return 0, nil
	}
	res, err := svc.SyncSource(ctx, pool, nil, flag.Arg(0), *dryRun)
	if err != nil {
		return 1, err
	}
	out, _ := json.MarshalIndent(res, "", "  ")
	fmt.Println(string(out))
	if res.Status != "success" {
		return 1, nil
	}
	return 0, nil
}

// main 安裝信號處理並以退出碼反映同步結果，便於 cron / CI 判斷。
func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	code, err := run(ctx)
	if err != nil {
		slog.Error("semnexus-sync", "err", err)
		if code == 0 {
			code = 1
		}
	}
	os.Exit(code)
}
