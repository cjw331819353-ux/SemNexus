package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"gopkg.in/yaml.v3"

	"github.com/cjw331819353-ux/SemNexus/internal/app"
	"github.com/cjw331819353-ux/SemNexus/internal/domain"
)

// 數據綁定層（M3）：數據源、同步、數據集、術語綁定、映射清單、術語上下文。
// 角色：讀 reader；數據源增刪改 admin；測試連接 / 同步 / 數據集與綁定寫入 / 清單導入 writer。

// requireRole 校驗角色，失敗時直接寫出錯誤並返回 false。
func requireRole(w http.ResponseWriter, r *http.Request, role string) (domain.Principal, bool) {
	p := principal(r)
	if err := p.Require(role); err != nil {
		writeError(w, r, err)
		return p, false
	}
	return p, true
}

// pathID 解析數字路徑參數；非數字按「接口不存在」處理（與 Python 的 int 路徑參數一致）。
func pathID(w http.ResponseWriter, r *http.Request, key string) (int64, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, key), 10, 64)
	if err != nil || id <= 0 {
		writeProblem(w, r, http.StatusNotFound, "Not Found", "接口不存在")
		return 0, false
	}
	return id, true
}

// ---------------- 數據源 ----------------

// listSources GET /datasources
func (s *Server) listSources(w http.ResponseWriter, r *http.Request) {
	out, err := tx(s, r, func(t pgx.Tx) ([]*app.DataSourceOut, error) { return s.svc.ListSources(r.Context(), t) })
	respond(w, r, http.StatusOK, out, err)
}

// createSource POST /datasources（admin）
func (s *Server) createSource(w http.ResponseWriter, r *http.Request) {
	p, ok := requireRole(w, r, "admin")
	if !ok {
		return
	}
	b, err := readBody(r, false)
	if err != nil {
		writeError(w, r, err)
		return
	}
	in := app.DataSourceCreate{
		Code: b.createCode("source", domain.CodePattern), Name: deref(b.str("name", true, false, 1, 128)),
		Kind: deref(b.enum("kind", true, domain.SourceKinds)), Description: b.str("description", false, true, 0, 0),
		Domain: b.str("domain", false, true, 0, 0), Config: b.object("config", false),
		CredentialRef: b.str("credential_ref", false, true, 0, 0),
	}
	if v := b.integer("sync_interval_minutes", false, true); v != nil {
		if *v < 5 {
			b.fail("sync_interval_minutes", "不能小於 5")
		}
		in.SyncIntervalMinutes = ptrInt(int(*v))
	}
	if err := b.err(); err != nil {
		writeError(w, r, err)
		return
	}
	out, err := tx(s, r, func(t pgx.Tx) (*app.DataSourceOut, error) { return s.svc.CreateSource(r.Context(), t, p, in) })
	respond(w, r, http.StatusCreated, out, err)
}

// getSource GET /datasources/{ref}
func (s *Server) getSource(w http.ResponseWriter, r *http.Request) {
	code := chi.URLParam(r, "ref")
	out, err := tx(s, r, func(t pgx.Tx) (*app.DataSourceOut, error) { return s.svc.GetSource(r.Context(), t, code) })
	respond(w, r, http.StatusOK, out, err)
}

