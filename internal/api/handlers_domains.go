package api

import (
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	"github.com/cjw331819353-ux/SemNexus/internal/app"
	"github.com/cjw331819353-ux/SemNexus/internal/domain"
)

// listDomains GET /domains?include_subjects=
func (s *Server) listDomains(w http.ResponseWriter, r *http.Request) {
	include, err := queryBool(r, "include_subjects")
	if err != nil {
		writeError(w, r, err)
		return
	}
	out, err := tx(s, r, func(t pgx.Tx) ([]*app.DomainOut, error) { return s.svc.ListDomains(r.Context(), t, include) })
	respond(w, r, http.StatusOK, out, err)
}

// createDomain POST /domains（admin）
func (s *Server) createDomain(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if err := p.Require("admin"); err != nil {
		writeError(w, r, err)
		return
	}
	b, err := readBody(r, false)
	if err != nil {
		writeError(w, r, err)
		return
	}
	in := app.DomainCreate{
		Code: deref(b.pattern("code", true, domain.CodePattern)), Name: deref(b.str("name", true, false, 1, 128)),
		Description: b.str("description", false, true, 0, 0), Owner: b.str("owner", false, true, 0, 0),
	}
	if err := b.err(); err != nil {
		writeError(w, r, err)
		return
	}
	out, err := tx(s, r, func(t pgx.Tx) (*app.DomainOut, error) { return s.svc.CreateDomain(r.Context(), t, p, in) })
	respond(w, r, http.StatusCreated, out, err)
}

// getDomain GET /domains/{code}（附帶主題域樹）
func (s *Server) getDomain(w http.ResponseWriter, r *http.Request) {
	code := chi.URLParam(r, "code")
	out, err := tx(s, r, func(t pgx.Tx) (*app.DomainOut, error) {
		d, err := s.svc.GetDomain(r.Context(), t, code)
		if err != nil {
			return nil, err
		}
		d.Subjects, err = s.svc.SubjectTree(r.Context(), t, d.ID)
		return d, err
	})
	respond(w, r, http.StatusOK, out, err)
}

// updateDomain PATCH /domains/{code}（admin）
func (s *Server) updateDomain(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if err := p.Require("admin"); err != nil {
		writeError(w, r, err)
		return
	}
	b, err := readBody(r, true)
	if err != nil {
		writeError(w, r, err)
		return
	}
	in := app.DomainPatch{
		SetName: b.has("name"), Name: b.str("name", false, false, 1, 128),
		SetDescription: b.has("description"), Description: b.str("description", false, true, 0, 0),
		SetOwner: b.has("owner"), Owner: b.str("owner", false, true, 0, 0),
		SetStatus: b.has("status"), Status: b.enum("status", false, domain.ActiveState),
	}
	if err := b.err(); err != nil {
		writeError(w, r, err)
		return
	}
	code := chi.URLParam(r, "code")
	out, err := tx(s, r, func(t pgx.Tx) (*app.DomainOut, error) { return s.svc.UpdateDomain(r.Context(), t, p, code, in) })
	respond(w, r, http.StatusOK, out, err)
}

// deleteDomain DELETE /domains/{code}（admin）
func (s *Server) deleteDomain(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if err := p.Require("admin"); err != nil {
		writeError(w, r, err)
		return
	}
	code := chi.URLParam(r, "code")
	_, err := tx(s, r, func(t pgx.Tx) (struct{}, error) { return struct{}{}, s.svc.DeleteDomain(r.Context(), t, p, code) })
	respondNoContent(w, r, err)
}

// listSubjects GET /domains/{code}/subjects
func (s *Server) listSubjects(w http.ResponseWriter, r *http.Request) {
	code := chi.URLParam(r, "code")
	out, err := tx(s, r, func(t pgx.Tx) ([]*app.SubjectNode, error) {
		d, err := s.svc.GetDomain(r.Context(), t, code)
		if err != nil {
			return nil, err
		}
		return s.svc.SubjectTree(r.Context(), t, d.ID)
	})
	respond(w, r, http.StatusOK, out, err)
}

