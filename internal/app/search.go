package app

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	pb "github.com/cjw331819353-ux/SemNexus/gen/semnexus_proto/engine/v1"
	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/cjw331819353-ux/SemNexus/internal/retrieval"
)

// SearchRequest 使用公開 API 的字段名，預設值由 HTTP 層填入。
type SearchRequest struct {
	Release   string   `json:"release,omitempty"`
	Query     string   `json:"query"`
	Domains   []string `json:"domains"`
	Subject   *string  `json:"subject"`
	TermTypes []string `json:"term_types"`
	Dataset   *string  `json:"dataset"`
	TopK      int      `json:"top_k"`
	Rerank    bool     `json:"rerank"`
	Include   []string `json:"include"`
}

// ResolveRequest 在同一範圍批量解析短語，各短語各取一筆。
type ResolveRequest struct {
	Release string   `json:"release,omitempty"`
	Phrases []string `json:"phrases"`
	Domain  *string  `json:"domain"`
	Dataset *string  `json:"dataset"`
}

type prepared struct {
	raw    string
	tokens []string
	vector []float32
}

// optional 將可空過濾字段轉成查詢用的空字符串。
func optional(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// oneDomain 讓單域接口共享多域過濾及公共域加權。
func oneDomain(code *string) []string {
	if optional(code) == "" {
		return nil
	}
	return []string{*code}
}

// prepare 一次分析全部短語，再批量取得已歸一化文本的向量。
func (s *Service) prepare(ctx context.Context, texts []string, version int64) ([]prepared, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	trimmed := make([]string, len(texts))
	for i, t := range texts {
		trimmed[i] = strings.TrimSpace(t)
	}
	a, err := s.Engine.Analyze(ctx, trimmed, version, false)
	if err != nil {
		return nil, err
	}
	for i, item := range a {
		trimmed[i] = strings.TrimSpace(item.Normalized)
	}
	vecs, err := s.Engine.EmbedQueries(ctx, trimmed, version)
	if err != nil {
		return nil, err
	}
	out := make([]prepared, len(texts))
	for i, t := range texts {
		out[i] = prepared{t, a[i].Tokens, vecs[i]}
	}
	return out, nil
}

// recallMode 區分完整搜尋、已經排除詞典命中的歸一化片段，以及離線字面搜尋。
type recallMode int

const (
	hybridSearch recallMode = iota
	fallbackSpan
	offlineSearch
)

// recall 執行全文、向量以及可選詞典通道。離線查詢使用即時術語字面匹配及本地全文詞元。
func (s *Service) recall(ctx context.Context, tx pgx.Tx, f searchScope, q prepared, mode recallMode) ([]retrieval.Hit, error) {
	cfg := s.Config.Search
	if f.ReleaseID != 0 && mode != offlineSearch {
		if err := retrieval.IndexRelease(ctx, tx, s.Engine, f.ReleaseID); err != nil {
			return nil, err
		}
	}
	var channels []retrieval.Channel
	if mode == offlineSearch {
		literal, tokens := retrieval.LocalQuery(q.raw)
		q.tokens = tokens
		docs, err := retrieval.Literal(ctx, tx, f.Filter, literal, cfg.PerChannelK)
		if err != nil {
			return nil, err
		}
		channels = append(channels, retrieval.Channel{Name: "literal", Weight: cfg.WeightDict, Docs: docs})
	} else if mode == hybridSearch {
		found, err := s.Engine.DictSearch(ctx, &pb.DictSearchRequest{Query: q.raw, LexiconVersion: f.Version, Limit: int32(cfg.PerChannelK),
			Filter: &pb.TermFilter{HasDomainFilter: len(f.DomainIDs) > 0, DomainIds: f.DomainIDs, SubjectPath: f.Subject, TermTypes: f.Types}})
		if err != nil {
			return nil, err
		}
		docs := make([]retrieval.Doc, len(found))
		for i, h := range found {
			docs[i] = retrieval.Doc{TermID: h.TermId, Kind: h.DocKind, Text: h.Text, Score: h.Score, Ambiguous: h.Ambiguous, Clarification: h.Clarification}
		}
		channels = append(channels, retrieval.Channel{Name: "dict", Weight: cfg.WeightDict, Docs: docs})
	}
	bm, err := retrieval.BM25(ctx, tx, f.Filter, q.tokens, cfg.PerChannelK)
	if err != nil {
		return nil, err
	}
	channels = append(channels, retrieval.Channel{Name: "bm25", Weight: cfg.WeightBM25, Docs: bm})
	if mode != offlineSearch {
		vec, err := retrieval.Vector(ctx, tx, f.Filter, q.vector, cfg.PerChannelK, cfg.IterativeScan)
		if err != nil {
			return nil, err
		}
		channels = append(channels, retrieval.Channel{Name: "vector", Weight: cfg.WeightVector, Docs: vec})
	}
	var ids []int64
	for _, ch := range channels {
		for _, doc := range ch.Docs {
			ids = append(ids, doc.TermID)
		}
	}
	eligible, err := retrieval.Eligible(ctx, tx, f.Filter, ids)
	if err != nil {
		return nil, err
	}
	boosts := map[int64]float64{}
	for id, did := range eligible {
		if did == f.BoostDomain {
			boosts[id] = cfg.CommonBoost
		}
	}
	hits := retrieval.Fuse(channels, cfg.RRFK, boosts)
	return slices.DeleteFunc(hits, func(h retrieval.Hit) bool { _, ok := eligible[h.TermID]; return !ok }), nil
}

// rerank 使用引擎的候選順序並保留融合分數、解釋與遺漏的尾部候選。
func (s *Service) rerank(ctx context.Context, query string, hits []retrieval.Hit) ([]retrieval.Hit, error) {
	if len(hits) < 2 {
		return hits, nil
	}
	req := &pb.RerankRequest{Query: query}
	byID := make(map[int64]retrieval.Hit, len(hits))
	for _, h := range hits {
		req.Docs = append(req.Docs, &pb.RerankDoc{Id: h.TermID, Text: h.Matches[0].Text})
		byID[h.TermID] = h
	}
	scores, err := s.Engine.Rerank(ctx, req)
	if err != nil {
		return nil, err
	}
	out := make([]retrieval.Hit, 0, len(hits))
	for _, item := range scores {
		if h, ok := byID[item.Id]; ok {
			out = append(out, h)
			delete(byID, item.Id)
		}
	}
	for _, h := range hits {
		if _, ok := byID[h.TermID]; ok {
			out = append(out, h)
		}
	}
	return out, nil
}

// searchHit 使用指標區分未請求的欄位與請求後的空集合，保留術語 id 供反饋日誌引用。
type searchHit struct {
	termID  int64
	Term    map[string]any    `json:"term"`
	Score   float64           `json:"score"`
	Matched []retrieval.Match `json:"matched,omitempty"`
	Aliases *[]string         `json:"aliases,omitempty"`
	Fields  *[]bindingJSON    `json:"field_bindings,omitempty"`
	Values  *[]bindingJSON    `json:"value_mappings,omitempty"`
}

// searchHits 只展開 include 指定的欄位，空集合回傳 [] 方便客戶端分辨是否有請求該欄位。
func (m *modelReader) searchHits(f searchScope, hits []retrieval.Hit, include []string) ([]searchHit, error) {
	ctx, tx := m.ctx, m.tx
	ids := make([]int64, len(hits))
	for i, h := range hits {
		ids[i] = h.TermID
	}
	meta, err := m.briefs(ids)
	if err != nil {
		return nil, err
	}
	var bound map[int64]bindingSet
	if slices.Contains(include, "bindings") {
		bound, err = f.queryBindings(ctx, tx, ids, false)
		if err != nil {
			return nil, err
		}
	}
	aliases := map[int64][]string{}
	if slices.Contains(include, "aliases") && len(ids) > 0 {
		query := `SELECT b.term_id,a.text FROM alias_binding b JOIN alias a ON a.id=b.alias_id
			WHERE b.term_id=ANY($1) AND b.status='published' ORDER BY b.id`
		args := []any{ids}
		if f.ReleaseID != 0 {
			query = `SELECT id,a->>'text' FROM release_term t CROSS JOIN LATERAL jsonb_array_elements(snapshot->'aliases') WITH ORDINALITY l(a,n)
				WHERE id=ANY($1) AND release_id=$2 ORDER BY id,n`
			args = append(args, f.ReleaseID)
		}
		rows, err := tx.Query(ctx, query, args...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			var text string
			if err := rows.Scan(&id, &text); err != nil {
				return nil, err
			}
			aliases[id] = append(aliases[id], text)
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	out := make([]searchHit, 0, len(hits))
	for _, h := range hits {
		b, ok := meta[h.TermID]
		if !ok {
			continue
		}
		item := searchHit{termID: h.TermID, Term: b.searchFields(), Score: retrieval.RoundScore(h.Score)}
		if slices.Contains(include, "explain") {
			item.Matched = h.Matches
		}
		if slices.Contains(include, "aliases") {
			item.Aliases = ptr(append([]string{}, aliases[h.TermID]...))
		}
		if bound != nil {
			binding := bound[h.TermID]
			item.Fields, item.Values = &binding.Fields, &binding.Values
		}
		out = append(out, item)
	}
	return out, nil
}

// Search 在引擎回報 503 時改用資料庫的字面匹配與全文索引；校驗、取消及資料庫錯誤原樣返回。
func (s *Service) Search(ctx context.Context, tx pgx.Tx, actor domain.Principal, req SearchRequest) (map[string]any, error) {
	start := time.Now()
	f, err := s.scope(ctx, tx, req.Domains, optional(req.Dataset), req.Release)
	if err != nil {
		return nil, err
	}
	ctx = f.engineContext(ctx)
	f.Subject, f.Types = optional(req.Subject), req.TermTypes
	queries, err := s.prepare(ctx, []string{req.Query}, f.Version)
	var hits []retrieval.Hit
	if err == nil {
		hits, err = s.recall(ctx, tx, f, queries[0], hybridSearch)
	}
	if err == nil && req.Rerank {
		hits, err = s.rerank(ctx, req.Query, hits)
	}
	var de *domain.Error
	degraded := errors.As(err, &de) && de.Status == http.StatusServiceUnavailable && ctx.Err() == nil
	if degraded {
		hits, err = s.recall(ctx, tx, f, prepared{raw: req.Query}, offlineSearch)
	}
	if err != nil {
		return nil, err
	}
	out, err := s.newModelReader(ctx, tx, f.ReleaseID).searchHits(f, hits[:min(len(hits), req.TopK)], req.Include)
	if err != nil {
		return nil, err
	}
	logged := make([]map[string]any, 0, len(out))
	for _, h := range out {
		logged = append(logged, map[string]any{"term_id": h.termID, "score": h.Score})
	}
	logData := map[string]any{"hits": logged}
	if degraded {
		logData["degraded"] = true
	}
	resp, err := logQuery(ctx, tx, actor, "search", req.Query, req, logData, start)
	if req.Release != "" {
		resp["release"] = req.Release
	}
	resp["hits"] = out
	if degraded {
		resp["degraded"] = true
	}
	return resp, err
}

// Resolve 批量準備文本後逐個檢索並展開首選綁定，結果順序與輸入短語一致。
func (s *Service) Resolve(ctx context.Context, tx pgx.Tx, actor domain.Principal, req ResolveRequest) (map[string]any, error) {
	start := time.Now()
	f, err := s.scope(ctx, tx, oneDomain(req.Domain), optional(req.Dataset), req.Release)
	if err != nil {
		return nil, err
	}
	ctx = f.engineContext(ctx)
	m := s.newModelReader(ctx, tx, f.ReleaseID)
	queries, err := s.prepare(ctx, req.Phrases, f.Version)
	if err != nil {
		return nil, err
	}
	results := make([]map[string]any, 0, len(queries))
	logged := make([]map[string]any, 0, len(queries))
	for _, q := range queries {
		hits, err := s.recall(ctx, tx, f, q, hybridSearch)
		if err != nil {
			return nil, err
		}
		out, err := m.searchHits(f, hits[:min(len(hits), 1)], []string{"bindings"})
		if err != nil {
			return nil, err
		}
		item := map[string]any{"phrase": q.raw}
		log := map[string]any{"phrase": q.raw, "term_id": nil}
		if len(out) > 0 {
			item["hit"] = out[0]
			models, err := m.modelsForMetric(out[0].termID)
			if err != nil {
				return nil, err
			}
			if len(models) > 0 {
				item["models"] = models
			}
			// 同字的首選術語也可能有另一個已標記的確切別名，必須保留其澄清問題。
			for _, h := range hits {
				if h.Ambiguous {
					item["need_confirm"] = true
					item["clarification"] = h.Clarification
					break
				}
			}

			log["term_id"] = out[0].termID
		}
		results = append(results, item)
		logged = append(logged, log)
	}
	resp, err := logQuery(ctx, tx, actor, "resolve", strings.Join(req.Phrases, " | "), req, map[string]any{"results": logged}, start)
	if req.Release != "" {
		resp["release"] = req.Release
	}
	resp["results"] = results
	return resp, err
}
