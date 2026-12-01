package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/cjw331819353-ux/SemNexus/internal/app"
	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/cjw331819353-ux/SemNexus/internal/indexer"
)

// strings 讀取 JSON 字串陣列，逐項校驗型別以及可選枚舉，保留空集合與 null 的區別。
func (b *body) strings(key string, nullable bool, allowed []string) []string {
	if !b.has(key) {
		return nil
	}
	if b.isNull(key) && nullable {
		return nil
	}
	var raw []*string
	if err := json.Unmarshal(b.m[key], &raw); err != nil || raw == nil {
		b.fail(key, "必須是字串陣列")
		return nil
	}
	out := make([]string, 0, len(raw))
	for i, item := range raw {
		if item == nil || (allowed != nil && !slices.Contains(allowed, *item)) {
			b.fail(key, "第 %d 個值無效", i)
			continue
		}
		out = append(out, *item)
	}
	return out
}

// semanticBody 驗證讀權限與 JSON 請求體，在開始查詢事務前返回校驗錯誤。
func semanticBody(w http.ResponseWriter, r *http.Request) *body {
	if err := principal(r).Require("reader"); err != nil {
		writeError(w, r, err)
		return nil
	}
	b, err := readBody(r, false)
	if err != nil {
		writeError(w, r, err)
		return nil
	}
	return b
}

// search 校驗搜尋範圍與展開選項，回傳混合召回或引擎降級後的字面搜尋結果。
func (s *Server) search(w http.ResponseWriter, r *http.Request) {
	b := semanticBody(w, r)
	if b == nil {
		return
	}
	in := app.SearchRequest{Release: readRelease(b, r), Query: deref(b.str("query", true, false, 1, 512)), TopK: 5,
		Domains: b.strings("domains", true, nil), Subject: b.str("subject", false, true, 0, 0),
		TermTypes: b.strings("term_types", true, domain.TermTypes), Dataset: b.str("dataset", false, true, 0, 0), Include: []string{"bindings"}}
	if v := b.integer("top_k", false, false); v != nil {
		if *v < 1 || *v > 50 {
			b.fail("top_k", "必須在 1 到 50 之間")
		} else {
			in.TopK = int(*v)
		}
	}
	if b.has("rerank") {
		if v := b.boolean("rerank", true); v != nil {
			in.Rerank = *v
		}
	}
	if b.has("include") {
		in.Include = b.strings("include", false, []string{"bindings", "aliases", "explain"})
	}
	if err := b.err(); err != nil {
		writeError(w, r, err)
		return
	}
	out, err := tx(s, r, func(t pgx.Tx) (map[string]any, error) { return s.svc.Search(r.Context(), t, principal(r), in) })
	respond(w, r, http.StatusOK, out, err)
}

// resolve 驗證批量上限後使用同一事務，按輸入順序返回首選術語。
func (s *Server) resolve(w http.ResponseWriter, r *http.Request) {
	b := semanticBody(w, r)
	if b == nil {
		return
	}
	in := app.ResolveRequest{Release: readRelease(b, r), Phrases: b.strings("phrases", false, nil), Domain: b.str("domain", false, true, 0, 0), Dataset: b.str("dataset", false, true, 0, 0)}
	if len(in.Phrases) < 1 || len(in.Phrases) > 50 {
		b.fail("phrases", "必須提供 1 到 50 個短語")
	}
	if err := b.err(); err != nil {
		writeError(w, r, err)
		return
	}
	out, err := tx(s, r, func(t pgx.Tx) (map[string]any, error) { return s.svc.Resolve(r.Context(), t, principal(r), in) })
	respond(w, r, http.StatusOK, out, err)
}

// normalize 驗證原文長度與基準日期後執行兩階段歸一化。
func (s *Server) normalize(w http.ResponseWriter, r *http.Request) {
	b := semanticBody(w, r)
	if b == nil {
		return
	}
	in := app.NormalizeRequest{Release: readRelease(b, r), Text: deref(b.str("text", true, false, 1, 2000)), Domain: b.str("domain", false, true, 0, 0), Dataset: b.str("dataset", false, true, 0, 0), Today: b.str("today", false, true, 0, 0)}
	if in.Today != nil {
		if _, err := time.Parse(time.DateOnly, *in.Today); err != nil {
			b.fail("today", "必須是有效的 ISO 日期")
		}
	}
	if err := b.err(); err != nil {
		writeError(w, r, err)
		return
	}
	out, err := tx(s, r, func(t pgx.Tx) (map[string]any, error) { return s.svc.Normalize(r.Context(), t, principal(r), in) })
	respond(w, r, http.StatusOK, out, err)
}

// reindex 先提交所有術語的重建事件，再按同步模式排空隊列。同步失敗時事件仍可由 worker 重試。
func (s *Server) reindex(w http.ResponseWriter, r *http.Request) {
	if err := principal(r).Require("admin"); err != nil {
		writeError(w, r, err)
		return
	}
	worker := indexer.Worker{Pool: s.pool, Engine: s.svc.Engine, Dimension: s.svc.Config.EmbeddingDim}
	n, err := worker.EnqueueAll(r.Context())
	if err != nil {
		writeError(w, r, err)
		return
	}
	processed := 0
	if s.svc.Config.IndexSync {
		processed, err = worker.Drain(r.Context())
	}
	respond(w, r, http.StatusOK, map[string]any{"enqueued": n, "processed": processed}, err)
}

// readRelease 接受 POST 的 JSON 字段與查詢參數，拒絕衝突的引用以免讀錯發布。
func readRelease(b *body, r *http.Request) string {
	ref := b.str("release", false, true, 1, 129)
	q := r.URL.Query().Get("release")
	if ref != nil {
		if q != "" && q != *ref {
			b.fail("release", "與查詢參數不一致")
		}
		return *ref
	}
	return q
}
