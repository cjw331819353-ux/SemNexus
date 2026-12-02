package api

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/cjw331819353-ux/SemNexus/internal/app"
	"github.com/cjw331819353-ux/SemNexus/internal/domain"
)

// termRef 解析 /terms/{ref}；wantAction 為 false 時不允許出現 ":action"。
func termRef(w http.ResponseWriter, r *http.Request, wantAction bool) (int64, string, bool) {
	id, action, ok := parseRef(chi.URLParam(r, "ref"))
	if !ok || (action != "") != wantAction {
		writeProblem(w, r, http.StatusNotFound, "Not Found", "接口不存在")
		return 0, "", false
	}
	return id, action, true
}

// readGovernance 保留明確出現的鍵，讓局部修改、修訂與清單沿用同一組治理欄位。
func readGovernance(b *body) (app.Governance, []string) {
	g := app.Governance{Steward: b.str("steward", false, true, 0, 128), Tags: b.strings("tags", false, nil), Scope: b.object("scope", true),
		ValidFrom: b.str("valid_from", false, true, 0, 10), ValidTo: b.str("valid_to", false, true, 0, 10), ExternalIRI: b.str("external_iri", false, true, 0, 0)}
	if v := b.enum("visibility", false, domain.Visibilities); v != nil {
		g.Visibility = *v
	}
	var keys []string
	for _, k := range []string{"steward", "tags", "scope", "valid_from", "valid_to", "external_iri", "visibility"} {
		if b.has(k) {
			keys = append(keys, k)
		}
	}
	return g, keys
}

// readAlias 校驗一個別名輸入（術語創建時的 aliases[] 與單獨添加別名共用）。
func readAlias(b *body) app.AliasIn {
	in := app.AliasIn{
		Text:         deref(b.str("text", true, false, 1, 256)),
		AliasType:    "slang",
		ScopeDomain:  b.str("scope_domain", false, true, 0, 0),
		ScopeSubject: b.str("scope_subject", false, true, 0, 0),
		Weight:       b.number("weight", 0, 3),
	}
	if v := b.str("locale", false, false, 1, 16); v != nil {
		in.Locale = *v
	}
	in.Clarification = b.str("clarification", false, true, 0, 0)
	if b.has("ambiguous") {
		if v := b.boolean("ambiguous", true); v != nil {
			in.Ambiguous = *v
		}
	}
	if v := b.enum("alias_type", false, domain.AliasTypes); v != nil {
		in.AliasType = *v
	}
	return in
}

// listTerms GET /terms
func (s *Server) listTerms(w http.ResponseWriter, r *http.Request) {
	q := app.TermQuery{
		Domain: r.URL.Query().Get("domain"), Subject: r.URL.Query().Get("subject"),
		Code: r.URL.Query().Get("code"), Q: r.URL.Query().Get("q"),
	}
	var err error
	if q.ModelingKind, err = queryEnum(r, "modeling_kind", []string{"dimension", "qualifier"}); err != nil {
		writeError(w, r, err)
		return
	}
	if q.Core, err = queryBool(r, "core"); err != nil {
		writeError(w, r, err)
		return
	}
	if q.HideGenerated, err = queryBool(r, "hide_generated"); err != nil {
		writeError(w, r, err)
		return
	}
	if q.Visibility, err = queryEnum(r, "visibility", domain.Visibilities); err != nil {
		writeError(w, r, err)
		return
	}
	if q.TermType, err = queryEnum(r, "term_type", domain.TermTypes); err == nil {
		if q.Status, err = queryEnum(r, "status", domain.TermStatus); err == nil {
			if q.Offset, err = queryInt(r, "offset", 0, 0, 1<<31-1); err == nil {
				q.Limit, err = queryInt(r, "limit", 20, 1, 200)
			}
		}
	}
	if err != nil {
		writeError(w, r, err)
		return
	}
	out, err := tx(s, r, func(t pgx.Tx) (*app.TermPage, error) { return s.svc.ListTerms(r.Context(), t, q) })
	respond(w, r, http.StatusOK, out, err)
}

