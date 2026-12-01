package api

// 統一語義元模型（M5.1）：語義關係、實體關係、實體模型。
// 術語的結構化定義 spec 隨 /terms 的創建 / 修改 / 讀取一起處理（handlers_terms.go），
// 這裡只處理獨立的關係資源。角色：讀 reader；寫 writer。

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"gopkg.in/yaml.v3"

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

// readRelationRoles 保留可清除的標籤與明確給定的 optional，供 REST 與清單共用。
func readRelationRoles(b *body, in *app.EntityRelationIn) {
	in.FromRole = b.str("from_role", false, true, 0, 64)
	in.ToRole = b.str("to_role", false, true, 0, 64)
	in.Label = b.str("label", false, true, 0, 128)
	in.InverseLabel = b.str("inverse_label", false, true, 0, 128)
	if b.has("optional") {
		in.Optional = b.boolean("optional", true)
	}
	for _, k := range []string{"from_role", "to_role", "label", "inverse_label", "optional"} {
		if b.has(k) {
			in.RoleKeys = append(in.RoleKeys, k)
		}
	}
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
	readRelationRoles(b, &in)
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
	readRelationRoles(b, &in)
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
	published, err := queryBool(r, "published_only")
	if err != nil {
		writeError(w, r, err)
		return
	}
	out, err := tx(s, r, func(t pgx.Tx) (*app.EntityModelOut, error) {
		if release := r.URL.Query().Get("release"); release != "" {
			return s.svc.EntityModelAtRelease(r.Context(), t, ref, release)
		}
		return s.svc.EntityModel(r.Context(), t, ref, published)
	})
	respond(w, r, http.StatusOK, out, err)
}

// ---------------- 版本與發布（M5.2） ----------------

// getRevision GET /terms/{id}/revision：待審修訂、差異與預覽
func (s *Server) getRevision(w http.ResponseWriter, r *http.Request) {
	id, _, ok := termRef(w, r, false)
	if !ok {
		return
	}
	p := principal(r)
	out, err := tx(s, r, func(t pgx.Tx) (*app.RevisionOut, error) { return s.svc.GetRevision(r.Context(), t, p, id) })
	respond(w, r, http.StatusOK, out, err)
}

// discardRevision DELETE /terms/{id}/revision（writer）
func (s *Server) discardRevision(w http.ResponseWriter, r *http.Request) {
	id, _, ok := termRef(w, r, false)
	if !ok {
		return
	}
	p, ok := requireRole(w, r, "writer")
	if !ok {
		return
	}
	_, err := tx(s, r, func(t pgx.Tx) (struct{}, error) { return struct{}{}, s.svc.DiscardRevision(r.Context(), t, p, id) })
	respondNoContent(w, r, err)
}

// listVersions GET /terms/{id}/versions
func (s *Server) listVersions(w http.ResponseWriter, r *http.Request) {
	id, _, ok := termRef(w, r, false)
	if !ok {
		return
	}
	out, err := tx(s, r, func(t pgx.Tx) ([]app.VersionBrief, error) { return s.svc.ListVersions(r.Context(), t, id) })
	respond(w, r, http.StatusOK, out, err)
}

// versionParam 解析路徑中的版本號。
func versionParam(w http.ResponseWriter, r *http.Request) (int, bool) {
	v, ok := pathID(w, r, "version")
	return int(v), ok
}

// getVersion GET /terms/{id}/versions/{version}
func (s *Server) getVersion(w http.ResponseWriter, r *http.Request) {
	id, _, ok := termRef(w, r, false)
	if !ok {
		return
	}
	v, ok := versionParam(w, r)
	if !ok {
		return
	}
	out, err := tx(s, r, func(t pgx.Tx) (*app.VersionOut, error) { return s.svc.GetVersion(r.Context(), t, id, v) })
	respond(w, r, http.StatusOK, out, err)
}

