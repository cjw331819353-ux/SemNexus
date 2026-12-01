package app

import (
	"context"
	"fmt"
	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/cjw331819353-ux/SemNexus/internal/store"
	"github.com/jackc/pgx/v5"
	"slices"
	"strings"
)

// ModelRole 將可重複扮演的實體連到名為 role_code 的路徑；橋接角色需明確定義去重鍵。
type ModelRole struct {
	Code   string        `json:"role_code"`
	Kind   string        `json:"role_kind"`
	Entity *TermRefOut   `json:"entity"`
	Via    []string      `json:"via"`
	Dedup  []*TermRefOut `json:"dedup_keys,omitempty"`
}

// ModelDimension 將角色、屬性、允許的操作及可搭配的指標作為單一授權單元。
type ModelDimension struct {
	Role       string        `json:"role_code"`
	Attr       *TermRefOut   `json:"attr"`
	Operations []string      `json:"operations"`
	Metrics    []*TermRefOut `json:"metrics,omitempty"`
}

// AnalysisModel 的引用輸出同時用於 API 及不可變的術語版本快照。
type AnalysisModel struct {
	Kind       string           `json:"model_kind"`
	Fact       *TermRefOut      `json:"fact_entity"`
	Roles      []ModelRole      `json:"roles"`
	Metrics    []*TermRefOut    `json:"metrics"`
	Dimensions []ModelDimension `json:"dimensions"`
}

// saveAnalysisModel 正規化角色、成員與維度矩陣，所有外部引用都登記 model_member 作為發布依賴。
func saveAnalysisModel(ctx context.Context, tx pgx.Tx, id int64, sr *specReader) error {
	kind := sr.str("model_kind", domain.ModelKinds, 0)
	fact, err := sr.ref("fact_entity", "entity")
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, "INSERT INTO model_def VALUES($1,$2,$3)", id, kind, termID(fact)); err != nil {
		return err
	}
	members := []*metaTerm{fact}
	roles := map[string]bool{}
	for i, raw := range sr.list("roles") {
		path := fmt.Sprintf("spec.roles[%d]", i)
		obj, ok := raw.(map[string]any)
		if !ok {
			sr.r.fail(path, "需要角色對象")
			continue
		}
		r := newSpecReader(obj, path, sr.r)
		code := optional(r.str("role_code", nil, 64))
		typ := optional(r.str("role_kind", domain.ModelRoleKinds, 0))
		ent, err := r.ref("entity", "entity")
		if err != nil {
			return err
		}
		dedup, err := r.refList("dedup_keys", domain.AttributeTypes...)
		if err != nil {
			return err
		}
		var via []string
		if v, ok := r.get("via"); ok {
			via, err = domain.ParseVia(v)
			if err != nil {
				sr.r.fail(path+".via", "%v", err)
			}
		}
		r.finish()
		if !domain.CodePattern.MatchString(code) || roles[code] || ent == nil || typ == "" {
			sr.r.fail(path, "角色編碼重複或缺少種類及實體")
			continue
		}
		roles[code] = true
		keys := []int64{}
		for _, a := range dedup {
			keys = append(keys, a.ID)
		}
		if _, err = tx.Exec(ctx, "INSERT INTO model_role VALUES($1,$2,$3,$4,$5,$6)", id, code, typ, ent.ID, via, keys); err != nil {
			return err
		}
		members = append(members, ent)
		members = append(members, dedup...)
	}
	metrics, err := sr.refList("metrics", "metric")
	if err != nil {
		return err
	}
	for _, m := range metrics {
		if _, err = tx.Exec(ctx, "INSERT INTO model_metric VALUES($1,$2)", id, m.ID); err != nil {
			return err
		}
	}
	members = append(members, metrics...)
	seen := map[string]bool{}
	for i, raw := range sr.list("dimensions") {
		path := fmt.Sprintf("spec.dimensions[%d]", i)
		obj, ok := raw.(map[string]any)
		if !ok {
			sr.r.fail(path, "需要維度對象")
			continue
		}
		r := newSpecReader(obj, path, sr.r)
		role := optional(r.str("role_code", nil, 64))
		attr, err := r.ref("attr", domain.AttributeTypes...)
		if err != nil {
			return err
		}
		ops := r.strList("operations", domain.Capabilities)
		ms, err := r.refList("metrics", "metric")
		if err != nil {
			return err
		}
		r.finish()
		if !roles[role] || attr == nil || len(ops) == 0 {
			sr.r.fail(path, "維度需要有效角色、屬性與操作")
			continue
		}
		key := fmt.Sprintf("%s/%d", role, attr.ID)
		if seen[key] {
			sr.r.fail(path, "重複角色維度")
			continue
		}
		seen[key] = true
		var ids []int64
		for _, m := range ms {
			ids = append(ids, m.ID)
		}
		if _, err = tx.Exec(ctx, "INSERT INTO model_dimension VALUES($1,$2,$3,$4,$5)", id, role, attr.ID, ops, ids); err != nil {
			return err
		}
		members = append(members, attr)
		members = append(members, ms...)
	}
	sr.finish()
	if err = sr.r.err(); err != nil {
		return err
	}
	return addDeps(ctx, tx, id, "model_member", members...)
}