// createTerm POST /terms（writer）
func (s *Server) createTerm(w http.ResponseWriter, r *http.Request) {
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
	in := app.TermCreate{
		Domain:     deref(b.str("domain", true, false, 0, 0)),
		Subject:    b.str("subject", false, true, 0, 0),
		Code:       b.createCode("term", domain.TermCodePattern),
		Name:       deref(b.str("name", true, false, 1, 256)),
		NameEn:     b.str("name_en", false, true, 0, 0),
		TermType:   deref(b.enum("term_type", true, domain.TermTypes)),
		Definition: b.str("definition", false, true, 0, 0),
		Formula:    b.str("formula", false, true, 0, 0),
		Owner:      b.str("owner", false, true, 0, 0),
		Extra:      b.object("extra", false),
		Spec:       b.object("spec", true),
	}
	in.Governance, in.GovernanceKeys = readGovernance(b)
	b.list("aliases", func(_ int, item *body) { in.Aliases = append(in.Aliases, readAlias(item)) })
	if err := b.err(); err != nil {
		writeError(w, r, err)
		return
	}
	out, err := tx(s, r, func(t pgx.Tx) (*app.TermOut, error) { return s.svc.CreateTerm(r.Context(), t, p, in) })
	respond(w, r, http.StatusCreated, out, err)
}

// getTerm GET /terms/{id}
func (s *Server) getTerm(w http.ResponseWriter, r *http.Request) {
	id, _, ok := termRef(w, r, false)
	if !ok {
		return
	}
	// ?release=domain@tag：返回該發布中凍結的快照（M5.2）
	if ref := r.URL.Query().Get("release"); ref != "" {
		out, err := tx(s, r, func(t pgx.Tx) (map[string]any, error) { return s.svc.TermInRelease(r.Context(), t, id, ref) })
		respond(w, r, http.StatusOK, out, err)
		return
	}
	out, err := tx(s, r, func(t pgx.Tx) (*app.TermOut, error) { return s.svc.TermDetail(r.Context(), t, id) })
	respond(w, r, http.StatusOK, out, err)
}

// updateTerm PATCH /terms/{id}（writer）
func (s *Server) updateTerm(w http.ResponseWriter, r *http.Request) {
	id, _, ok := termRef(w, r, false)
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
	in := app.TermPatch{
		SetSubject: b.has("subject"), Subject: b.str("subject", false, true, 0, 0),
		SetName: b.has("name"), Name: b.str("name", false, false, 1, 256),
		SetNameEn: b.has("name_en"), NameEn: b.str("name_en", false, true, 0, 0),
		SetTermType: b.has("term_type"), TermType: b.enum("term_type", false, domain.TermTypes),
		SetDefinition: b.has("definition"), Definition: b.str("definition", false, true, 0, 0),
		SetFormula: b.has("formula"), Formula: b.str("formula", false, true, 0, 0),
		SetOwner: b.has("owner"), Owner: b.str("owner", false, true, 0, 0),
		SetExtra: b.has("extra"), Extra: b.object("extra", false),
		SetSpec: b.has("spec"), Spec: b.object("spec", true),
	}
	in.Governance, in.GovernanceKeys = readGovernance(b)
	note := b.str("change_note", false, true, 0, 2000) // 已發布術語的修訂說明
	if err := b.err(); err != nil {
		writeError(w, r, err)
		return
	}
	out, err := tx(s, r, func(t pgx.Tx) (*app.TermOut, error) { return s.svc.EditTerm(r.Context(), t, p, id, in, note) })
	respond(w, r, http.StatusOK, out, err)
}