// diffVersions GET /terms/{id}/versions/{version}/diff?to=（缺省為最新版本）
func (s *Server) diffVersions(w http.ResponseWriter, r *http.Request) {
	id, _, ok := termRef(w, r, false)
	if !ok {
		return
	}
	v, ok := versionParam(w, r)
	if !ok {
		return
	}
	to, err := queryInt(r, "to", 0, 1, 1<<31-1)
	if err != nil {
		writeError(w, r, err)
		return
	}
	out, err := tx(s, r, func(t pgx.Tx) (*app.VersionDiffOut, error) { return s.svc.DiffVersions(r.Context(), t, id, v, to) })
	respond(w, r, http.StatusOK, out, err)
}

// lineage GET /terms/{id}/lineage?direction=up|down|both&depth=1..10
func (s *Server) lineage(w http.ResponseWriter, r *http.Request) {
	id, _, ok := termRef(w, r, false)
	if !ok {
		return
	}
	direction, err := queryEnum(r, "direction", []string{"up", "down", "both"})
	if err != nil {
		writeError(w, r, err)
		return
	}
	if direction == "" {
		direction = "both"
	}
	depth, err := queryInt(r, "depth", 3, 1, 10)
	if err != nil {
		writeError(w, r, err)
		return
	}
	out, err := tx(s, r, func(t pgx.Tx) (*app.LineageOut, error) { return s.svc.Lineage(r.Context(), t, id, direction, depth) })
	respond(w, r, http.StatusOK, out, err)
}

// listReleases GET /domains/{code}/releases
func (s *Server) listReleases(w http.ResponseWriter, r *http.Request) {
	code := chi.URLParam(r, "code")
	out, err := tx(s, r, func(t pgx.Tx) ([]*app.ReleaseOut, error) { return s.svc.ListReleases(r.Context(), t, code) })
	respond(w, r, http.StatusOK, out, err)
}

// createRelease POST /domains/{code}/releases（reviewer）：{tag, notes}
func (s *Server) createRelease(w http.ResponseWriter, r *http.Request) {
	p, ok := requireRole(w, r, "reviewer")
	if !ok {
		return
	}
	b, err := readBody(r, false)
	if err != nil {
		writeError(w, r, err)
		return
	}
	tag := b.pattern("tag", true, app.ReleaseTagPattern)
	notes := b.str("notes", false, true, 0, 2000)
	if err := b.err(); err != nil {
		writeError(w, r, err)
		return
	}
	code := chi.URLParam(r, "code")
	dry, e := queryBool(r, "dry_run")
	if e != nil {
		writeError(w, r, e)
		return
	}
	if dry {
		strict, e := queryBool(r, "strict")
		if e != nil {
			writeError(w, r, e)
			return
		}
		out, e := tx(s, r, func(t pgx.Tx) (map[string]any, error) {
			return s.svc.PreviewRelease(r.Context(), t, p, code, *tag, notes, strict)
		})
		respond(w, r, 200, out, e)
		return
	}
	out, err := tx(s, r, func(t pgx.Tx) (*app.ReleaseDetailOut, error) {
		strict, e := queryBool(r, "strict")
		if e != nil {
			return nil, e
		}
		v, e := s.svc.CreateRelease(r.Context(), t, p, code, *tag, notes)
		if e == nil && strict {
			e = s.svc.CheckStrictRelease(r.Context(), t, v)
		}
		return v, e
	})
	respond(w, r, http.StatusCreated, out, err)
}

// getRelease GET /domains/{code}/releases/{tag}
func (s *Server) getRelease(w http.ResponseWriter, r *http.Request) {
	code, tag := chi.URLParam(r, "code"), chi.URLParam(r, "tag")
	out, err := tx(s, r, func(t pgx.Tx) (*app.ReleaseDetailOut, error) { return s.svc.GetRelease(r.Context(), t, code, tag) })
	respond(w, r, http.StatusOK, out, err)
}

