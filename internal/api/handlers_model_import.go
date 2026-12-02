package api

import (
	"net/http"
	"slices"

	"github.com/cjw331819353-ux/SemNexus/internal/app"
	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/jackc/pgx/v5"
)

// readModelTerm 將清單中的簡寫展成術語與 spec。巢狀屬性由容器實體補入歸屬欄位。
func readModelTerm(b *body, typ, owner string) app.TermCreate {
	in := app.TermCreate{Code: deref(b.pattern("code", true, domain.TermCodePattern)), Name: deref(b.str("name", true, false, 1, 256)),
		Definition: b.str("definition", false, true, 0, 0), TermType: typ}
	// 沿用舊詞庫的 dimension 類型時可明確指定；兩種類型共用屬性 spec。
	if typ == "attribute" {
		if v := b.enum("term_type", false, domain.AttributeTypes); v != nil {
			in.TermType = *v
		}
	}
	in.Governance, in.GovernanceKeys = readGovernance(b)
	b.list("aliases", func(_ int, a *body) { in.Aliases = append(in.Aliases, readAlias(a)) })
	spec := map[string]any{}
	for key := range b.m {
		if slices.Contains([]string{"code", "name", "definition", "aliases"}, key) || slices.Contains(in.GovernanceKeys, key) || (typ == "attribute" && key == "term_type") || (typ == "entity" && key == "attributes") {
			continue
		}
		spec[key] = b.value(key, false)
	}
	if owner != "" {
		if _, ok := spec["entity"]; ok {
			b.fail("entity", "巢狀屬性已由外層實體指定歸屬")
		}
		spec["entity"] = owner
	}
	if domain.SpecKind(typ) != "" || len(spec) > 0 {
		in.Spec = spec
	}
	return in
}

// parseModelImport 展開第 11 章的分組清單，先校驗名稱、類型、重複項與關係的輸入格式。
func parseModelImport(b *body) (app.ModelImport, error) {
	var in app.ModelImport
	in.Domain = deref(b.pattern("domain", true, domain.CodePattern))
	in.Version = 1
	if v := b.integer("version", false, false); v != nil {
		in.Version = *v
		if *v != 1 && *v != 2 {
			b.fail("version", "只支持 1 或 2")
		}
	}
	for k := range b.m {
		if !slices.Contains([]string{"bindings", "version", "domain", "models", "hierarchies", "concepts", "dim_values", "term_relations", "entities", "attributes", "time_expressions", "rules", "metrics", "entity_relations"}, k) {
			b.fail(k, "不支持的清單字段")
		}
	}
	seen := map[string]bool{}
	add := func(term app.TermCreate, item *body) {
		if seen[term.Code] {
			item.fail("code", "清單內編碼重複")
		}
		seen[term.Code] = true
		term.Domain = in.Domain
		in.Terms = append(in.Terms, term)
	}
	for _, group := range []struct{ key, typ string }{{"hierarchies", "hierarchy"}, {"concepts", "concept"}, {"entities", "entity"}, {"attributes", "attribute"}, {"dim_values", "dim_value"}, {"time_expressions", "time_expr"}, {"rules", "rule"}, {"metrics", "metric"}, {"models", "model"}} {
		b.list(group.key, func(_ int, item *body) {
			t := readModelTerm(item, group.typ, "")
			add(t, item)
			if group.typ == "entity" {
				item.list("attributes", func(_ int, attr *body) { add(readModelTerm(attr, "attribute", t.Code), attr) })
			}
		})
	}
	b.list("term_relations", func(_ int, row *body) {
		in.TermRelations = append(in.TermRelations, app.ManifestTermRelation{From: row.value("from", true), TermRelationIn: app.TermRelationIn{To: row.value("to", true), RelType: deref(row.enum("rel_type", true, domain.RelationTypes)), Props: row.object("props", true)}})
	})
	b.list("entity_relations", func(_ int, item *body) {
		for k := range item.m {
			if !slices.Contains([]string{"from", "to", "name", "cardinality", "description", "join_keys", "from_role", "to_role", "label", "inverse_label", "optional"}, k) {
				item.fail(k, "不支持的實體關係字段")
			}
		}
		in.Relations = append(in.Relations, app.EntityRelationIn{Domain: in.Domain, From: item.value("from", true), To: item.value("to", true),
			Name: item.pattern("name", true, domain.CodePattern), Cardinality: item.enum("cardinality", true, domain.Cardinalities),
			JoinKeys: readJoinKeys(item, true), Description: item.str("description", false, true, 0, 0), SetJoinKeys: true, SetDescription: true})
		readRelationRoles(item, &in.Relations[len(in.Relations)-1])
	})
	if b.has("bindings") {
		bindings, err := modelBindings(b)
		if err != nil {
			return in, err
		}
		in.Bindings = bindings
	}
	n := len(in.Bindings) + len(in.Terms) + len(in.Relations) + len(in.TermRelations)
	if n < 1 || n > 5000 {
		b.fail("清單", "必須提供 1 到 5000 個對象或關係")
	}
	return in, b.err()
}

// importMetamodel 以 writer 身分導入草稿。dry_run 和有錯的批次均在同一事務內整批回滾。
func (s *Server) importMetamodel(w http.ResponseWriter, r *http.Request) {
	p, ok := requireRole(w, r, "writer")
	if !ok {
		return
	}
	dry, err := queryBool(r, "dry_run")
	if err != nil {
		writeError(w, r, err)
		return
	}
	b, err := manifestBody(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	if version := b.integer("version", false, false); version != nil && *version == 3 {
		s.importSimpleManifest(w, r, p, b, dry)
		return
	}
	in, err := parseModelImport(b)
	if err != nil {
		writeError(w, r, err)
		return
	}
	in.ChangeSet = r.URL.Query().Get("change_set")
	out, err := tx(s, r, func(t pgx.Tx) (*app.ModelImportOut, error) { return s.svc.ImportModel(r.Context(), t, p, in, dry) })
	status := http.StatusOK
	if out != nil && out.Errors > 0 && !dry {
		status = http.StatusUnprocessableEntity
	}
	respond(w, r, status, out, err)
}