// termAction POST /terms/{id}:submit|approve|reject|deprecate|validate
// 路由層：deprecate 需要 reviewer，其餘需要 writer；具體動作所需角色在用例中再校驗。
// validate 只運行元模型校驗、不改狀態，reader 即可調用。
func (s *Server) termAction(w http.ResponseWriter, r *http.Request) {
	id, action, ok := termRef(w, r, true)
	if ok && action == "validate" {
		out, err := tx(s, r, func(t pgx.Tx) (*app.ValidationOut, error) { return s.svc.ValidateTerm(r.Context(), t, id) })
		respond(w, r, http.StatusOK, out, err)
		return
	}
	if !ok || !domain.IsLifecycleAction(action) {
		if ok {
			writeProblem(w, r, http.StatusNotFound, "Not Found", "接口不存在")
		}
		return
	}
	p := principal(r)
	routeRole := "writer"
	if action == "deprecate" {
		routeRole = "reviewer"
	}
	if err := p.Require(routeRole); err != nil {
		writeError(w, r, err)
		return
	}
	var replacedBy *int64
	var comment *string
	if action == "deprecate" || action == "approve" || action == "reject" {
		b, err := readBody(r, true)
		if err != nil {
			writeError(w, r, err)
			return
		}
		comment = b.str("comment", false, true, 0, 2000)
		if action == "deprecate" {
			replacedBy = b.integer("replaced_by", false, true)
		}
		if err := b.err(); err != nil {
			writeError(w, r, err)
			return
		}
	}
	out, err := tx(s, r, func(t pgx.Tx) (*app.TermOut, error) {
		return s.svc.Transition(r.Context(), t, p, id, action, replacedBy, comment)
	})
	respond(w, r, http.StatusOK, out, err)
}

// listAliases GET /terms/{id}/aliases
func (s *Server) listAliases(w http.ResponseWriter, r *http.Request) {
	id, _, ok := termRef(w, r, false)
	if !ok {
		return
	}
	out, err := tx(s, r, func(t pgx.Tx) ([]*app.AliasBindingOut, error) { return s.svc.ListAliases(r.Context(), t, id) })
	respond(w, r, http.StatusOK, out, err)
}

// addAlias POST /terms/{id}/aliases（writer）
func (s *Server) addAlias(w http.ResponseWriter, r *http.Request) {
	id, _, ok := termRef(w, r, false)
	if !ok {
		return
	}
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
	in := readAlias(b)
	if err := b.err(); err != nil {
		writeError(w, r, err)
		return
	}
	out, err := tx(s, r, func(t pgx.Tx) (*app.AliasBindingOut, error) {
		term, err := s.svc.GetTerm(r.Context(), t, id)
		if err != nil {
			return nil, err
		}
		return s.svc.AddAlias(r.Context(), t, p, term, in, "manual", "")
	})
	respond(w, r, http.StatusCreated, out, err)
}

// bindingAction POST /alias-bindings/{id}:approve（reviewer）
func (s *Server) bindingAction(w http.ResponseWriter, r *http.Request) {
	id, action, ok := parseRef(chi.URLParam(r, "ref"))
	if !ok || action != "approve" {
		writeProblem(w, r, http.StatusNotFound, "Not Found", "接口不存在")
		return
	}
	p := principal(r)
	if err := p.Require("reviewer"); err != nil {
		writeError(w, r, err)
		return
	}
	out, err := tx(s, r, func(t pgx.Tx) (*app.AliasBindingOut, error) { return s.svc.ApproveBinding(r.Context(), t, p, id) })
	respond(w, r, http.StatusOK, out, err)
}

// deleteBinding DELETE /alias-bindings/{id}（writer）
func (s *Server) deleteBinding(w http.ResponseWriter, r *http.Request) {
	id, action, ok := parseRef(chi.URLParam(r, "ref"))
	if !ok || action != "" {
		writeProblem(w, r, http.StatusNotFound, "Not Found", "接口不存在")
		return
	}
	p := principal(r)
	if err := p.Require("writer"); err != nil {
		writeError(w, r, err)
		return
	}
	_, err := tx(s, r, func(t pgx.Tx) (struct{}, error) { return struct{}{}, s.svc.DeleteBinding(r.Context(), t, p, id) })
	respondNoContent(w, r, err)
}