// readAnalysisModel 由模型成員表一次載入術語摘要，再依穩定角色及欄位順序展開。
func readAnalysisModel(ctx context.Context, tx pgx.Tx, id int64) (*AnalysisModel, error) {
	out := &AnalysisModel{Roles: []ModelRole{}, Dimensions: []ModelDimension{}}
	var fact *int64
	err := tx.QueryRow(ctx, "SELECT coalesce(model_kind,''),fact_entity_id FROM model_def WHERE term_id=$1", id).Scan(&out.Kind, &fact)
	if store.IsNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	ids, err := int64Column(ctx, tx, "SELECT depends_on FROM term_dependency WHERE term_id=$1 AND kind='model_member'", id)
	if err != nil {
		return nil, err
	}
	meta, err := loadMetaTerms(ctx, tx, ids)
	if err != nil {
		return nil, err
	}
	out.Fact = refOf(meta, fact)
	metrics, err := int64Column(ctx, tx, "SELECT metric_term_id FROM model_metric WHERE model_term_id=$1 ORDER BY metric_term_id", id)
	if err != nil {
		return nil, err
	}
	out.Metrics = refsOf(meta, metrics...)
	rows, err := tx.Query(ctx, "SELECT role_code,role_kind,entity_term_id,via,dedup_keys FROM model_role WHERE model_term_id=$1 ORDER BY role_code", id)
	if err != nil {
		return nil, err
	}
	out.Roles, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (ModelRole, error) {
		var r ModelRole
		var ent int64
		var keys []int64
		e := row.Scan(&r.Code, &r.Kind, &ent, &r.Via, &keys)
		r.Entity = refOf(meta, &ent)
		r.Dedup = refsOf(meta, keys...)
		return r, e
	})
	if err != nil {
		return nil, err
	}
	rows, err = tx.Query(ctx, "SELECT role_code,attr_term_id,operations,metric_ids FROM model_dimension WHERE model_term_id=$1 ORDER BY role_code,attr_term_id", id)
	if err != nil {
		return nil, err
	}
	out.Dimensions, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (ModelDimension, error) {
		var d ModelDimension
		var attr int64
		var ms []int64
		e := row.Scan(&d.Role, &attr, &d.Operations, &ms)
		d.Attr = refOf(meta, &attr)
		d.Metrics = refsOf(meta, ms...)
		return d, e
	})
	return out, err
}

