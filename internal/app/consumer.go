package app

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"google.golang.org/grpc/metadata"

	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/cjw331819353-ux/SemNexus/internal/store"
)

// releaseID 解析明確標籤或可唯一選定的目前發布。0 代表即時視圖。
func (s *Service) releaseID(ctx context.Context, tx pgx.Tx, ref string) (int64, error) {
	if ref == "" {
		return 0, nil
	}
	if ref == "current" {
		ids, err := int64Column(ctx, tx, "SELECT active_release_id FROM business_domain WHERE active_release_id IS NOT NULL ORDER BY id LIMIT 2")
		if err != nil {
			return 0, err
		}
		if len(ids) != 1 {
			return 0, domain.Invalid("請指定業務域 domain@current")
		}
		return ids[0], nil
	}
	d, tag, err := ParseReleaseRef(ref)
	if err != nil {
		return 0, err
	}
	r, err := s.getRelease(ctx, tx, d, tag)
	if err != nil {
		return 0, err
	}
	return r.ID, nil
}

// releaseForIDs 以術語歸屬域解析 current。跨域批量讀取則要求恰有一個啟用發布包含全部術語。
func releaseForIDs(ctx context.Context, tx pgx.Tx, release string, ids []int64) (string, error) {
	if release != "current" || len(ids) == 0 {
		return release, nil
	}
	rows, err := tx.Query(ctx, `SELECT DISTINCT d.code FROM term t JOIN business_domain d ON d.id=t.domain_id WHERE t.id=ANY($1)`, ids)
	if err != nil {
		return "", err
	}
	domains, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return "", err
	}
	if len(domains) == 1 {
		return domains[0] + "@current", nil
	}
	rows, err = tx.Query(ctx, `SELECT d.code FROM business_domain d WHERE d.active_release_id IS NOT NULL AND NOT EXISTS(
		SELECT FROM unnest($1::bigint[]) target(id) WHERE NOT EXISTS(SELECT FROM release_item i WHERE i.release_id=d.active_release_id AND i.term_id=target.id)) LIMIT 2`, ids)
	if err != nil {
		return "", err
	}
	choices, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return "", err
	}
	if len(choices) != 1 {
		return "", domain.Invalid("請指定包含全部術語的發布 domain@tag")
	}
	return choices[0] + "@current", nil
}

// termReleaseID 從公開路徑的域限定編碼或術語 id 取得 current 所屬的域。
func (s *Service) termReleaseID(ctx context.Context, tx pgx.Tx, release, term string) (int64, error) {
	if release == "current" {
		if code, _, ok := strings.Cut(term, ":"); ok {
			release = code + "@current"
		} else if id, ok := parsePositive(term); ok {
			var err error
			release, err = releaseForIDs(ctx, tx, release, []int64{id})
			if err != nil {
				return 0, err
			}
		}
	}
	return s.releaseID(ctx, tx, release)
}

// engineContext 將已在平台庫驗證的發布 id 傳給引擎，整次請求共用對應的詞典與分詞器。
func (f searchScope) engineContext(ctx context.Context) context.Context {
	if f.ReleaseID == 0 {
		return ctx
	}
	return metadata.AppendToOutgoingContext(ctx, "semnexus-release-id", strconv.FormatInt(f.ReleaseID, 10))
}

// releaseDataset 先按快照中的物理引用解析，物理目錄改名或下架後也能查閱。
// 舊快照只保存 dataset_ref，數字 id 與沒有綁定的數據集沿用目錄解析。
func releaseDataset(ctx context.Context, tx pgx.Tx, release int64, ref string) (string, error) {
	rows, err := tx.Query(ctx, `SELECT DISTINCT b->>'dataset_ref' FROM release_term t
		CROSS JOIN LATERAL jsonb_array_elements((snapshot->'field_bindings') || (snapshot->'value_mappings')) b
		WHERE release_id=$1 AND (b->>'dataset_ref'=$2 OR b->>'dataset'=$2 OR right(b->>'dataset',length($2)+1)='.' || $2)
		ORDER BY 1`, release, ref)
	if err != nil {
		return "", err
	}
	refs, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return "", err
	}
	if slices.Contains(refs, ref) {
		return ref, nil
	}
	if len(refs) == 1 {
		return refs[0], nil
	}
	if len(refs) > 1 {
		return "", domain.Conflict("數據集引用不唯一：%s（%s）", ref, strings.Join(refs, "、"))
	}
	id, err := datasetID(ctx, tx, ref)
	if err != nil {
		return "", err
	}
	return datasetLabel(ctx, tx, id)
}

