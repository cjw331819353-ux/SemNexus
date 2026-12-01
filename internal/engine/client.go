// Package engine 是智能語義引擎（Python，gRPC）的 Go 客戶端。
// 契約見 proto/semnexus_proto/engine/v1/engine.proto；本包負責超時與錯誤映射。
package engine

import (
	"container/list"
	"context"
	"sync"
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
	mu      sync.Mutex
	queries map[queryKey]*list.Element
	order   list.List
}

// New 創建客戶端（惰性連接：引擎暫時不可用不影響核心啟動）。
func New(addr string, timeout time.Duration) (*Client, error) {
	// 批量索引的向量響應可超過 gRPC 的默認 4 MiB，與 Python 兩端的 32 MiB 契約一致。
	const maxMessage = 32 << 20
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(maxMessage), grpc.MaxCallSendMsgSize(maxMessage)))
	if err != nil {
		return nil, err
	}
	return &Client{addr: addr, timeout: timeout, conn: conn, stub: enginev1.NewEngineServiceClient(conn), queries: make(map[queryKey]*list.Element)}, nil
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
	if len(resp.Items) != len(texts) {
		return nil, domain.Unavailable("引擎返回 %d 個分析結果，預期 %d 個", len(resp.Items), len(texts))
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

// Embed 批量取得向量並校驗長度，避免不完整的引擎響應錯配查詢或索引文件。
func (c *Client) Embed(ctx context.Context, texts []string) (*enginev1.EmbedResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	out, err := c.stub.Embed(ctx, &enginev1.EmbedRequest{Texts: texts})
	if err != nil {
		return nil, c.mapErr(err)
	}
	if len(out.Vectors) != len(texts) || out.Dim < 1 {
		return nil, domain.Unavailable("引擎向量批次長度或維度無效")
	}
	for _, v := range out.Vectors {
		if len(v.Values) != int(out.Dim) {
			return nil, domain.Unavailable("引擎返回的向量維度不一致")
		}
	}
	return out, nil
}

// DictSearch 查詞典，將域、主題子樹和類型範圍交給引擎過濾。
func (c *Client) DictSearch(ctx context.Context, req *enginev1.DictSearchRequest) ([]*enginev1.DocHit, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	out, err := c.stub.DictSearch(ctx, req)
	if err != nil {
		return nil, c.mapErr(err)
	}
	return out.Hits, nil
}

// Extract 執行規則與詞典提取，保留引擎返回的原文字符偏移。
func (c *Client) Extract(ctx context.Context, req *enginev1.ExtractRequest) (*enginev1.ExtractResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	out, err := c.stub.Extract(ctx, req)
	if err != nil {
		return nil, c.mapErr(err)
	}
	return out, nil
}

// Rank 把提取實體、混合召回片段和請求業務域一起送回引擎消歧。
func (c *Client) Rank(ctx context.Context, req *enginev1.RankRequest) (*enginev1.RankResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	out, err := c.stub.Rank(ctx, req)
	if err != nil {
		return nil, c.mapErr(err)
	}
	return out, nil
}

// queryKey 隨已提交的詞典版本切換緩存，使全量重建後的查詢重新取得當前模型的向量。
type queryKey struct {
	version int64
	text    string
}

// queryVector 是查詢專用 LRU 的內容，索引重建永遠使用最新的批量 Embed 結果。
type queryVector struct {
	key    queryKey
	values []float32
}

// EmbedQueries 只對每批未命中的相異文本調用一次引擎，按原順序還原向量。
// 鎖僅保護 LRU 操作，不在網絡往返期間阻塞其他請求。
func (c *Client) EmbedQueries(ctx context.Context, texts []string, version int64) ([][]float32, error) {
	vectors := make(map[string][]float32, len(texts))
	var missing []string
	c.mu.Lock()
	for _, text := range texts {
		if _, ok := vectors[text]; ok {
			continue
		}
		if elem := c.queries[queryKey{version, text}]; elem != nil {
			c.order.MoveToFront(elem)
			vectors[text] = elem.Value.(queryVector).values
		} else {
			missing = append(missing, text)
			vectors[text] = nil
		}
	}
	c.mu.Unlock()
	if len(missing) > 0 {
		resp, err := c.Embed(ctx, missing)
		if err != nil {
			return nil, err
		}
		c.mu.Lock()
		for i, text := range missing {
			values := resp.Vectors[i].Values
			vectors[text] = values
			if elem := c.queries[queryKey{version, text}]; elem != nil {
				c.order.Remove(elem)
			}
			c.queries[queryKey{version, text}] = c.order.PushFront(queryVector{queryKey{version, text}, values})
		}
		for c.order.Len() > 4096 {
			elem := c.order.Back()
			delete(c.queries, elem.Value.(queryVector).key)
			c.order.Remove(elem)
		}
		c.mu.Unlock()
	}
	out := make([][]float32, len(texts))
	for i, text := range texts {
		out[i] = vectors[text]
	}
	return out, nil
}

// Rerank 取得引擎給出的候選順序。直通模型保留融合排序。
func (c *Client) Rerank(ctx context.Context, req *enginev1.RerankRequest) ([]*enginev1.RerankScore, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	out, err := c.stub.Rerank(ctx, req)
	if err != nil {
		return nil, c.mapErr(err)
	}
	return out.Scores, nil
}
