// Command semnexus-core 是 SemNexus 的 Go 平台核心。
//
// M1 範圍：業務域 / 主題域、術語與生命週期、別名、建議審核、反饋（管理類接口）。
// 其餘接口仍由 Python 核心提供，網關（deploy/gateway/nginx.conf）按路徑分流；兩者共用同一個數據庫。
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/cjw331819353-ux/SemNexus/internal/api"
	"github.com/cjw331819353-ux/SemNexus/internal/app"
	"github.com/cjw331819353-ux/SemNexus/internal/config"
	"github.com/cjw331819353-ux/SemNexus/internal/engine"
	"github.com/cjw331819353-ux/SemNexus/internal/store"
)

// main 加載配置、連接數據庫與引擎、啟動 HTTP 服務，並在收到信號時優雅退出。
func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	cfg := config.Load()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	pool, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		slog.Error("connect database", "err", err)
		os.Exit(1)
	}
	defer pool.Close()

	eng, err := engine.New(cfg.EngineAddr, cfg.EngineTimeout)
	if err != nil {
		slog.Error("create engine client", "err", err)
		os.Exit(1)
	}
	defer eng.Close()

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           api.NewServer(pool, &app.Service{Engine: eng}, cfg.APIKeys).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		slog.Info("semnexus-core listening", "addr", cfg.Addr, "engine", cfg.EngineAddr, "version", api.Version)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("http server", "err", err)
			stop()
		}
	}()
	<-ctx.Done()
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdown)
	slog.Info("semnexus-core stopped")
}
