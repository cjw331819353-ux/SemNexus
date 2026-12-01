// Package engine 是智能語義引擎（Python，gRPC）的 Go 客戶端。
// 契約見 proto/semnexus_proto/engine/v1/engine.proto；本包負責超時與錯誤映射。
package engine

import (
	"context"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	enginev1 "github.com/cjw331819353-ux/SemNexus/gen/semnexus_proto/engine/v1"
	"github.com/cjw331819353-ux/SemNexus/internal/domain"
)

// Client 封裝 EngineService 的 gRPC 調用。
type Client struct {
	addr    string
	timeout time.Duration
	conn    *grpc.ClientConn
	stub    enginev1.EngineServiceClient
}

// New 創建客戶端（惰性連接：引擎暫時不可用不影響核心啟動）。
func New(addr string, timeout time.Duration) (*Client, error) {
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return nil, err
	}
	return &Client{addr: addr, timeout: timeout, conn: conn, stub: enginev1.NewEngineServiceClient(conn)}, nil
}

// Close 關閉底層連接。
func (c *Client) Close() error { return c.conn.Close() }

// mapErr 把 gRPC 錯誤轉成平台錯誤：參數錯誤 → 422，其餘 → 503。
func (c *Client) mapErr(err error) error {
	st, _ := status.FromError(err)
	if st.Code() == codes.InvalidArgument {
		return domain.Invalid("%s", st.Message())
	}
	return domain.Unavailable("智能語義引擎不可用（%s，%s）：%s", c.addr, st.Code().String(), st.Message())
}

// Analyze 歸一化 + 分詞 + 拼音。lexiconVersion < 0 表示只需要歸一化 / 拼音、不等待詞典。
func (c *Client) Analyze(ctx context.Context, texts []string, lexiconVersion int64, withPinyin bool) ([]*enginev1.Analysis, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	resp, err := c.stub.Analyze(ctx, &enginev1.AnalyzeRequest{
		Texts: texts, LexiconVersion: lexiconVersion, WithPinyin: withPinyin,
	})
	if err != nil {
		return nil, c.mapErr(err)
	}
	return resp.GetItems(), nil
}

// Status 查詢引擎狀態（用於健康檢查，超時較短）。
func (c *Client) Status(ctx context.Context) (*enginev1.StatusResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	resp, err := c.stub.Status(ctx, &enginev1.StatusRequest{})
	if err != nil {
		return nil, c.mapErr(err)
	}
	return resp, nil
}
