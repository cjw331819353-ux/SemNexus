// Command semnexus-mcp 是 SemNexus 的 MCP Server（Go 實現）。
//
//	semnexus-mcp                                   # stdio：隨本地 Agent 啟動（默認）
//	semnexus-mcp --transport streamable-http --host 0.0.0.0 --port 8001   # 遠程，端點 /mcp
//
// 環境變量：SEMNEXUS_BASE_URL（REST 地址，默認 http://localhost:8000/api/v1）、
// SEMNEXUS_API_KEY、SEMNEXUS_DEFAULT_DOMAIN（可選）。
package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/cjw331819353-ux/SemNexus/internal/mcp"
)

// run 按傳輸方式啟動服務：stdio 直到標準輸入關閉；streamable-http 直到收到終止信號。
func run(ctx context.Context) error {
	transport := flag.String("transport", "stdio", "stdio | streamable-http")
	host := flag.String("host", "127.0.0.1", "streamable-http 監聽地址")
	port := flag.Int("port", 8001, "streamable-http 監聽端口")
	flag.Parse()
	cfg := mcp.LoadConfig()

	switch *transport {
	case "stdio":
		// stdout 是協議通道，日誌只能寫 stderr。
		return mcp.NewServer(cfg, nil).Run(ctx, &sdk.StdioTransport{})
	case "streamable-http":
		srv := mcp.NewServer(cfg, nil)
		mux := http.NewServeMux()
		mux.Handle("/mcp", sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return srv }, nil))
		mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
		hs := &http.Server{Addr: net.JoinHostPort(*host, strconv.Itoa(*port)), Handler: mux, ReadHeaderTimeout: 10 * time.Second}
		go func() {
			<-ctx.Done()
			shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = hs.Shutdown(shutdown)
		}()
		slog.Info("semnexus-mcp listening", "addr", hs.Addr, "endpoint", "/mcp", "base_url", cfg.BaseURL)
		if err := hs.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}
	return errors.New("--transport 只支持 stdio 或 streamable-http")
}

// main 安裝信號處理；日誌輸出到 stderr，避免污染 stdio 協議通道。
func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil && ctx.Err() == nil {
		slog.Error("semnexus-mcp stopped", "err", err)
		os.Exit(1)
	}
}
