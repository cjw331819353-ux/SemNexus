package api

// 統一語義元模型（M5.1）：語義關係、實體關係、實體模型。
// 術語的結構化定義 spec 隨 /terms 的創建 / 修改 / 讀取一起處理（handlers_terms.go），
// 這裡只處理獨立的關係資源。角色：讀 reader；寫 writer。

import (
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	"github.com/cjw331819353-ux/SemNexus/internal/app"
	"github.com/cjw331819353-ux/SemNexus/internal/domain"
)

// value 讀取任意 JSON 值（術語引用可以是 id、編碼或對象）；缺省與 null 返回 nil。
func (b *body) value(key string, required bool) any {
	if !b.has(key) || b.isNull(key) {
		if required {
			b.fail(key, "必填")
		}
		return nil
	}
	var v any
	if err := json.Unmarshal(b.m[key], &v); err != nil {
		b.fail(key, "無法解析")
		return nil
	}
	return v
}

// readJoinKeys 讀取關聯鍵數組 [{from, to}]。
func readJoinKeys(b *body, required bool) []app.JoinKeyIn {
	keys := []app.JoinKeyIn{}
	if required && (!b.has("join_keys") || b.isNull("join_keys")) {
		b.fail("join_keys", "必填")
	}
	b.list("join_keys", func(_ int, item *body) {
		keys = append(keys, app.JoinKeyIn{From: item.value("from", true), To: item.value("to", true)})
	})
	return keys
}

// listTermRelations GET /terms/{id}/relations
func (s *Server) listTermRelations(w http.ResponseWriter, r *http.Request) {
	id, _, ok := termRef(w, r, false)
	if !ok {
		return
	}
	out, err := tx(s, r, func(t pgx.Tx) ([]*app.TermRelationOut, error) {
		return s.svc.ListTermRelations(r.Context(), t, id)
	})
	respond(w, r, http.StatusOK, out, err)
}

// addTermRelation POST /terms/{id}/relations（writer）
func (s *Server) addTermRelation(w http.ResponseWriter, r *http.Request) {
	id, _, ok := termRef(w, r, false)
	if !ok {
		return
	}
	p, ok := requireRole(w, r, "writer")
	if !ok {
		return
	}
	b, err := readBody(r, false)
	if err != nil {
		writeError(w, r, err)
		return
	}
	in := app.TermRelationIn{
		To:      b.value("to", true),
		RelType: deref(b.enum("rel_type", true, domain.RelationTypes)),
		Props:   b.object("props", true),
	}
	if err := b.err(); err != nil {
		writeError(w, r, err)
		return
	}
	out, err := tx(s, r, func(t pgx.Tx) (*app.TermRelationOut, error) {
		return s.svc.AddTermRelation(r.Context(), t, p, id, in)
	})
	respond(w, r, http.StatusCreated, out, err)
}

// deleteTermRelation DELETE /term-relations/{id}（writer）
func (s *Server) deleteTermRelation(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	p, ok := requireRole(w, r, "writer")
	if !ok {
		return
	}
	_, err := tx(s, r, func(t pgx.Tx) (struct{}, error) {
		return struct{}{}, s.svc.DeleteTermRelation(r.Context(), t, p, id)
	})
	respondNoContent(w, r, err)
}

// listEntityRelations GET /entity-relations?entity=<id|domain:code>
func (s *Server) listEntityRelations(w http.ResponseWriter, r *http.Request) {
	entity := r.URL.Query().Get("entity")
	out, err := tx(s, r, func(t pgx.Tx) ([]*app.EntityRelationOut, error) {
		return s.svc.ListEntityRelations(r.Context(), t, entity)
	})
	respond(w, r, http.StatusOK, out, err)
}

// createEntityRelation POST /entity-relations（writer）
func (s *Server) createEntityRelation(w http.ResponseWriter, r *http.Request) {
	p, ok := requireRole(w, r, "writer")
	if !ok {
		return
	}
	b, err := readBody(r, false)
	if err != nil {
		writeError(w, r, err)
		return
	}
	in := app.EntityRelationIn{
		Domain:      deref(b.str("domain", false, true, 0, 0)),
		From:        b.value("from", true),
		To:          b.value("to", true),
		Name:        b.pattern("name", true, domain.CodePattern),
		Cardinality: b.enum("cardinality", true, domain.Cardinalities),
		JoinKeys:    readJoinKeys(b, true),
		Description: b.str("description", false, true, 0, 0),
	}
	if err := b.err(); err != nil {
		writeError(w, r, err)
		return
	}
	out, err := tx(s, r, func(t pgx.Tx) (*app.EntityRelationOut, error) {
		return s.svc.CreateEntityRelation(r.Context(), t, p, in)
	})
	respond(w, r, http.StatusCreated, out, err)
}

// updateEntityRelation PATCH /entity-relations/{id}（writer）：可改 name、cardinality、join_keys、description。
func (s *Server) updateEntityRelation(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	p, ok := requireRole(w, r, "writer")
	if !ok {
		return
	}
	b, err := readBody(r, true)
	if err != nil {
		writeError(w, r, err)
		return
	}
	for _, k := range []string{"from", "to"} {
		if b.has(k) {
			b.fail(k, "關係兩端的實體不能修改，請刪除後重建")
		}
	}
	in := app.EntityRelationIn{
		Domain:         deref(b.str("domain", false, true, 0, 0)),
		Name:           b.pattern("name", false, domain.CodePattern),
		Cardinality:    b.enum("cardinality", false, domain.Cardinalities),
		SetJoinKeys:    b.has("join_keys"),
		SetDescription: b.has("description"),
		Description:    b.str("description", false, true, 0, 0),
	}
	if in.SetJoinKeys {
		in.JoinKeys = readJoinKeys(b, true)
	}
	if err := b.err(); err != nil {
		writeError(w, r, err)
		return
	}
	out, err := tx(s, r, func(t pgx.Tx) (*app.EntityRelationOut, error) {
		return s.svc.UpdateEntityRelation(r.Context(), t, p, id, in)
	})
	respond(w, r, http.StatusOK, out, err)
}

// deleteEntityRelation DELETE /entity-relations/{id}（writer）
func (s *Server) deleteEntityRelation(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	p, ok := requireRole(w, r, "writer")
	if !ok {
		return
	}
	_, err := tx(s, r, func(t pgx.Tx) (struct{}, error) {
		return struct{}{}, s.svc.DeleteEntityRelation(r.Context(), t, p, id)
	})
	respondNoContent(w, r, err)
}

// entityModel GET /entities/{ref}/model（ref 為術語 id 或 domain:code）
func (s *Server) entityModel(w http.ResponseWriter, r *http.Request) {
	ref := chi.URLParam(r, "ref")
	out, err := tx(s, r, func(t pgx.Tx) (*app.EntityModelOut, error) { return s.svc.EntityModel(r.Context(), t, ref) })
	respond(w, r, http.StatusOK, out, err)
}