// createSubject POST /domains/{code}/subjects（writer）
func (s *Server) createSubject(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if err := p.Require("writer"); err != nil {
		writeError(w, r, err)
		return
	}
	b, err := readBody(r, false)
	if err != nil {
		writeError(w, r, err)
		return
	}
	in := app.SubjectCreate{
		Code: deref(b.pattern("code", true, domain.CodePattern)), Name: deref(b.str("name", true, false, 1, 128)),
		ParentCode: b.str("parent_code", false, true, 0, 0), Description: b.str("description", false, true, 0, 0),
	}
	if v := b.integer("sort_order", false, false); v != nil {
		in.SortOrder = int(*v)
	}
	if err := b.err(); err != nil {
		writeError(w, r, err)
		return
	}
	code := chi.URLParam(r, "code")
	out, err := tx(s, r, func(t pgx.Tx) (*app.SubjectOut, error) { return s.svc.CreateSubject(r.Context(), t, p, code, in) })
	respond(w, r, http.StatusCreated, out, err)
}

// subjectID 解析 /subjects/{id}；非數字按「接口不存在」處理（與 Python 的 int 路徑參數一致）。
func subjectID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeProblem(w, r, http.StatusNotFound, "Not Found", "接口不存在")
		return 0, false
	}
	return id, true
}

// updateSubject PATCH /subjects/{id}（writer）
func (s *Server) updateSubject(w http.ResponseWriter, r *http.Request) {
	id, ok := subjectID(w, r)
	if !ok {
		return
	}
	p := principal(r)
	if err := p.Require("writer"); err != nil {
		writeError(w, r, err)
		return
	}
	b, err := readBody(r, true)
	if err != nil {
		writeError(w, r, err)
		return
	}
	in := app.SubjectPatch{
		SetName: b.has("name"), Name: b.str("name", false, false, 1, 128),
		SetDescription: b.has("description"), Description: b.str("description", false, true, 0, 0),
		SetStatus: b.has("status"), Status: b.enum("status", false, domain.ActiveState),
		SetParent: b.has("parent_code"), ParentCode: b.str("parent_code", false, true, 0, 0),
	}
	if v := b.integer("sort_order", false, false); v != nil {
		in.SortOrder = ptrInt(int(*v))
	}
	if err := b.err(); err != nil {
		writeError(w, r, err)
		return
	}
	out, err := tx(s, r, func(t pgx.Tx) (*app.SubjectOut, error) { return s.svc.UpdateSubject(r.Context(), t, p, id, in) })
	respond(w, r, http.StatusOK, out, err)
}

// deleteSubject DELETE /subjects/{id}（writer）
func (s *Server) deleteSubject(w http.ResponseWriter, r *http.Request) {
	id, ok := subjectID(w, r)
	if !ok {
		return
	}
	p := principal(r)
	if err := p.Require("writer"); err != nil {
		writeError(w, r, err)
		return
	}
	_, err := tx(s, r, func(t pgx.Tx) (struct{}, error) { return struct{}{}, s.svc.DeleteSubject(r.Context(), t, p, id) })
	respondNoContent(w, r, err)
}

// ---------------- 通用輔助 ----------------

// respond 有錯誤時輸出 Problem Details，否則輸出 JSON。
func respond(w http.ResponseWriter, r *http.Request, status int, v any, err error) {
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, status, v)
}

// respondNoContent 成功時返回 204。
func respondNoContent(w http.ResponseWriter, r *http.Request, err error) {
	if err != nil {
		writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// deref 取字符串指針的值（nil 時為空串；校驗失敗時字段可能為 nil，此時請求不會繼續處理）。
func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// ptrInt 返回 int 的指針。
func ptrInt(v int) *int { return &v }