// modelReader 在一次請求中記憶已讀的結構與繼承維度，確保整張指標依賴圖採相同口徑。
type modelReader struct {
	s       *Service
	ctx     context.Context
	tx      pgx.Tx
	release int64
	terms   map[int64]*TermOut
	dims    map[int64][]*TermRefOut
}

// newModelReader 建立僅屬於本次事務的讀取器，release 為 0 時使用當前定義。
func (s *Service) newModelReader(ctx context.Context, tx pgx.Tx, release int64) *modelReader {
	return &modelReader{s: s, ctx: ctx, tx: tx, release: release, terms: map[int64]*TermOut{}, dims: map[int64][]*TermRefOut{}}
}

// UnmarshalJSON 依術語類型還原快照的 spec，使歷史與即時讀取共用同一組輸出結構。
func (t *TermOut) UnmarshalJSON(data []byte) error {
	type plain TermOut
	var wire struct {
		*plain
		Spec json.RawMessage `json:"spec"`
	}
	wire.plain = (*plain)(t)
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	t.Spec = nil
	if len(wire.Spec) == 0 || string(wire.Spec) == "null" {
		return nil
	}
	switch domain.SpecKind(t.TermType) {
	case "model":
		t.Spec = &AnalysisModel{}
	case "hierarchy":
		t.Spec = &HierarchySpec[TermRefOut]{}
	case "concept":
		t.Spec = &ConceptSpec{}
	case "metric":
		t.Spec = &MetricSpecOut{}
	case "entity":
		t.Spec = &EntitySpecOut{}
	case "attribute":
		t.Spec = &AttributeSpecOut{}
	case "rule":
		t.Spec = &RuleSpecOut{}
	default:
		return nil
	}
	return json.Unmarshal(wire.Spec, t.Spec)
}

// term 讀取同一視圖的術語，歷史視圖缺少某個 id 時明確回報，避免混入現行定義。
func (m *modelReader) term(id int64) (*TermOut, error) {
	if t := m.terms[id]; t != nil {
		return t, nil
	}
	var t *TermOut
	var err error
	if m.release == 0 {
		t, err = m.s.TermWithSpec(m.ctx, m.tx, id)
	} else {
		t = &TermOut{}
		err = m.tx.QueryRow(m.ctx, `SELECT snapshot->'term' FROM release_term WHERE release_id=$1 AND id=$2`, m.release, id).Scan(t)
		if store.IsNoRows(err) {
			return nil, domain.NotFound("術語 %d 不在指定發布中", id)
		}
	}
	if err != nil {
		return nil, err
	}
	m.terms[id] = t
	return t, nil
}

// entityKeys 由所選視圖的已發布屬性反查主鍵，排除待審屬性並支援較早的實體版本。
func (m *modelReader) entityKeys(t *TermOut, spec *EntitySpecOut) error {
	if m.release == 0 {
		spec.Keys = slices.DeleteFunc(spec.Keys, func(key *TermRefOut) bool { return key.Status != "published" })
		return nil
	}
	rows, err := m.tx.Query(m.ctx, `SELECT snapshot->'term' FROM release_term WHERE release_id=$1 AND status='published'
		AND term_type IN ('attribute','dimension') AND snapshot#>>'{term,spec,entity,id}'=$2
		AND snapshot#>>'{term,spec,is_key}'='true' ORDER BY id`, m.release, fmt.Sprint(t.ID))
	if err != nil {
		return err
	}
	spec.Keys, err = pgx.CollectRows(rows, pgx.RowTo[*TermRefOut])
	return err
}