// bridgeRoute 跨橋接角色允許多對多，逐跳只接受唯一可識別且未遭實測拒絕的方向。
func (c *checker) bridgeRoute(origin, target int64, via []string) (bool, error) {
	at := origin
	if len(via) == 0 {
		return false, nil
	}
	for _, name := range via {
		ids, err := int64Column(c.ctx, c.tx, `SELECT CASE WHEN from_entity_id=$1 THEN to_entity_id ELSE from_entity_id END FROM entity_relation WHERE name=$2 AND verification_state<>'rejected' AND ((from_entity_id=$1 AND cardinality IN('one_to_one','many_to_one','many_to_many')) OR (to_entity_id=$1 AND cardinality IN('one_to_one','one_to_many','many_to_many')))`, at, name)
		if err != nil {
			return false, err
		}
		if len(ids) != 1 {
			return false, nil
		}
		at = ids[0]
	}
	return at == target, nil
}

// checkAnalysisModel 校驗角色路徑、事實粒度、維度操作、同一角色下可搭配的指標及橋接去重。
func (c *checker) checkAnalysisModel(id int64) (bool, error) {
	m, err := readAnalysisModel(c.ctx, c.tx, id)
	if err != nil {
		return false, err
	}
	if m == nil || m.Fact == nil || m.Kind == "" {
		c.add("spec.fact_entity", "模型需要種類與事實實體")
		return true, nil
	}
	routes, err := c.paths(m.Fact.ID)
	if err != nil {
		return false, err
	}
	roles := map[string]ModelRole{}
	seen := map[string]bool{}
	for _, r := range m.Roles {
		roles[r.Code] = r
		path := "spec.roles." + r.Code
		key := fmt.Sprintf("%d:%s", r.Entity.ID, strings.Join(r.Via, "/"))
		if seen[key] {
			c.add(path, "同實體的角色必須使用相異路徑")
		}
		seen[key] = true
		if r.Kind == "bridge" {
			ok, err := c.bridgeRoute(m.Fact.ID, r.Entity.ID, r.Via)
			if err != nil {
				return false, err
			}
			if !ok || len(r.Dedup) == 0 {
				c.add(path, "橋接角色需要合法關係路徑與去重鍵")
			}
			for _, k := range r.Dedup {
				if err := c.checkOwnedAttr(r.Entity.ID, k.ID, path+".dedup_keys", false); err != nil {
					return false, err
				}
			}
		} else {
			if r.Kind == "fact" && r.Entity.ID != m.Fact.ID {
				c.add(path, "事實角色須使用 fact_entity")
			}
			if r.Entity.ID != m.Fact.ID && len(r.Via) == 0 {
				c.add(path, "需要從事實實體出發的 via")
			} else if err := matchPath(routes[r.Entity.ID], r.Via); err != nil {
				c.add(path, "%v", err)
			}
		}
	}
	effective := map[int64][]int64{}
	for _, metric := range m.Metrics {
		entities, err := c.measureEntities(metric.ID)
		if err != nil {
			return false, err
		}
		if len(entities) == 0 || slices.ContainsFunc(entities, func(e int64) bool { return len(routes[e]) == 0 }) {
			c.add("spec.metrics", "指標 %s 的度量實體不可達或未建模", metric.Code)
		}
		effective[metric.ID], err = c.effectiveDims(metric.ID, 0)
		if err != nil {
			return false, err
		}
	}
	if m.Kind == "analytical" && len(m.Metrics) == 0 {
		c.add("spec.metrics", "分析模型至少需要一個指標")
	}
	for _, d := range m.Dimensions {
		r := roles[d.Role]
		path := "spec.dimensions." + d.Role
		if err := c.checkOwnedAttr(r.Entity.ID, d.Attr.ID, path, false); err != nil {
			return false, err
		}
		a, err := c.attr(d.Attr.ID)
		if err != nil {
			return false, err
		}
		if a != nil && a.Capabilities != nil {
			for _, op := range d.Operations {
				if !slices.Contains(a.Capabilities, op) {
					c.add(path, "屬性未開放 %s", op)
				}
			}
		}
		allowed := false
		for _, m := range m.Metrics {
			if slices.Contains(effective[m.ID], d.Attr.ID) {
				allowed = true
			}
		}
		if !allowed {
			c.add(path, "沒有指標可搭配該維度")
		}
		for _, metric := range d.Metrics {
			if !slices.Contains(effective[metric.ID], d.Attr.ID) {
				c.add(path, "指標 %s 未授權搭配維度 %s", metric.Code, d.Attr.Code)
			}
		}
	}
	return true, nil
}