// updateSource PATCH /datasources/{ref}（admin）
func (s *Server) updateSource(w http.ResponseWriter, r *http.Request) {
	p, ok := requireRole(w, r, "admin")
	if !ok {
		return
	}
	b, err := readBody(r, true)
	if err != nil {
		writeError(w, r, err)
		return
	}
	in := app.DataSourcePatch{
		SetName: b.has("name"), Name: b.str("name", false, false, 1, 128),
		SetDescription: b.has("description"), Description: b.str("description", false, true, 0, 0),
		SetDomain: b.has("domain"), Domain: b.str("domain", false, true, 0, 0),
		SetConfig: b.has("config"), Config: b.object("config", false),
		ConfigPatch:   b.object("config_patch", false),
		SetCredential: b.has("credential_ref"), CredentialRef: b.str("credential_ref", false, true, 0, 0),
		SetStatus: b.has("status"), Status: b.enum("status", false, domain.ActiveState),
		SetInterval: b.has("sync_interval_minutes"),
	}
	if in.SetConfig && in.ConfigPatch != nil {
		b.fail("config_patch", "config 與 config_patch 請擇一提供")
	}
	if v := b.integer("sync_interval_minutes", false, true); v != nil {
		if *v < 5 {
			b.fail("sync_interval_minutes", "不能小於 5")
		}
		in.SyncIntervalMinutes = ptrInt(int(*v))
	}
	if err := b.err(); err != nil {
		writeError(w, r, err)
		return
	}
	code := chi.URLParam(r, "ref")
	out, err := tx(s, r, func(t pgx.Tx) (*app.DataSourceOut, error) { return s.svc.UpdateSource(r.Context(), t, p, code, in) })
	respond(w, r, http.StatusOK, out, err)
}

// deleteSource DELETE /datasources/{ref}（admin；仍有綁定時 409）
func (s *Server) deleteSource(w http.ResponseWriter, r *http.Request) {
	p, ok := requireRole(w, r, "admin")
	if !ok {
		return
	}
	code := chi.URLParam(r, "ref")
	_, err := tx(s, r, func(t pgx.Tx) (struct{}, error) { return struct{}{}, s.svc.DeleteSource(r.Context(), t, p, code) })
	respondNoContent(w, r, err)
}

// sourceAction POST /datasources/{code}:test | /datasources/{code}:sync?dry_run=（writer）
func (s *Server) sourceAction(w http.ResponseWriter, r *http.Request) {
	code, action, _ := strings.Cut(chi.URLParam(r, "ref"), ":")
	if action != "test" && action != "sync" {
		writeProblem(w, r, http.StatusNotFound, "Not Found", "接口不存在")
		return
	}
	p, ok := requireRole(w, r, "writer")
	if !ok {
		return
	}
	if action == "test" {
		src, err := tx(s, r, func(t pgx.Tx) (*app.DataSourceOut, error) { return s.svc.GetSource(r.Context(), t, code) })
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, s.svc.TestConnection(r.Context(), src))
		return
	}
	dryRun, err := queryBool(r, "dry_run")
	if err != nil {
		writeError(w, r, err)
		return
	}
	run, err := s.svc.SyncSource(r.Context(), s.pool, &p, code, dryRun)
	respond(w, r, http.StatusOK, run, err)
}

// listRuns GET /datasources/{ref}/sync-runs?limit=
func (s *Server) listRuns(w http.ResponseWriter, r *http.Request) {
	limit, err := queryInt(r, "limit", 20, 1, 200)
	if err != nil {
		writeError(w, r, err)
		return
	}
	code := chi.URLParam(r, "ref")
	out, err := tx(s, r, func(t pgx.Tx) ([]*app.SyncRunOut, error) { return s.svc.ListRuns(r.Context(), t, code, limit) })
	respond(w, r, http.StatusOK, out, err)
}

// sourceHealth GET /datasources/{ref}/health
func (s *Server) sourceHealth(w http.ResponseWriter, r *http.Request) {
	code := chi.URLParam(r, "ref")
	out, err := tx(s, r, func(t pgx.Tx) (*app.DataSourceHealth, error) { return s.svc.SourceHealth(r.Context(), t, code) })
	respond(w, r, http.StatusOK, out, err)
}

// ---------------- 數據集 ----------------