// dimensions 依發布內的上游逐層求可用維度。派生沿用基礎指標，複合取各運算元交集。
// 快取同時避免共用上游的重複展開，亦能終止不同對象版本組合出的循環。
func (m *modelReader) dimensions(id int64, spec *MetricSpecOut) ([]*TermRefOut, error) {
	if dims, ok := m.dims[id]; ok {
		if dims == nil {
			return nil, domain.Conflict("指標 %d 的發布依賴成環", id)
		}
		return dims, nil
	}
	m.dims[id] = nil
	dims := []*TermRefOut{}
	for _, dim := range spec.Dimensions {
		if dim.TermType != "hierarchy" {
			dims = append(dims, dim)
			continue
		}
		h, err := m.term(dim.ID)
		if err != nil {
			return nil, err
		}
		if def, ok := h.Spec.(*HierarchySpec[TermRefOut]); ok {
			for _, l := range def.Levels {
				if l.Attr != nil && !slices.ContainsFunc(dims, func(v *TermRefOut) bool { return v.ID == l.Attr.ID }) {
					a := *l.Attr
					a.Via = dim.Via
					dims = append(dims, &a)
				}
			}
		}
	}
	if len(dims) == 0 {
		upstream := spec.FormulaRefs
		if spec.Base != nil {
			upstream = []*TermRefOut{spec.Base}
		}
		for i, ref := range upstream {
			t, err := m.term(ref.ID)
			if err != nil {
				return nil, err
			}
			parent, ok := t.Spec.(*MetricSpecOut)
			inherited := []*TermRefOut{}
			if ok {
				inherited, err = m.dimensions(t.ID, parent)
				if err != nil {
					return nil, err
				}
			}
			if i == 0 {
				dims = append(dims, inherited...)
				continue
			}
			allowed := map[int64]bool{}
			for _, d := range inherited {
				allowed[d.ID] = true
			}
			dims = slices.DeleteFunc(dims, func(d *TermRefOut) bool { return !allowed[d.ID] })
		}
	}
	m.dims[id] = dims
	return dims, nil
}

// summary 選取查詢消費方需要的元模型字段，完整條件與公式留在術語上下文。
func (m *modelReader) summary(t *TermOut) (any, error) {
	switch v := t.Spec.(type) {
	case *HierarchySpec[TermRefOut]:
		return v, nil
	case *ConceptSpec:
		return v, nil
	case *MetricSpecOut:
		dims, err := m.dimensions(t.ID, v)
		if err != nil {
			return nil, err
		}
		summary := map[string]any{"kind": v.Kind, "dimensions": dims, "aggregation": v.Aggregation, "additivity": v.Additivity, "unit": v.Unit, "default_time_grain": v.DefaultTimeGrain}
		if v.Measure != nil {
			var scope searchScope
			scope.ReleaseID = m.release
			bound, err := scope.queryBindings(m.ctx, m.tx, []int64{v.Measure.ID}, true)
			if err != nil {
				return nil, err
			}
			var cols []string
			for _, field := range bound[v.Measure.ID].Fields {
				var ds, col string
				if json.Unmarshal(field["dataset_ref"], &ds) == nil && json.Unmarshal(field["field"], &col) == nil {
					cols = append(cols, ds+"."+col)
				}
			}
			if len(cols) > 0 {
				summary["measure_columns"] = cols
			}
		}
		return summary, nil
	case *AttributeSpecOut:
		return v, nil
	case *EntitySpecOut:
		return v, m.entityKeys(t, v)
	case *RuleSpecOut:
		return map[string]any{"kind": v.Kind, "entity": v.Entity, "severity": v.Severity}, nil
	}
	return nil, nil
}