// SemanticModel 回傳同一即時或凍結視圖中的矩陣，可選擇檢查一組指標、角色、維度與操作。
func (s *Service) SemanticModel(ctx context.Context, tx pgx.Tx, ref, release, metric, role, attr, op string) (map[string]any, error) {
	rid, err := s.termReleaseID(ctx, tx, release, ref)
	if err != nil {
		return nil, err
	}
	reader := s.newModelReader(ctx, tx, rid)
	id, err := reader.ref(ref, "model")
	if err != nil {
		return nil, err
	}
	term, err := reader.term(id)
	if err != nil {
		return nil, err
	}
	m, ok := term.Spec.(*AnalysisModel)
	if !ok || m == nil || term.Status != "published" {
		return nil, domain.NotFound("語義模型尚未發布")
	}
	matrix := []ModelDimension{}
	for _, d := range m.Dimensions {
		if len(d.Metrics) == 0 {
			for _, metric := range m.Metrics {
				t, err := reader.term(metric.ID)
				if err != nil {
					return nil, err
				}
				def, ok := t.Spec.(*MetricSpecOut)
				if !ok {
					continue
				}
				dims, err := reader.dimensions(t.ID, def)
				if err != nil {
					return nil, err
				}
				if slices.ContainsFunc(dims, func(v *TermRefOut) bool { return v.ID == d.Attr.ID }) {
					d.Metrics = append(d.Metrics, metric)
				}
			}
		}
		matrix = append(matrix, d)
	}
	if metric != "" || role != "" || attr != "" || op != "" {
		ok := slices.ContainsFunc(matrix, func(d ModelDimension) bool {
			return role == d.Role && (attr == d.Attr.Code || attr == d.Attr.Domain+":"+d.Attr.Code) && slices.Contains(d.Operations, op) && slices.ContainsFunc(d.Metrics, func(m *TermRefOut) bool { return metric == m.Code || metric == m.Domain+":"+m.Code })
		})
		if !ok {
			return nil, domain.Invalid("分析契約未授權此指標、角色、維度與操作組合")
		}
	}
	return map[string]any{"model": publishedRef(term), "model_kind": m.Kind, "fact_entity": m.Fact, "roles": m.Roles, "metrics": m.Metrics, "matrix": matrix, "release": release}, nil
}

// modelsForMetric 從相同發布的模型快照取得成員歸屬，避免以現行關係污染歷史命中。
func (m *modelReader) modelsForMetric(id int64) ([]string, error) {
	var rows pgx.Rows
	var err error
	if m.release == 0 {
		rows, err = m.tx.Query(m.ctx, "SELECT d.code||':'||t.code FROM model_metric mm JOIN term t ON t.id=mm.model_term_id JOIN business_domain d ON d.id=t.domain_id WHERE mm.metric_term_id=$1 AND t.status='published' ORDER BY 1", id)
	} else {
		rows, err = m.tx.Query(m.ctx, `SELECT snapshot#>>'{term,domain}'||':'||(snapshot#>>'{term,code}') FROM release_term WHERE release_id=$1 AND term_type='model' AND EXISTS(SELECT FROM jsonb_array_elements(snapshot#>'{term,spec,metrics}') m WHERE (m->>'id')::bigint=$2) ORDER BY 1`, m.release, id)
	}
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}