// readField 校驗一個字段輸入。
func readField(b *body) app.FieldIn {
	f := app.FieldIn{
		Name: deref(b.str("name", true, false, 1, 256)), DataType: b.str("data_type", false, true, 0, 0),
		Description: b.str("description", false, true, 0, 0), Location: "column",
		JSONPath: b.str("json_path", false, true, 0, 0),
	}
	if v := b.enum("location", false, domain.FieldLocations); v != nil {
		f.Location = *v
	}
	if v := b.boolean("required", false); v != nil {
		f.Required = *v
	}
	return f
}

// listDatasets GET /datasets?source=&kind=
func (s *Server) listDatasets(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	out, err := tx(s, r, func(t pgx.Tx) ([]*app.DatasetOut, error) {
		return s.svc.ListDatasets(r.Context(), t, q.Get("source"), q.Get("kind"))
	})
	respond(w, r, http.StatusOK, out, err)
}

// createDataset POST /datasets（writer）
func (s *Server) createDataset(w http.ResponseWriter, r *http.Request) {
	p, ok := requireRole(w, r, "writer")
	if !ok {
		return
	}
	b, err := readBody(r, false)
	if err != nil {
		writeError(w, r, err)
		return
	}
	in := app.DatasetCreate{
		TableName: deref(b.str("table_name", true, false, 1, 256)), SchemaName: b.str("schema_name", false, true, 0, 0),
		DataSource: b.str("data_source", false, true, 0, 0), Kind: "table", Grain: b.str("grain", false, true, 0, 512), Props: b.object("props", false),
		Source: b.str("source", false, true, 0, 0), Description: b.str("description", false, true, 0, 0),
		Domain: b.str("domain", false, true, 0, 0),
	}
	if v := b.enum("kind", false, domain.DatasetKinds); v != nil {
		in.Kind = *v
	}
	b.list("fields", func(_ int, item *body) { in.Fields = append(in.Fields, readField(item)) })
	if err := b.err(); err != nil {
		writeError(w, r, err)
		return
	}
	out, err := tx(s, r, func(t pgx.Tx) (*app.DatasetOut, error) { return s.svc.CreateDataset(r.Context(), t, p, in) })
	respond(w, r, http.StatusCreated, out, err)
}

// getDataset GET /datasets/{ref}?include_missing=true
func (s *Server) getDataset(w http.ResponseWriter, r *http.Request) {
	include := true
	if r.URL.Query().Has("include_missing") {
		v, err := queryBool(r, "include_missing")
		if err != nil {
			writeError(w, r, err)
			return
		}
		include = v
	}
	ref := chi.URLParam(r, "ref")
	out, err := tx(s, r, func(t pgx.Tx) (*app.DatasetOut, error) { return s.svc.GetDataset(r.Context(), t, ref, include) })
	respond(w, r, http.StatusOK, out, err)
}

// addFields POST /datasets/{id}/fields（writer；請求體為字段數組）
func (s *Server) addFields(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "ref")
	if !ok {
		return
	}
	p, ok := requireRole(w, r, "writer")
	if !ok {
		return
	}
	items, err := readArray(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	fields := make([]app.FieldIn, 0, len(items))
	for _, item := range items {
		fields = append(fields, readField(item))
		if err := item.err(); err != nil {
			writeError(w, r, err)
			return
		}
	}
	out, err := tx(s, r, func(t pgx.Tx) (*app.DatasetOut, error) { return s.svc.AddFields(r.Context(), t, p, id, fields) })
	respond(w, r, http.StatusOK, out, err)
}

// ---------------- 術語綁定 ----------------

// termContext GET /terms/{id}/context
func (s *Server) termContext(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "ref")
	if !ok {
		return
	}
	out, err := tx(s, r, func(t pgx.Tx) (*app.TermContext, error) {
		return s.svc.TermContextInRelease(r.Context(), t, id, r.URL.Query().Get("release"))
	})
	respond(w, r, http.StatusOK, out, err)
}