// specSummaries 先批量篩出已建模的術語。未建模的既有資料仍使用原來的回應形狀。
func (m *modelReader) specSummaries(ids []int64) (map[int64]any, error) {
	out := map[int64]any{}
	if len(ids) == 0 {
		return out, nil
	}
	var modeled []int64
	if m.release == 0 {
		var err error
		modeled, err = int64Column(m.ctx, m.tx, `SELECT term_id FROM entity_def WHERE term_id=ANY($1)
			UNION ALL SELECT term_id FROM concept_def WHERE term_id=ANY($1)
 UNION ALL SELECT term_id FROM model_def WHERE term_id=ANY($1)
 UNION ALL SELECT term_id FROM hierarchy_def WHERE term_id=ANY($1)
			UNION ALL SELECT term_id FROM attribute_def WHERE term_id=ANY($1)
			UNION ALL SELECT term_id FROM metric_def WHERE term_id=ANY($1)
			UNION ALL SELECT term_id FROM rule_def WHERE term_id=ANY($1)`, ids)
		if err != nil {
			return nil, err
		}
	} else {
		rows, err := m.tx.Query(m.ctx, `SELECT snapshot->'term' FROM release_term WHERE release_id=$1 AND id=ANY($2)
			AND snapshot->'term' ? 'spec'`, m.release, ids)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			t := &TermOut{}
			if err := rows.Scan(t); err != nil {
				rows.Close()
				return nil, err
			}
			m.terms[t.ID] = t
			modeled = append(modeled, t.ID)
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	for _, id := range modeled {
		t, err := m.term(id)
		if err != nil {
			return nil, err
		}
		if out[id], err = m.summary(t); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// queryBindings 批量讀取本次查詢的有效綁定或凍結綁定，保留呼叫方指定的空集合與順序。
func (f searchScope) queryBindings(ctx context.Context, tx pgx.Tx, ids []int64, keepNull bool) (map[int64]bindingSet, error) {
	if f.ReleaseID == 0 {
		out, err := bindings(ctx, tx, ids, f.DatasetID, keepNull)
		if err != nil || domain.RequestPrincipal(ctx).Has("reviewer") {
			return out, err
		}
		restricted, err := int64Column(ctx, tx, "SELECT term_id FROM attribute_def WHERE term_id=ANY($1) AND sensitivity='restricted'", ids)
		if err != nil {
			return nil, err
		}
		for _, id := range restricted {
			out[id] = bindingSet{Fields: []bindingJSON{}, Values: []bindingJSON{}}
		}
		return out, nil
	}
	out := map[int64]bindingSet{}
	rows, err := tx.Query(ctx, `SELECT id,snapshot->'field_bindings',snapshot->'value_mappings',coalesce(snapshot#>>'{term,spec,sensitivity}','') FROM release_term
		WHERE release_id=$1 AND id=ANY($2)`, f.ReleaseID, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var b bindingSet
		var sensitivity string
		if err := rows.Scan(&id, &b.Fields, &b.Values, &sensitivity); err != nil {
			return nil, err
		}
		if sensitivity == "restricted" && !domain.RequestPrincipal(ctx).Has("reviewer") {
			b = bindingSet{Fields: []bindingJSON{}, Values: []bindingJSON{}}
		}
		for _, list := range []*[]bindingJSON{&b.Fields, &b.Values} {
			filtered := []bindingJSON{}
			for _, item := range *list {
				var ref string
				if f.DatasetRef != "" {
					if err := json.Unmarshal(item["dataset_ref"], &ref); err != nil {
						return nil, err
					}
					if ref != f.DatasetRef {
						continue
					}
				}
				if !keepNull {
					for k, v := range item {
						if string(v) == "null" {
							delete(item, k)
						}
					}
				}
				filtered = append(filtered, item)
			}
			*list = filtered
		}
		out[id] = b
	}
	return out, rows.Err()
}

// context 返回本次視圖的完整術語、已發布別名與綁定，供 MCP 和指標解釋共用。
func (m *modelReader) context(id int64) (*TermContext, error) {
	var c *TermContext
	var err error
	if m.release == 0 {
		c, err = m.s.GetTermContext(m.ctx, m.tx, id)
	} else {
		c = &TermContext{}
		err = m.tx.QueryRow(m.ctx, `SELECT snapshot FROM release_term WHERE release_id=$1 AND id=$2`, m.release, id).Scan(c)
		if store.IsNoRows(err) {
			return nil, domain.NotFound("術語 %d 不在指定發布中", id)
		}
		if err == nil {
			for _, a := range c.Aliases {
				a.TermID = id
				a.Status = "published"
			}
		}
	}
	if err != nil {
		return nil, err
	}
	if v, ok := c.Term.Spec.(*EntitySpecOut); ok && c.Term.Status == "published" {
		if err := m.entityKeys(c.Term, v); err != nil {
			return nil, err
		}
	}
	if a, ok := c.Term.Spec.(*AttributeSpecOut); ok && optional(a.Sensitivity) == "restricted" && !domain.RequestPrincipal(m.ctx).Has("reviewer") {
		c.FieldBindings = []bindingJSON{}
		c.ValueMappings = []bindingJSON{}
	}
	m.terms[id] = c.Term
	return c, nil
}

// ref 在指定視圖解讀數字 id 或 domain:code，歷史對象的類型以快照為準。
func (m *modelReader) ref(ref, typ string) (int64, error) {
	if m.release == 0 {
		return m.s.ResolveTermRef(m.ctx, m.tx, ref, typ)
	}
	var id int64
	err := m.tx.QueryRow(m.ctx, `SELECT id FROM release_term WHERE release_id=$1 AND term_type=$2 AND
		(id::text=$3 OR (snapshot->'term'->>'domain') || ':' || (snapshot->'term'->>'code')=$3)`, m.release, typ, ref).Scan(&id)
	if store.IsNoRows(err) {
		return 0, domain.NotFound("%s 不在指定發布中：%s", typ, ref)
	}
	return id, err
}

// metricAnchor 從相同發布的基礎指標、度量和實體快照推導錨點，使獨立發布的實體修改能反映正確歷史口徑。
func (m *modelReader) metricAnchor(id int64, seen map[int64]bool) (*TermRefOut, error) {
	if seen[id] {
		return nil, nil
	}
	seen[id] = true
	t, err := m.term(id)
	if err != nil {
		return nil, err
	}
	metric, ok := t.Spec.(*MetricSpecOut)
	if !ok {
		return nil, nil
	}
	if metric.TimeAttr != nil {
		return metric.TimeAttr, nil
	}
	if metric.Base != nil {
		return m.metricAnchor(metric.Base.ID, seen)
	}
	if metric.Measure == nil {
		return nil, nil
	}
	attr, err := m.term(metric.Measure.ID)
	if err != nil {
		return nil, err
	}
	a, ok := attr.Spec.(*AttributeSpecOut)
	if !ok || a.Entity == nil {
		return nil, nil
	}
	entity, err := m.term(a.Entity.ID)
	if err != nil {
		return nil, err
	}
	e, ok := entity.Spec.(*EntitySpecOut)
	if !ok {
		return nil, nil
	}
	if optional(e.TemporalMode) == "snapshot" {
		return e.SnapshotTime, nil
	}
	return e.EventTime, nil
}

// ExplainMetric 以根指標和去重的依賴節點列出計算口徑。每個節點保留完整 spec 與物理綁定。
func (s *Service) ExplainMetric(ctx context.Context, tx pgx.Tx, ref, release string) (map[string]any, error) {
	rid, err := s.termReleaseID(ctx, tx, release, ref)
	if err != nil {
		return nil, err
	}
	m := s.newModelReader(ctx, tx, rid)
	id, err := m.ref(ref, "metric")
	if err != nil {
		return nil, err
	}
	queue := []int64{id}
	seen := map[int64]bool{}
	nodes := []*TermContext{}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if seen[cur] {
			continue
		}
		seen[cur] = true
		c, err := m.context(cur)
		if err != nil {
			return nil, err
		}
		if c.Term.Status != "published" && (cur == id || c.Term.Status != "deprecated") {
			return nil, domain.NotFound("術語尚未發布：%s", c.Term.Code)
		}
		nodes = append(nodes, c)
		add := func(r *TermRefOut) {
			if r != nil {
				queue = append(queue, r.ID)
			}
		}
		switch spec := c.Term.Spec.(type) {
		case *MetricSpecOut:
			dims, err := m.dimensions(cur, spec)
			if err != nil {
				return nil, err
			}
			c.EffectiveDimensions = dims
			spec.EffectiveTime, err = m.metricAnchor(cur, map[int64]bool{})
			if err != nil {
				return nil, err
			}
			add(spec.Measure)
			add(spec.EffectiveTime)
			add(spec.Base)
			add(spec.TimePeriod)
			for _, rs := range [][]*TermRefOut{spec.Modifiers, spec.FormulaRefs, dims} {
				for _, r := range rs {
					add(r)
				}
			}
		case *AttributeSpecOut:
			if spec.Entity != nil {
				entity, err := m.term(spec.Entity.ID)
				if err != nil {
					return nil, err
				}
				if e, ok := entity.Spec.(*EntitySpecOut); ok {
					add(e.EventTime)
					add(e.SnapshotTime)
					add(e.ValidFrom)
					add(e.ValidTo)
				}
			}
		case *RuleSpecOut:
			c.RuleExplanation, err = describeRule(spec, nil)
			if err != nil {
				return nil, err
			}
			collectConditionIDs(spec.Condition, &queue)
		}
	}
	out := map[string]any{"metric": nodes[0].Term, "modeled": nodes[0].Term.Spec != nil, "nodes": nodes}
	if release != "" {
		out["release"] = release
	}
	return out, nil
}

// publishedRef 取術語在此視圖的識別資訊。
func publishedRef(t *TermOut) *TermRefOut {
	return &TermRefOut{ID: t.ID, Domain: t.Domain, Code: t.Code, Name: t.Name, TermType: t.TermType, Status: t.Status}
}

// EntityModelAtRelease 由歷史屬性與度量的歸屬重建模型，關聯鍵取發布時凍結的實體關係。
func (s *Service) EntityModelAtRelease(ctx context.Context, tx pgx.Tx, ref, release string) (*EntityModelOut, error) {
	rid, err := s.termReleaseID(ctx, tx, release, ref)
	if err != nil {
		return nil, err
	}
	m := s.newModelReader(ctx, tx, rid)
	id, err := m.ref(ref, "entity")
	if err != nil {
		return nil, err
	}
	t, err := m.term(id)
	if err != nil {
		return nil, err
	}
	out := &EntityModelOut{Entity: t, Attributes: []*TermOut{}, Rules: []*TermRefOut{}, Metrics: []MetricBrief{}, Relations: []*EntityRelationOut{}, Release: release}
	rows, err := tx.Query(ctx, `WITH attrs AS (SELECT id FROM release_term WHERE release_id=$1 AND term_type IN ('attribute','dimension')
		AND snapshot#>>'{term,spec,entity,id}'=$2), atomic AS (SELECT id FROM release_term WHERE release_id=$1 AND term_type='metric'
		AND snapshot#>>'{term,spec,measure,id}' IN (SELECT id::text FROM attrs))
		SELECT snapshot->'term' FROM release_term WHERE release_id=$1 AND (id IN (SELECT id FROM attrs UNION ALL SELECT id FROM atomic)
		OR (term_type='rule' AND snapshot#>>'{term,spec,entity,id}'=$2) OR (term_type='metric' AND
		snapshot#>>'{term,spec,base,id}' IN (SELECT id::text FROM atomic))) ORDER BY coalesce(snapshot#>>'{term,spec,is_key}','false') DESC,snapshot#>>'{term,code}'`, rid, fmt.Sprint(id))
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		t := &TermOut{}
		if err := rows.Scan(t); err != nil {
			rows.Close()
			return nil, err
		}
		switch v := t.Spec.(type) {
		case *AttributeSpecOut:
			out.Attributes = append(out.Attributes, t)
		case *MetricSpecOut:
			out.Metrics = append(out.Metrics, MetricBrief{publishedRef(t), v.Kind})
		case *RuleSpecOut:
			out.Rules = append(out.Rules, publishedRef(t))
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// 主鍵是屬性的反向關係，凍結後用同一發布實際收入的屬性推導。
	if spec, ok := out.Entity.Spec.(*EntitySpecOut); ok {
		spec.Keys = []*TermRefOut{}
		for _, attr := range out.Attributes {
			if def, ok := attr.Spec.(*AttributeSpecOut); ok && def.IsKey {
				spec.Keys = append(spec.Keys, publishedRef(attr))
			}
		}
	}
	err = tx.QueryRow(ctx, `SELECT entity_relations IS NOT NULL,coalesce((SELECT jsonb_agg(x) FROM jsonb_array_elements(entity_relations) x
		WHERE x#>>'{from,id}'=$2 OR x#>>'{to,id}'=$2),'[]') FROM semantic_release WHERE id=$1`, rid, fmt.Sprint(id)).Scan(&out.RelationsRecorded, &out.Relations)
	return out, err
}