// ---------------- 建議 / 反饋 ----------------

// createSuggestion POST /suggestions（reader 即可提交，需審核才生效）
func (s *Server) createSuggestion(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if err := p.Require("reader"); err != nil {
		writeError(w, r, err)
		return
	}
	b, err := readBody(r, false)
	if err != nil {
		writeError(w, r, err)
		return
	}
	in := app.SuggestionIn{
		Alias: deref(b.str("alias", true, false, 1, 256)), Domain: b.str("domain", false, true, 0, 0),
		AliasType: "slang", Reason: b.str("reason", false, true, 0, 0), Source: "api",
	}
	if v := b.integer("term_id", true, false); v != nil {
		in.TermID = *v
	}
	if v := b.enum("alias_type", false, domain.AliasTypes); v != nil {
		in.AliasType = *v
	}
	if v := b.str("source", false, false, 0, 0); v != nil {
		in.Source = *v
	}
	if err := b.err(); err != nil {
		writeError(w, r, err)
		return
	}
	out, err := tx(s, r, func(t pgx.Tx) (*app.SuggestionOut, error) { return s.svc.CreateSuggestion(r.Context(), t, p, in) })
	respond(w, r, http.StatusCreated, out, err)
}

// listSuggestions GET /suggestions?status=pending（writer）
func (s *Server) listSuggestions(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if err := p.Require("writer"); err != nil {
		writeError(w, r, err)
		return
	}
	status := "pending"
	if v, ok := r.URL.Query()["status"]; ok {
		status = v[0]
	}
	offset, err := queryInt(r, "offset", 0, 0, 1<<31-1)
	if err != nil {
		writeError(w, r, err)
		return
	}
	limit, err := queryInt(r, "limit", 50, 1, 200)
	if err != nil {
		writeError(w, r, err)
		return
	}
	out, err := tx(s, r, func(t pgx.Tx) ([]*app.SuggestionOut, error) {
		return s.svc.ListSuggestions(r.Context(), t, status, offset, limit)
	})
	respond(w, r, http.StatusOK, out, err)
}

// suggestionAction POST /suggestions/{id}:accept|reject（reviewer）
func (s *Server) suggestionAction(w http.ResponseWriter, r *http.Request) {
	id, action, ok := parseRef(chi.URLParam(r, "ref"))
	if !ok || (action != "accept" && action != "reject") {
		writeProblem(w, r, http.StatusNotFound, "Not Found", "接口不存在")
		return
	}
	p := principal(r)
	if err := p.Require("reviewer"); err != nil {
		writeError(w, r, err)
		return
	}
	out, err := tx(s, r, func(t pgx.Tx) (*app.SuggestionOut, error) {
		return s.svc.ReviewSuggestion(r.Context(), t, p, id, action == "accept")
	})
	respond(w, r, http.StatusOK, out, err)
}

// submitFeedback POST /feedback（reader）
func (s *Server) submitFeedback(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if err := p.Require("reader"); err != nil {
		writeError(w, r, err)
		return
	}
	b, err := readBody(r, false)
	if err != nil {
		writeError(w, r, err)
		return
	}
	var in app.FeedbackIn
	if q := b.str("query_id", true, false, 0, 0); q != nil {
		if in.QueryID, err = uuid.Parse(*q); err != nil {
			b.fail("query_id", "必須是 UUID")
		}
	}
	if v := b.integer("entity_index", false, true); v != nil {
		in.EntityIndex = ptrInt(int(*v))
	}
	if v := b.boolean("accepted", true); v != nil {
		in.Accepted = *v
	}
	in.CorrectTermID = b.integer("correct_term_id", false, true)
	in.Comment = b.str("comment", false, true, 0, 0)
	if err := b.err(); err != nil {
		writeError(w, r, err)
		return
	}
	out, err := tx(s, r, func(t pgx.Tx) (*app.FeedbackOut, error) { return s.svc.SubmitFeedback(r.Context(), t, p, in) })
	respond(w, r, http.StatusCreated, out, err)
}