// listTermBindings GET /terms/{id}/field-bindings | value-mappings（含已失效字段）
func (s *Server) listTermBindings(values bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := pathID(w, r, "ref")
		if !ok {
			return
		}
		out, err := tx(s, r, func(t pgx.Tx) (any, error) {
			if values {
				return s.svc.ListValueMappings(r.Context(), t, id)
			}
			return s.svc.ListFieldBindings(r.Context(), t, id)
		})
		respond(w, r, http.StatusOK, out, err)
	}
}

// addFieldBinding POST /terms/{id}/field-bindings（writer）
func (s *Server) addFieldBinding(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "ref")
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
	in := app.FieldBindingIn{
		Dataset: deref(b.str("dataset", true, false, 0, 0)), Field: deref(b.str("field", true, false, 0, 0)),
		Role: deref(b.enum("role", true, domain.BindingRoles)), Expression: b.str("expression", false, true, 0, 0),
		Filter: b.str("filter", false, true, 0, 0),
	}
	if n := b.integer("priority", false, false); n != nil {
		in.Priority = int(*n)
	}
	if v := b.boolean("is_primary", false); v != nil {
		in.IsPrimary = *v
	}
	if err := b.err(); err != nil {
		writeError(w, r, err)
		return
	}
	out, err := tx(s, r, func(t pgx.Tx) (any, error) { return s.svc.AddFieldBinding(r.Context(), t, p, id, in) })
	respond(w, r, http.StatusCreated, out, err)
}

// addValueMapping POST /terms/{id}/value-mappings（writer）
func (s *Server) addValueMapping(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "ref")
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
	in := app.ValueMappingIn{
		Dataset: deref(b.str("dataset", true, false, 0, 0)), Field: deref(b.str("field", true, false, 0, 0)),
		Operator: "eq", Values: b.anyList("values", true, 1), Display: b.str("display", false, true, 0, 0),
	}
	if v := b.enum("operator", false, domain.ValueOperators); v != nil {
		in.Operator = *v
	}
	if err := b.err(); err != nil {
		writeError(w, r, err)
		return
	}
	out, err := tx(s, r, func(t pgx.Tx) (any, error) { return s.svc.AddValueMapping(r.Context(), t, p, id, in) })
	respond(w, r, http.StatusCreated, out, err)
}

// deleteTermBinding DELETE /field-bindings/{id} | /value-mappings/{id}（writer）
func (s *Server) deleteTermBinding(values bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := pathID(w, r, "id")
		if !ok {
			return
		}
		p, ok := requireRole(w, r, "writer")
		if !ok {
			return
		}
		_, err := tx(s, r, func(t pgx.Tx) (struct{}, error) {
			if values {
				return struct{}{}, s.svc.DeleteValueMapping(r.Context(), t, p, id)
			}
			return struct{}{}, s.svc.DeleteFieldBinding(r.Context(), t, p, id)
		})
		respondNoContent(w, r, err)
	}
}

// lookupBindings POST /bindings/lookup：批量取術語有效綁定（NL2SQL 專用）
func (s *Server) lookupBindings(w http.ResponseWriter, r *http.Request) {
	b, err := readBody(r, false)
	if err != nil {
		writeError(w, r, err)
		return
	}
	release := readRelease(b, r)
	ids := b.intList("term_ids", true, 1, 100)
	dataset := deref(b.str("dataset", false, true, 0, 0))
	if err := b.err(); err != nil {
		writeError(w, r, err)
		return
	}
	out, err := tx(s, r, func(t pgx.Tx) ([]app.TermBindings, error) {
		return s.svc.LookupBindings(r.Context(), t, ids, dataset, release)
	})
	respond(w, r, http.StatusOK, out, err)
}

// ---------------- 映射清單 ----------------

