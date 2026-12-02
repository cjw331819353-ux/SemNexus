package api

import (
	"github.com/cjw331819353-ux/SemNexus/internal/app"
	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"net/http"
	"slices"
	"strings"
)

// listChanges 以名稱或編碼搜尋批次，讓交接審核的成員可直接從目錄開啟。
func (s *Server) listChanges(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireRole(w, r, "reader"); !ok {
		return
	}
	limit, err := queryInt(r, "limit", 50, 1, 200)
	if err != nil {
		writeError(w, r, err)
		return
	}
	offset, err := queryInt(r, "offset", 0, 0, 1<<31-1)
	if err != nil {
		writeError(w, r, err)
		return
	}
	state := r.URL.Query().Get("state")
	if state != "" && !slices.Contains([]string{"open", "in_review", "approved", "rejected", "withdrawn"}, state) {
		writeError(w, r, domain.Invalid("無效的審核批次狀態"))
		return
	}
	out, err := tx(s, r, func(t pgx.Tx) ([]app.ChangeSummary, error) {
		return s.svc.ListChanges(r.Context(), t, r.URL.Query().Get("q"), state, limit, offset)
	})
	respond(w, r, 200, out, err)
}

// putChange 建立或補充開放批次，依原子寫入返回完整成員清單。
func (s *Server) putChange(w http.ResponseWriter, r *http.Request) {
	p, ok := requireRole(w, r, "writer")
	if !ok {
		return
	}
	b, err := readBody(r, false)
	if err != nil {
		writeError(w, r, err)
		return
	}
	code := deref(b.pattern("code", true, domain.CodePattern))
	summary := deref(b.str("summary", true, false, 1, 2000))
	var items []app.ChangeItem
	b.list("items", func(_ int, row *body) {
		id := row.integer("term_id", true, false)
		if id != nil {
			items = append(items, app.ChangeItem{Term: *id, Kind: deref(row.enum("change_kind", false, []string{"create", "update", "deprecate"}))})
		}
	})
	if err = b.err(); err != nil {
		writeError(w, r, err)
		return
	}
	out, err := tx(s, r, func(t pgx.Tx) (*app.ChangeSet, error) {
		return s.svc.PutChange(r.Context(), t, p, code, summary, items)
	})
	respond(w, r, 201, out, err)
}

// changeAction 以 writer 提交或撤回，reviewer 決定。讀取審核中批次時也重新核對摘要。
func (s *Server) changeAction(w http.ResponseWriter, r *http.Request) {
	code, action, _ := strings.Cut(chi.URLParam(r, "ref"), ":")
	role := "writer"
	if r.Method == "GET" {
		action = "inspect"
		role = "reader"
	} else if action == "approve" || action == "reject" {
		role = "reviewer"
	} else if action != "submit" && action != "withdraw" {
		writeError(w, r, domain.NotFound("未知變更集操作"))
		return
	}
	p, ok := requireRole(w, r, role)
	if !ok {
		return
	}
	var comment *string
	if r.Method != "GET" {
		b, err := readBody(r, true)
		if err != nil {
			writeError(w, r, err)
			return
		}
		comment = b.str("comment", false, true, 0, 2000)
		if err = b.err(); err != nil {
			writeError(w, r, err)
			return
		}
	}
	out, err := tx(s, r, func(t pgx.Tx) (*app.ChangeSet, error) {
		return s.svc.ChangeAction(r.Context(), t, p, code, action, comment)
	})
	respond(w, r, 200, out, err)
}

// termReviews 以術語 ID 或域限定編碼查詢獨立與批次審查記錄。
func (s *Server) termReviews(w http.ResponseWriter, r *http.Request) {
	out, err := tx(s, r, func(t pgx.Tx) ([]app.Review, error) {
		id, err := s.svc.ResolveTermRef(r.Context(), t, chi.URLParam(r, "ref"))
		if err != nil {
			return nil, err
		}
		return s.svc.Reviews(r.Context(), t, "term", id)
	})
	respond(w, r, 200, out, err)
}
