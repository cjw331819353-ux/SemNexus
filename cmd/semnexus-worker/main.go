// Command semnexus-worker 消費索引 outbox。--once 排空當前隊列，--reindex-all 先排入全量重建。
package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/cjw331819353-ux/SemNexus/internal/config"
	"github.com/cjw331819353-ux/SemNexus/internal/engine"
	"github.com/cjw331819353-ux/SemNexus/internal/indexer"
	"github.com/cjw331819353-ux/SemNexus/internal/store"
)

// run 按 CLI 選項啟動單次或常駐索引，收到終止信號即取消未提交的批次。
func run(ctx context.Context) error {
	once := flag.Bool("once", false, "處理完當前積壓後退出")
	all := flag.Bool("reindex-all", false, "先把所有術語加入重建隊列")
	s := flag.Float64("interval", 1, "無工作時的輪詢間隔（秒）")
	flag.Parse()
	interval := time.Duration(*s * float64(time.Second))
	if interval <= 0 {
		interval = time.Second
	}
	cfg := config.Load()
	pool, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	eng, err := engine.New(cfg.EngineAddr, cfg.EngineTimeout)
	if err != nil {
		return err
	}
	defer eng.Close()
	worker := indexer.Worker{Pool: pool, Engine: eng, Dimension: cfg.EmbeddingDim}
	if *all {
		n, err := worker.EnqueueAll(ctx)
		if err != nil {
			return err
		}
		slog.Info("enqueued terms", "count", n)
	}
	if *once {
		n, err := worker.Drain(ctx)
		slog.Info("indexed events", "count", n)
		return err
	}
	delay := interval
	for ctx.Err() == nil {
		n, err := worker.Process(ctx)
		if err != nil && ctx.Err() == nil {
			slog.Error("indexing batch failed", "err", err, "retry_in", delay)
		} else if n > 0 {
			slog.Info("indexed events", "count", n)
			delay = interval
			continue
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(delay):
		}
		if err != nil {
			delay = min(delay*2, max(interval, 30*time.Second))
		} else {
			delay = interval
		}
	}
	return nil
}

// main 安裝信號處理，讓單次重建失敗能以非零狀態通知維運工具。
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil && ctx.Err() == nil {
		slog.Error("worker stopped", "err", err)
		os.Exit(1)
	}
}
