package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	"github.com/cjw331819353-ux/SemNexus/internal/app"
	"github.com/cjw331819353-ux/SemNexus/internal/domain"
)

// ---------------- 簡化建模（docs/14） ----------------

// modelingRef decodes a single route segment after chi has matched it. Qualified catalog
// references sent by browsers can contain an escaped colon or an encoded OpenAPI operation path.
func modelingRef(r *http.Request) string {
	ref := chi.URLParam(r, "ref")
	if r.URL.RawPath != "" {
		if decoded, err := url.PathUnescape(ref); err == nil {
			return decoded
		}
	}
	return ref
}

// profileParam 讀取 profile 查詢參數，缺省為 true：推導結果預設附帶抽樣佐證。
func profileParam(r *http.Request) (bool, error) {
	if !r.URL.Query().Has("profile") {
		return true, nil
	}
	return queryBool(r, "profile")
}

// datasetInference GET /modeling/datasets/{ref}/inference（writer）：
// 推導數據集作為業務對象主表時的欄位類型、主鍵、時間候選與實體形態。
// 需要 writer 是因為抽樣會在來源數據庫上執行查詢。
func (s *Server) datasetInference(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireRole(w, r, "writer"); !ok {
		return
	}
	profile, err := profileParam(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	ref := modelingRef(r)
	out, err := tx(s, r, func(t pgx.Tx) (*app.DatasetInference, error) { return s.svc.InferDataset(r.Context(), t, ref, profile) })
	respond(w, r, http.StatusOK, out, err)
}

// relationSuggestions GET /modeling/entities/{ref}/relation-suggestions（writer）：
// 依命名規則與抽樣列出業務對象雙向的關係建議；只讀，不建立關係也不寫證據。
func (s *Server) relationSuggestions(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireRole(w, r, "writer"); !ok {
		return
	}
	profile, err := profileParam(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	ref := modelingRef(r)
	out, err := tx(s, r, func(t pgx.Tx) (*app.RelationSuggestions, error) {
		return s.svc.SuggestRelations(r.Context(), t, ref, profile)
	})
	respond(w, r, http.StatusOK, out, err)
}

// readSimpleItem expands aggregation shortcuts before decoding the same strict structure for forms and manifests.
func readSimpleItem(b *body, group string) (app.ModelingItem, error) {
	var it app.ModelingItem
	if group == "metrics" {
		for _, agg := range domain.Aggregations {
			if raw, ok := b.m[agg]; ok {
				if b.has("aggregation") || b.has("column") {
					return it, domain.Invalid("聚合只能指定一次")
				}
				b.m["aggregation"], _ = json.Marshal(agg)
				b.m["column"] = raw
				delete(b.m, agg)
			}
		}
		if period, ok := b.m["period"]; ok {
			if b.has("time_period") {
				return it, domain.Invalid("週期重複")
			}
			b.m["time_period"] = period
			delete(b.m, "period")
		}
	}
	raw, err := json.Marshal(b.m)
	if err != nil {
		return it, err
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err = d.Decode(&it); err != nil {
		return it, domain.Invalid("建模輸入有誤：%v", err)
	}
	if it.ChangeSet != "" && !domain.CodePattern.MatchString(it.ChangeSet) {
		return it, domain.Invalid("變更集編碼無效")
	}
	return it, b.err()
}

// writeModeling routes all six short forms through the same atomic preview and change-set workflow.
func (s *Server) writeModeling(group string) http.HandlerFunc {
	if group == "relation-suggestions:accept" {
		group = "relations"
	}
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := requireRole(w, r, "writer")
		if !ok {
			return
		}
		dry, err := queryBool(r, "dry_run")
		if err != nil {
			writeError(w, r, err)
			return
		}
		b, err := readBody(r, false)
		if err != nil {
			writeError(w, r, err)
			return
		}
		it, err := readSimpleItem(b, group)
		if err != nil {
			writeError(w, r, err)
			return
		}
		out, err := tx(s, r, func(t pgx.Tx) (*app.ModelingOut, error) {
			dom, err := s.svc.ModelingDomain(r.Context(), t, it)
			if err != nil {
				return nil, err
			}
			code := r.URL.Query().Get("change_set")
			if code == "" {
				code = it.ChangeSet
			}
			groups := map[string][]app.ModelingItem{group: {it}}
			if group != "relations" && len(it.Suggestions) > 0 {
				groups["relations"] = []app.ModelingItem{{Suggestions: it.Suggestions}}
			}
			return s.svc.RunModeling(r.Context(), t, p, app.ModelingBatch{ModelImport: app.ModelImport{Domain: dom, ChangeSet: code}, Groups: groups}, dry)
		})
		status := 200
		if out != nil && out.Report != nil && out.Report.Errors > 0 && !dry {
			status = 422
		}
		respond(w, r, status, out, err)
	}
}

// parseSimpleManifest keeps expert v2 sections intact while expanding the shorter physical-field notation.
func parseSimpleManifest(b *body) (app.ModelingBatch, error) {
	dom := deref(b.pattern("domain", true, domain.CodePattern))
	req := app.ModelingBatch{Manifest: true, ModelImport: app.ModelImport{Version: 2, Domain: dom}, Groups: map[string][]app.ModelingItem{}}
	legacy := &body{m: map[string]json.RawMessage{"domain": b.m["domain"], "version": json.RawMessage("2")}}
	for _, k := range []string{"entities", "attributes", "time_expressions", "rules", "models", "hierarchies", "concepts", "dim_values", "term_relations", "entity_relations", "bindings"} {
		if v, ok := b.m[k]; ok {
			legacy.m[k] = v
			delete(b.m, k)
		}
	}
	var expertMetrics, extraAttrs []map[string]any
	var extraBind []app.ManifestBinding
	for _, entry := range []struct{ key, group string }{{"objects", "entities"}, {"dimensions", "dimensions"}, {"qualifiers", "qualifiers"}, {"metrics", "metrics"}} {
		b.list(entry.key, func(_ int, row *body) {
			if entry.key == "metrics" && row.has("kind") {
				var v map[string]any
				raw, _ := json.Marshal(row.m)
				_ = json.Unmarshal(raw, &v)
				expertMetrics = append(expertMetrics, v)
				return
			}
			if entry.key == "objects" && row.has("fields") {
				owner := deref(row.pattern("code", true, domain.TermCodePattern))
				dataset := deref(row.str("table", true, false, 1, 512))
				row.list("fields", func(_ int, attr *body) {
					field := deref(attr.str("column", true, false, 1, 256))
					code := field
					if attr.has("code") {
						code = deref(attr.str("code", true, false, 1, 128))
					}
					code = owner + "." + code
					kind := deref(attr.enum("kind", true, domain.AttributeKinds))
					role := map[string]string{"identifier": "key", "measure": "metric", "dimension": "dimension", "time": "dimension", "descriptive": "filter"}[kind]
					if attr.has("role") {
						role = deref(attr.enum("role", true, domain.BindingRoles))
					}
					delete(attr.m, "column")
					delete(attr.m, "role")
					m := map[string]any{}
					for k := range attr.m {
						m[k] = attr.value(k, false)
					}
					m["code"] = code
					m["entity"] = owner
					extraAttrs = append(extraAttrs, m)
					extraBind = append(extraBind, app.ManifestBinding{Term: dom + "/" + code, Dataset: dataset, Field: field, Role: &role})
				})
				delete(row.m, "fields")
			}
			it, err := readSimpleItem(row, entry.group)
			if err != nil {
				row.fail(entry.key, "%v", err)
				return
			}
			if it.Domain != "" && it.Domain != dom {
				row.fail(entry.key, "引用必須在清單業務域內")
				return
			}
			req.Groups[entry.group] = append(req.Groups[entry.group], it)
		})
	}
	if len(expertMetrics) > 0 {
		legacy.m["metrics"], _ = json.Marshal(expertMetrics)
	}
	if len(extraAttrs) > 0 {
		var rows []map[string]any
		if raw := legacy.m["attributes"]; raw != nil {
			if err := json.Unmarshal(raw, &rows); err != nil {
				return req, domain.Invalid("attributes 必須為清單")
			}
		}
		legacy.m["attributes"], _ = json.Marshal(append(rows, extraAttrs...))
	}
	if len(legacy.m) > 2 {
		in, err := parseModelImport(legacy)
		if err != nil {
			return req, err
		}
		req.ModelImport = in
	}
	req.Bindings = append(req.Bindings, extraBind...)
	if b.has("relations") {
		switch raw := b.value("relations", true).(type) {
		case string:
			if raw != "auto" {
				return req, domain.Invalid("relations 需要 auto 或明確清單")
			}
			req.AutoRelations = true
		case []any:
			var sel []app.SelectedRelation
			for _, v := range raw {
				var r app.SelectedRelation
				if s, ok := v.(string); ok {
					left, to, ok := strings.Cut(s, "->")
					left = strings.TrimSpace(left)
					i := strings.LastIndex(left, ".")
					if !ok || i < 1 {
						return req, domain.Invalid("關係寫法為 entity.column -> entity")
					}
					r = app.SelectedRelation{From: left[:i], FromColumn: left[i+1:], To: strings.TrimSpace(to), Confirm: true}
				} else {
					data, _ := json.Marshal(v)
					if err := json.Unmarshal(data, &r); err != nil {
						return req, domain.Invalid("無效的關係選擇")
					}
				}
				sel = append(sel, r)
			}
			if len(sel) > 0 {
				req.Groups["relations"] = []app.ModelingItem{{Suggestions: sel}}
			}
		default:
			return req, domain.Invalid("relations 必須為 auto 或清單")
		}
	}
	for key := range b.m {
		if !slices.Contains([]string{"version", "domain", "objects", "metrics", "dimensions", "qualifiers", "relations"}, key) {
			b.fail(key, "未知的 v3 清單段落")
		}
	}
	seen := map[string]bool{}
	n := len(req.Relations) + len(req.Bindings) + len(req.TermRelations)
	for _, t := range req.Terms {
		seen[t.Code] = true
		n++
	}
	for group, items := range req.Groups {
		n += len(items)
		for _, it := range items {
			if group == "relations" {
				continue
			}
			key := it.Code
			if key == "" {
				key = group + " " + it.Name
			}
			if seen[key] {
				return req, domain.Invalid("清單重複宣告 %s", key)
			}
			seen[key] = true
		}
	}
	if n < 1 || n > 5000 {
		b.fail("清單", "需要 1 至 5000 個項目")
	}
	return req, b.err()
}

// importSimpleManifest returns the expanded v2 document alongside normal import accounting.
// Decisions and validation failures leave the whole manifest unapplied.
func (s *Server) importSimpleManifest(w http.ResponseWriter, r *http.Request, p domain.Principal, b *body, dry bool) {
	req, err := parseSimpleManifest(b)
	if err != nil {
		writeError(w, r, err)
		return
	}
	req.ChangeSet = r.URL.Query().Get("change_set")
	out, err := tx(s, r, func(t pgx.Tx) (*app.ModelingOut, error) { return s.svc.RunModeling(r.Context(), t, p, req, dry) })
	if err != nil {
		writeError(w, r, err)
		return
	}
	report := out.Report
	if report == nil {
		report = &app.ModelImportOut{DryRun: dry, Questions: out.Questions, Errors: 1, Detail: "清單需要回答建模問題", Items: []app.ModelImportItem{}}
	}
	report.Expanded = out.Expanded
	status := 200
	if !dry && report.Errors > 0 {
		status = 422
	}
	respond(w, r, status, report, nil)
}

// columnSamples shows a small, read-only value preview for the active field selector.
func (s *Server) columnSamples(w http.ResponseWriter, r *http.Request) {
	p, ok := requireRole(w, r, "writer")
	if !ok {
		return
	}
	out, err := tx(s, r, func(tx pgx.Tx) ([]app.ModelSample, error) {
		return s.svc.ModelColumnSamples(r.Context(), tx, p, modelingRef(r), r.URL.Query().Get("column"))
	})
	respond(w, r, 200, out, err)
}
