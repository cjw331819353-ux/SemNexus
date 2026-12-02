package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
)

// verifyBaseline 依既有證據編號重播查詢，呼叫者只能補足舊登記的模型與發布。
func (s *Server) verifyBaseline(w http.ResponseWriter, r *http.Request) {
	p, ok := requireRole(w, r, "reader")
	if !ok {
		return
	}
	key, ok := strings.CutSuffix(chi.URLParam(r, "action"), ":verify")
	id, err := strconv.ParseInt(key, 10, 64)
	if !ok || err != nil || id < 1 {
		writeError(w, r, domain.NotFound("無效的基準操作"))
		return
	}
	b, err := readBody(r, true)
	if err != nil {
		writeError(w, r, err)
		return
	}
	model := b.str("model", false, false, 1, 256)
	rel := b.str("release", false, false, 1, 150)
	for k := range b.m {
		if k != "model" && k != "release" {
			b.fail(k, "基準重播只接受 model 或 release")
		}
	}
	if err = b.err(); err != nil {
		writeError(w, r, err)
		return
	}
	var m, tag string
	if model != nil {
		m = *model
	}
	if rel != nil {
		tag = *rel
	}
	out, err := tx(s, r, func(t pgx.Tx) (map[string]any, error) {
		return s.svc.VerifyBaseline(r.Context(), t, p, chi.URLParam(r, "ref"), id, m, tag)
	})
	respond(w, r, 200, out, err)
}

// queryMetric accepts only structured semantic inputs and delegates both the warehouse query and evidence to the service.
func (s *Server) queryMetric(w http.ResponseWriter, r *http.Request) {
	p, ok := requireRole(w, r, "reader")
	if !ok {
		return
	}
	var spec domain.QuerySpec
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10))
	dec.DisallowUnknownFields()
	dec.UseNumber()
	if err := dec.Decode(&spec); err != nil {
		writeError(w, r, domain.Invalid("無效的 QuerySpec：%v", err))
		return
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		writeError(w, r, domain.Invalid("只能傳入一個 QuerySpec"))
		return
	}
	out, err := tx(s, r, func(t pgx.Tx) (map[string]any, error) { return s.svc.QueryMetric(r.Context(), t, p, spec) })
	respond(w, r, 200, out, err)
}