// manifestBody 將 JSON 或 YAML 清單讀成共用校驗器，兩種格式走相同的欄位校驗。
func manifestBody(r *http.Request) (*body, error) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 10<<20))
	if err != nil {
		return nil, domain.Invalid("無法讀取請求體")
	}
	if strings.Contains(r.Header.Get("Content-Type"), "yaml") {
		var doc any
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			return nil, domain.Invalid("清單無法解析：%v", err)
		}
		if raw, err = json.Marshal(doc); err != nil {
			return nil, domain.Invalid("清單無法解析：%v", err)
		}
	}
	b, err := bodyFromBytes(raw)
	if err != nil {
		return nil, domain.Invalid("清單無法解析：請求體必須是對象")
	}
	return b, nil
}

// parseManifest 解析並校驗映射清單的版本、映射種類與物理目標。
func parseManifest(r *http.Request) ([]app.ManifestBinding, error) {
	b, err := manifestBody(r)
	if err != nil {
		return nil, err
	}
	if b.has("version") {
		if v := b.integer("version", false, false); v != nil && *v != 1 {
			b.fail("version", "只支持 1")
		}
	}
	return modelBindings(b)
}

// modelBindings shares physical mapping validation with the combined metamodel manifest.
func modelBindings(b *body) ([]app.ManifestBinding, error) {
	var items []app.ManifestBinding
	if list, ok := b.rawList("bindings", true, 1, 5000); ok {
		for i, raw := range list {
			ib, err := bodyFromBytes(raw)
			if err != nil {
				b.fail("bindings."+strconv.Itoa(i), "必須是對象")
				continue
			}
			it := app.ManifestBinding{
				Term: deref(ib.str("term", true, false, 0, 0)), Source: ib.str("source", false, true, 0, 0),
				Dataset: deref(ib.str("dataset", true, false, 0, 0)), Field: deref(ib.str("field", true, false, 0, 0)),
				Role: ib.enum("role", false, domain.BindingRoles), Expression: ib.str("expression", false, true, 0, 0),
				Filter: ib.str("filter", false, true, 0, 0), Operator: "eq", Display: ib.str("display", false, true, 0, 0),
			}
			if ib.isNull("role") {
				it.Role = nil
			}
			if n := ib.integer("priority", false, false); n != nil {
				it.Priority = int(*n)
			}
			if v := ib.boolean("is_primary", false); v != nil {
				it.IsPrimary = *v
			}
			if v := ib.enum("operator", false, domain.ValueOperators); v != nil {
				it.Operator = *v
			}
			if ib.has("values") && !ib.isNull("values") {
				it.Values = ib.anyList("values", false, 0)
				if it.Values == nil {
					it.Values = []any{}
				}
			}
			if (it.Role == nil) == (it.Values == nil) {
				ib.fail("", "每條映射必須且只能指定 role（字段綁定）或 values（值映射）之一")
			}
			for _, e := range ib.errs {
				b.errs = append(b.errs, "bindings."+strconv.Itoa(i)+"."+strings.TrimPrefix(e, ": "))
			}
			items = append(items, it)
		}
	}
	if len(b.errs) > 0 {
		errs := b.errs
		if len(errs) > 10 {
			errs = errs[:10]
		}
		return nil, domain.Invalid("清單格式錯誤：%s", strings.Join(errs, "; "))
	}
	return items, nil
}

// importBindings POST /bindings:import?dry_run=（writer）：任意一條出錯則整批不落庫並返回 422 與逐條結果。
func (s *Server) importBindings(w http.ResponseWriter, r *http.Request) {
	p, ok := requireRole(w, r, "writer")
	if !ok {
		return
	}
	dryRun, err := queryBool(r, "dry_run")
	if err != nil {
		writeError(w, r, err)
		return
	}
	items, err := parseManifest(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	out, err := tx(s, r, func(t pgx.Tx) (*app.ManifestImportOut, error) {
		return s.svc.ImportManifest(r.Context(), t, p, items, dryRun)
	})
	if err != nil {
		writeError(w, r, err)
		return
	}
	status := http.StatusOK
	if out.Errors > 0 && !dryRun {
		status = http.StatusUnprocessableEntity
	}
	writeJSON(w, status, out)
}
