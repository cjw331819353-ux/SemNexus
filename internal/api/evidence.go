package api

import (
	"bytes"
	"encoding/json"
	"math/big"
	"net/http"
	"strconv"
	"strings"

	"github.com/cjw331819353-ux/SemNexus/internal/app"
	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
)

// metricBaseline 登記人工核對的量值、容差與時間範圍，供後續查詢比較。
func (s *Server) metricBaseline(w http.ResponseWriter, r *http.Request) {
	p, ok := requireRole(w, r, "writer")
	if !ok {
		return
	}
	b, err := readBody(r, false)
	if err != nil {
		writeError(w, r, err)
		return
	}
	var scope map[string]any
	scopeDecoder := json.NewDecoder(bytes.NewReader(b.m["scope"]))
	scopeDecoder.UseNumber()
	scopeErr := scopeDecoder.Decode(&scope)
	expected, tol := json.Number(b.m["expected"]), json.Number(b.m["tolerance"])
	_, good := new(big.Rat).SetString(string(expected))
	tolerance, number := new(big.Rat).SetString(string(tol))
	if scopeErr != nil || len(scope) == 0 || !good || !number || tolerance.Sign() < 0 {
		writeError(w, r, domain.Invalid("請提供非空範圍、數值基準與非負容差"))
		return
	}
	out, err := tx(s, r, func(t pgx.Tx) (*app.Evidence, error) {
		return s.svc.MetricBaseline(r.Context(), t, p, chi.URLParam(r, "ref"), scope, expected, tol)
	})
	respond(w, r, http.StatusCreated, out, err)
}

// verifyHierarchy 核對嚴格層級的實際子父基數並追加證據。
func (s *Server) verifyHierarchy(w http.ResponseWriter, r *http.Request) {
	p, ok := requireRole(w, r, "writer")
	if !ok {
		return
	}
	out, err := tx(s, r, func(t pgx.Tx) (*app.Evidence, error) {
		ref, ok := strings.CutSuffix(chi.URLParam(r, "ref"), ":verify")
		if !ok {
			return nil, domain.NotFound("未知層級操作")
		}
		return s.svc.VerifyHierarchy(r.Context(), t, p, ref)
	})
	respond(w, r, 200, out, err)
}

// verifyField 對實際綁定欄位抽樣核對值域及空值約束。
func (s *Server) verifyField(w http.ResponseWriter, r *http.Request) {
	p, ok := requireRole(w, r, "writer")
	if !ok {
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeError(w, r, domain.Invalid("無效的綁定 ID"))
		return
	}
	out, err := tx(s, r, func(t pgx.Tx) (*app.Evidence, error) { return s.svc.VerifyField(r.Context(), t, p, id) })
	respond(w, r, 200, out, err)
}

// verifyValues 核對高頻取值，明確傳入 suggest 時建立待審建議。
func (s *Server) verifyValues(w http.ResponseWriter, r *http.Request) {
	p, ok := requireRole(w, r, "writer")
	if !ok {
		return
	}
	suggest, err := queryBool(r, "suggest")
	if err != nil {
		writeError(w, r, err)
		return
	}
	out, err := tx(s, r, func(t pgx.Tx) (*app.Evidence, error) {
		return s.svc.VerifyMappings(r.Context(), t, p, chi.URLParam(r, "ref"), suggest)
	})
	respond(w, r, 200, out, err)
}

// verifyRelation 驗證 writer 身分後建立新的抽樣證據。
func (s *Server) verifyRelation(w http.ResponseWriter, r *http.Request) {
	p, ok := requireRole(w, r, "writer")
	if !ok {
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, r, domain.Invalid("無效的關係 ID"))
		return
	}
	out, err := tx(s, r, func(t pgx.Tx) (*app.Evidence, error) { return s.svc.VerifyRelation(r.Context(), t, p, id) })
	respond(w, r, http.StatusOK, out, err)
}

// evidenceHistory 按明確指定的對象讀取證據，不傳回其他對象的查證資料。
func (s *Server) evidenceHistory(w http.ResponseWriter, r *http.Request) {
	kind := r.URL.Query().Get("subject_kind")
	id, err := strconv.ParseInt(r.URL.Query().Get("subject_id"), 10, 64)
	if err != nil || id <= 0 || kind == "" {
		writeError(w, r, domain.Invalid("需要 subject_kind 與正整數 subject_id"))
		return
	}
	out, err := tx(s, r, func(t pgx.Tx) ([]*app.Evidence, error) { return s.svc.EvidenceHistory(r.Context(), t, kind, id) })
	respond(w, r, http.StatusOK, out, err)
}