// releaseAction POST /domains/{code}/releases/{tag}:retire（reviewer）
func (s *Server) releaseAction(w http.ResponseWriter, r *http.Request) {
	tag, action, _ := strings.Cut(chi.URLParam(r, "tag"), ":")
	if action != "retire" && action != "activate" {
		writeProblem(w, r, http.StatusNotFound, "Not Found", "接口不存在")
		return
	}
	p, ok := requireRole(w, r, "reviewer")
	if !ok {
		return
	}
	code := chi.URLParam(r, "code")
	out, err := tx(s, r, func(t pgx.Tx) (*app.ReleaseDetailOut, error) {
		if action == "activate" {
			b, e := readBody(r, true)
			if e != nil {
				return nil, e
			}
			comment := b.str("comment", false, true, 0, 2000)
			if e = b.err(); e != nil {
				return nil, e
			}
			return s.svc.ActivateRelease(r.Context(), t, p, code, tag, comment)
		}
		return s.svc.RetireRelease(r.Context(), t, p, code, tag)
	})
	respond(w, r, http.StatusOK, out, err)
}

// diffReleases GET /domains/{code}/releases/{tag}/diff?from=<tag>（缺省為上一次發布）
func (s *Server) diffReleases(w http.ResponseWriter, r *http.Request) {
	code, tag, from := chi.URLParam(r, "code"), chi.URLParam(r, "tag"), r.URL.Query().Get("from")
	out, err := tx(s, r, func(t pgx.Tx) (*app.ReleaseDiffOut, error) {
		return s.svc.DiffReleases(r.Context(), t, code, tag, from)
	})
	respond(w, r, http.StatusOK, out, err)
}

// releaseManifest GET /domains/{code}/releases/{tag}/manifest?format=yaml|json（缺省 yaml）
func (s *Server) releaseManifest(w http.ResponseWriter, r *http.Request) {
	format, err := queryEnum(r, "format", []string{"yaml", "json"})
	if err != nil {
		writeError(w, r, err)
		return
	}
	code, tag := chi.URLParam(r, "code"), chi.URLParam(r, "tag")
	out, err := tx(s, r, func(t pgx.Tx) (*app.ManifestOut, error) { return s.svc.Manifest(r.Context(), t, code, tag) })
	if err != nil || format == "json" {
		respond(w, r, http.StatusOK, out, err)
		return
	}
	// YAML：先轉成通用結構（保留 JSON 字段名與嵌套快照），再編碼
	raw, err := json.Marshal(out)
	if err != nil {
		writeError(w, r, err)
		return
	}
	var generic any
	if err := json.Unmarshal(raw, &generic); err != nil {
		writeError(w, r, err)
		return
	}
	body, err := yaml.Marshal(generic)
	if err != nil {
		writeError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+code+"@"+tag+`.yaml"`)
	_, _ = w.Write(body)
}

// semanticModel 讀取指定發布的角色矩陣，傳入分析四項參數時一併校驗可用組合。
func (s *Server) semanticModel(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	out, err := tx(s, r, func(t pgx.Tx) (map[string]any, error) {
		return s.svc.SemanticModel(r.Context(), t, chi.URLParam(r, "ref"), q.Get("release"), q.Get("metric"), q.Get("role"), q.Get("dimension"), q.Get("operation"))
	})
	respond(w, r, 200, out, err)
}

// explainRule 讀取指定發布的決策表，parameters 查詢參數可提供 JSON 格式的覆寫值。
func (s *Server) explainRule(w http.ResponseWriter, r *http.Request) {
	var params map[string]any
	if raw := r.URL.Query().Get("parameters"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &params); err != nil {
			writeError(w, r, domain.Invalid("parameters 必須是 JSON 對象"))
			return
		}
	}
	out, err := tx(s, r, func(t pgx.Tx) (map[string]any, error) {
		return s.svc.ExplainRule(r.Context(), t, chi.URLParam(r, "ref"), r.URL.Query().Get("release"), params)
	})
	respond(w, r, http.StatusOK, out, err)
}

// explainMetric 展開一個指標及其度量、規則、時間與公式依賴。
func (s *Server) explainMetric(w http.ResponseWriter, r *http.Request) {
	out, err := tx(s, r, func(t pgx.Tx) (map[string]any, error) {
		return s.svc.ExplainMetric(r.Context(), t, chi.URLParam(r, "ref"), r.URL.Query().Get("release"))
	})
	respond(w, r, http.StatusOK, out, err)
}
