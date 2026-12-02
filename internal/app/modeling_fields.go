package app

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/cjw331819353-ux/SemNexus/internal/domain"
)

// modelField couples the synchronized physical column with its domain-local semantic owner.
type modelField struct {
	ds    *inferDataset
	col   domain.ColumnMeta
	owner *TermOut
}

// column finds the actual catalog spelling (including Oracle uppercase names) and refuses missing columns.
func column(ds *inferDataset, name string) (domain.ColumnMeta, error) {
	for _, c := range ds.Columns {
		if c.Name == name {
			return c, nil
		}
	}
	var found []domain.ColumnMeta
	for _, c := range ds.Columns {
		if strings.EqualFold(c.Name, name) {
			found = append(found, c)
		}
	}
	if len(found) == 1 {
		return found[0], nil
	}
	return domain.ColumnMeta{}, domain.Invalid("數據集 %s 沒有唯一有效的欄位 %s", ds.Ref, name)
}

// field resolves the table first and asks for an owner if none or several are defined in this domain.
func (b *modelBuilder) field(dataset, name, entity string) (modelField, error) {
	if dataset == "" {
		idx := strings.LastIndexByte(name, '.')
		if idx < 1 {
			return modelField{}, domain.Invalid("請選數據集與欄位，或提供 table.column")
		}
		dataset, name = name[:idx], name[idx+1:]
	}
	ds, err := b.loadInferDataset(b.ctx, b.tx, dataset)
	if err != nil {
		return modelField{}, err
	}
	ids, err := int64Column(b.ctx, b.tx, `SELECT t.id FROM term t JOIN entity_def e ON e.term_id=t.id WHERE t.domain_id=$1 AND t.status<>'deprecated' AND e.primary_dataset_id=$2 ORDER BY t.id`, b.domainID, ds.ID)
	if err != nil {
		return modelField{}, err
	}
	if len(ids) == 0 {
		return modelField{}, b.question("entity", "請先將 "+ds.Ref+" 建為業務對象", []InferOption{{Value: ds.Ref, Label: "建立業務對象"}})
	}
	if entity != "" {
		t, err := b.lookup(entity, "entity")
		if err != nil {
			return modelField{}, err
		}
		if !slices.Contains(ids, t.ID) {
			return modelField{}, domain.Invalid("對象 %s 的主表不是 %s", entity, ds.Ref)
		}
		ids = []int64{t.ID}
	}
	if len(ids) > 1 {
		var opts []InferOption
		for _, id := range ids {
			r, err := termRefByID(b.ctx, b.tx, id)
			if err != nil {
				return modelField{}, err
			}
			opts = append(opts, InferOption{Value: r.Code, Label: r.Name})
		}
		return modelField{}, b.question("entity", "多個業務對象使用這張表，請選擇歸屬", opts)
	}
	t, err := b.GetTerm(b.ctx, b.tx, ids[0])
	if err != nil {
		return modelField{}, err
	}
	b.use(t)
	c, err := column(ds, name)
	return modelField{ds, c, t}, err
}

// attribute reuses a compatible semantic binding on this entity, including manually named fields.
// A second semantic role on the same physical column receives a distinct code only when necessary.
func (b *modelBuilder) attribute(f modelField, kind, role, parent string, key bool) (*TermOut, error) {
	ids, err := int64Column(b.ctx, b.tx, `SELECT DISTINCT t.id FROM term t JOIN attribute_def a ON a.term_id=t.id JOIN field_binding fb ON fb.term_id=t.id JOIN dataset_field f ON f.id=fb.field_id WHERE a.entity_term_id=$1 AND f.dataset_id=$2 AND f.name=$3 AND t.status<>'deprecated' AND (a.kind=$4 OR $4='descriptive') AND (NOT $5 OR a.is_key) ORDER BY t.id`, f.owner.ID, f.ds.ID, f.col.Name, kind, key)
	if err != nil {
		return nil, err
	}
	if len(ids) > 0 {
		t, err := b.GetTerm(b.ctx, b.tx, ids[0])
		if err == nil {
			b.use(t)
		}
		return t, err
	}
	code := modelCode("attr", f.owner.Code+"."+modelCode("col", f.col.Name))
	var occupied bool
	if err = b.tx.QueryRow(b.ctx, "SELECT EXISTS(SELECT FROM term WHERE domain_id=$1 AND code=$2)", b.domainID, code).Scan(&occupied); err != nil {
		return nil, err
	}
	if occupied {
		code = modelCode("attr", code+"_"+kind)
	}
	typ := domain.LogicalTypeFor(f.ds.Dialect, f.col.Physical)
	name := f.col.Comment
	if name == "" {
		name = f.col.Name
	}
	extra := map[string]any{}
	if typ.Confidence == "low" {
		extra["inferred_physical_type"] = f.col.Physical
	}
	t, err := b.declare(TermCreate{Code: code, Name: name, TermType: "attribute", Extra: extra, Governance: Governance{Visibility: "internal"}, GovernanceKeys: []string{"visibility"}}, parent, "metadata", typ.Confidence)
	if err != nil {
		return nil, err
	}
	if !b.created[t.Code] {
		return nil, domain.Conflict("屬性編碼 %s 已用於其他欄位", code)
	}
	spec := map[string]any{"entity": f.owner.Code, "kind": kind, "data_type": typ.DataType, "is_key": key, "nullable": f.col.Nullable}
	if kind == "time" {
		spec["time_grains"] = stringsAny(domain.TimeGrains)
	}
	if typ.Confidence == "low" {
		b.out.Issues = append(b.out.Issues, Issue{Path: t.Code, Message: "未知物理類型 " + f.col.Physical + "，暫用 string"})
	}
	if err = b.define(t, spec, false); err != nil {
		return nil, err
	}
	err = b.bind(ManifestBinding{Term: b.in.Domain + "/" + t.Code, Dataset: f.ds.Ref, Field: f.col.Name, Role: &role})
	return t, err
}

// entity derives the key and default event/snapshot anchor, leaving metric-specific time choices to the metric form.
func (b *modelBuilder) entity(it ModelingItem) error {
	t, err := b.primary(it, "entity")
	if err != nil {
		return err
	}
	ref := it.Dataset
	if ref == "" {
		ref = it.Table
	}
	inf, err := b.InferDataset(b.ctx, b.tx, ref, true)
	if err != nil {
		return err
	}
	ds, err := b.loadInferDataset(b.ctx, b.tx, inf.Dataset)
	if err != nil {
		return err
	}
	if !b.created[t.Code] {
		e, err := loadEntityDef(b.ctx, b.tx, t.ID)
		if err != nil {
			return err
		}
		if e != nil && e.PrimaryDataset != nil && *e.PrimaryDataset != ds.ID {
			return domain.Conflict("對象 %s 已綁定另一主表", t.Code)
		}
		if e != nil && (!b.manifest || it.Spec == nil) {
			return nil
		}
	}
	var keys []string
	source := "user"
	switch k := it.Key.(type) {
	case string:
		keys = []string{k}
	case []any:
		for _, v := range k {
			s, ok := v.(string)
			if !ok {
				return domain.Invalid("key 需要欄位名稱")
			}
			keys = append(keys, s)
		}
	case nil:
		if len(inf.Questions) > 0 {
			b.out.Questions = append(b.out.Questions, inf.Questions...)
			return errModelQuestion
		}
		keys = inf.Keys[0].Columns
		source = inf.Keys[0].Source
	default:
		return domain.Invalid("key 需要欄位名稱或欄位清單")
	}
	if len(keys) == 0 {
		return domain.Invalid("業務對象需要主鍵")
	}
	for _, k := range keys {
		c, err := column(ds, k)
		if err != nil {
			return err
		}
		a, err := b.attribute(modelField{ds, c, t}, "identifier", "key", t.Code, true)
		if err != nil {
			return err
		}
		b.out.Objects[b.objects[a.Code]].Source = source
	}
	mode := it.TemporalMode
	if mode == "" {
		mode = inf.Shape.TemporalMode
	}
	if mode == "snapshot" && it.TemporalMode == "" && it.Spec == nil {
		return b.question("temporal_mode", "這張表保存的是期末快照嗎？", []InferOption{{Value: "snapshot", Label: "期末快照"}, {Value: "event", Label: "事件記錄"}})
	}
	kind := inf.Shape.EntityKind
	if kind == "snapshot" && mode == "event" {
		kind = "transaction"
	}
	spec := map[string]any{"primary_dataset": ds.Ref, "entity_kind": kind, "temporal_mode": mode}
	if it.Spec != nil && b.manifest {
		spec = map[string]any{"primary_dataset": ds.Ref}
		mode, _ = it.Spec["temporal_mode"].(string)
	}
	if mode == "event" || mode == "snapshot" {
		name := it.Time
		if name == "" && len(inf.TimeAttrs) > 0 {
			name = inf.TimeAttrs[0].Columns[0]
		}
		key := "event_time_attr"
		if mode == "snapshot" {
			key = "snapshot_time_attr"
		}
		if it.Spec[key] == nil {
			// 事件或快照對象必須有時間錨點；沒有候選欄位時直接要求使用者指定，避免回報空欄位名。
			if name == "" {
				return domain.Invalid("%s 沒有可用的時間欄位，請以 time 指定時間錨點或改為 static", ds.Ref)
			}
			c, err := column(ds, name)
			if err != nil {
				return err
			}
			a, err := b.attribute(modelField{ds, c, t}, "time", "dimension", t.Code, false)
			if err != nil {
				return err
			}
			spec[key] = a.Code
		}
	}
	return b.define(t, mergeSpec(spec, it.Spec), b.manifest && it.Spec != nil)
}

// selectionCode accepts a local code or the entity summary returned by the suggestions endpoint.
func (b *modelBuilder) selectionCode(v any) (string, error) {
	switch x := v.(type) {
	case string:
		return x, nil
	case map[string]any:
		if d, ok := x["domain"].(string); ok && d != b.in.Domain {
			return "", domain.Invalid("關係不能跨業務域")
		}
		if code, ok := x["code"].(string); ok {
			return code, nil
		}
	case float64:
		t, err := termRefByID(b.ctx, b.tx, int64(x))
		if err != nil {
			return "", err
		}
		return t.Domain + ":" + t.Code, nil
	}
	return "", domain.Invalid("需要建議中的來源與目標對象")
}

// accept matches the selected identity against newly computed server suggestions before creating any keys or edges.
func (b *modelBuilder) accept(inputs []SelectedRelation) error {
	if len(inputs) == 0 {
		return domain.Invalid("請選擇要採用的關係")
	}
	for _, sel := range inputs {
		from, err := b.selectionCode(sel.From)
		if err != nil {
			return err
		}
		to, err := b.selectionCode(sel.To)
		if err != nil {
			return err
		}
		a, err := b.lookup(from, "entity")
		if err != nil {
			return err
		}
		z, err := b.lookup(to, "entity")
		if err != nil {
			return err
		}
		suggestions, err := b.suggestRelations(b.ctx, b.tx, fmt.Sprint(a.ID), true, b.freshEvidence)
		if err != nil {
			return err
		}
		found := false
		for _, sg := range suggestions.Suggestions {
			if sg.From.ID == a.ID && sg.To.ID == z.ID && strings.EqualFold(sg.FromColumn, sel.FromColumn) && (sel.ToColumn == "" || strings.EqualFold(sg.ToColumn, sel.ToColumn)) {
				found = true
				if err = b.adopt(sg, sel.Confirm); err != nil {
					return err
				}
				break
			}
		}
		if !found {
			return domain.Invalid("找不到 %s.%s → %s 的關係建議", from, sel.FromColumn, to)
		}
	}
	return nil
}

// autoRelations accepts only supported recommendations and identifies unverifiable candidate keys explicitly.
func (b *modelBuilder) autoRelations(entities []ModelingItem) error {
	seen := map[string]bool{}
	for _, it := range entities {
		t, err := b.primary(it, "entity")
		if err != nil {
			return err
		}
		sg, err := b.suggestRelations(b.ctx, b.tx, fmt.Sprint(t.ID), true, b.freshEvidence)
		if err != nil {
			return err
		}
		for _, v := range sg.Suggestions {
			k := fmt.Sprintf("%d.%s>%d.%s", v.From.ID, v.FromColumn, v.To.ID, v.ToColumn)
			if seen[k] || v.Existing != nil {
				continue
			}
			seen[k] = true
			if v.Status == "unverified" {
				return domain.Invalid("關係 %s.%s → %s 無法抽樣，請明確指定並確認", v.From.Code, v.FromColumn, v.To.Code)
			}
			if v.Status == "recommended" {
				if err = b.adopt(v, false); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// adopt records the sampled edge in the portable import. A published source keeps its edge
// and proof in the pending revision until the existing review workflow publishes it.
func (b *modelBuilder) adopt(sg RelationSuggestion, confirm bool) error {
	from, err := b.GetTerm(b.ctx, b.tx, sg.From.ID)
	if err != nil {
		return err
	}
	b.use(from)
	to, err := b.GetTerm(b.ctx, b.tx, sg.To.ID)
	if err != nil {
		return err
	}
	b.use(to)
	if sg.Existing != nil {
		return nil
	}
	if sg.Status != "recommended" && !confirm {
		return b.question("confirm", "請確認關係 "+from.Name+" → "+to.Name+" 的基數與抽樣結果", []InferOption{{Value: "true", Label: "確認採用"}})
	}
	_, ds, err := b.entityProfile(b.ctx, b.tx, from.ID)
	if err != nil {
		return err
	}
	_, target, err := b.entityProfile(b.ctx, b.tx, to.ID)
	if err != nil {
		return err
	}
	ac, err := column(ds, sg.FromColumn)
	if err != nil {
		return err
	}
	zc, err := column(target, sg.ToColumn)
	if err != nil {
		return err
	}
	a, err := b.attribute(modelField{ds, ac, from}, "identifier", "key", from.Code, false)
	if err != nil {
		return err
	}
	z, err := b.attribute(modelField{target, zc, to}, "identifier", "key", to.Code, true)
	if err != nil {
		return err
	}
	card := sg.Cardinality
	if card == "" {
		card = "many_to_one"
	}
	in := EntityRelationIn{Domain: b.in.Domain, From: from.Code, To: to.Code, Name: &sg.Name, Cardinality: &card, JoinKeys: []JoinKeyIn{{From: a.Code, To: z.Code}}, SetJoinKeys: true}
	// Mutate only the disposable catalog here so path inference sees even a prospective published-source edge.
	if _, err = b.createRelationNow(b.ctx, b.tx, b.actor, in); err != nil {
		return err
	}
	b.in.Relations = append(b.in.Relations, in)
	b.in.Proofs = append(b.in.Proofs, relationProof{From: from.Code, Name: sg.Name, To: to.Code, Suggestion: sg})
	source := "profile"
	confidence := "high"
	if sg.Status != "recommended" {
		source = "user"
		confidence = "medium"
	}
	b.out.Objects = append(b.out.Objects, ModelObject{Code: sg.Name, Name: sg.Name, Type: "entity_relation", Action: "create", Source: source, Confidence: confidence, Parent: from.Code, Spec: map[string]any{"from": from.Code, "to": to.Code, "cardinality": card, "join_keys": in.JoinKeys}})
	return nil
}

// checkDimensionRoute verifies that the chosen role is a real, uniquely named path to the bound entity.
func (b *modelBuilder) checkDimensionRoute(target int64, via []string) error {
	if _, err := domain.ParseVia(stringsAny(via)); err != nil {
		return domain.Invalid("%v", err)
	}
	origins, err := int64Column(b.ctx, b.tx, `SELECT t.id FROM term t JOIN entity_def e ON e.term_id=t.id WHERE t.domain_id=$1 AND `+modelScope, b.domainID, b.plannedCodes(), b.in.ChangeSet)
	if err != nil {
		return err
	}
	check := newChecker(b.ctx, b.tx)
	for _, id := range origins {
		routes, err := check.paths(id)
		if err != nil {
			return err
		}
		if matchPath(routes[target], via) == nil {
			return nil
		}
	}
	return domain.Invalid("無法沿 %s 到達維度所屬對象", strings.Join(via, " → "))
}

// dimension creates a public grouping/filtering attribute with capabilities derived from its column.
func (b *modelBuilder) dimension(it ModelingItem) error {
	t, err := b.primary(it, "dimension")
	if err != nil {
		return err
	}
	f, err := b.field(it.Dataset, it.Column, it.Entity)
	if err != nil {
		return err
	}
	typ := domain.LogicalTypeFor(f.ds.Dialect, f.col.Physical)
	spec := map[string]any{"entity": f.owner.Code, "data_type": typ.DataType, "nullable": f.col.Nullable, "kind": "dimension", "capabilities": stringsAny(domain.Capabilities)}
	phys := strings.ToLower(f.col.Physical)
	if strings.Contains(phys, "text") || strings.Contains(phys, "clob") || strings.Contains(phys, "json") {
		spec["capabilities"] = []any{"filter", "sort"}
	}
	if typ.DataType == "date" || typ.DataType == "datetime" {
		spec["kind"] = "time"
		spec["time_grains"] = stringsAny(domain.TimeGrains)
	}
	if b.created[t.Code] {
		if err = b.define(t, mergeSpec(spec, it.Spec), false); err != nil {
			return err
		}
		if err = b.bind(ManifestBinding{Term: b.in.Domain + "/" + t.Code, Dataset: f.ds.Ref, Field: f.col.Name, Role: ptr("dimension")}); err != nil {
			return err
		}
	} else {
		current, err := b.boundField(t)
		if err != nil {
			return err
		}
		if current.ds.ID != f.ds.ID || current.col.Name != f.col.Name {
			return domain.Conflict("維度 %s 已綁定其他欄位", t.Code)
		}
	}
	if len(it.Via) > 0 || typ.Confidence == "low" {
		extra := map[string]any{}
		if len(it.Via) > 0 {
			if err := b.checkDimensionRoute(f.owner.ID, it.Via); err != nil {
				return err
			}
			extra["modeling_via"] = it.Via
		}
		if typ.Confidence == "low" {
			extra["inferred_physical_type"] = f.col.Physical
			b.out.Issues = append(b.out.Issues, Issue{Path: t.Code, Message: "未知物理類型 " + f.col.Physical + "，暫用 string"})
		}
		b.in.Terms[b.entries[t.Code]].Extra = extra
		if b.created[t.Code] {
			if _, err = b.tx.Exec(b.ctx, "UPDATE term SET extra=$2 WHERE id=$1", t.ID, b.in.Terms[b.entries[t.Code]].Extra); err != nil {
				return err
			}
		}
	}
	if it.Values != nil {
		if v, ok := it.Values.(string); ok && v == "auto" {
			it.FromColumn = true
			it.Values = nil
		}
		it.Dimension = t.Code
		return b.values(it)
	}
	return nil
}

// boundField resolves the primary dataset's unique column for selecting and merging dimension values.
func (b *modelBuilder) boundField(t *TermOut) (modelField, error) {
	a, err := loadAttrDef(b.ctx, b.tx, t.ID)
	if err != nil {
		return modelField{}, err
	}
	if a == nil || a.Entity == nil {
		return modelField{}, domain.Invalid("維度 %s 尚未建模", t.Code)
	}
	target, err := joinProfileTarget(b.ctx, b.tx, *a.Entity, t.ID)
	if err != nil {
		return modelField{}, err
	}
	if target == nil {
		return modelField{}, domain.Invalid("維度 %s 需要唯一有效的欄位綁定", t.Code)
	}
	owner, err := b.GetTerm(b.ctx, b.tx, *a.Entity)
	if err != nil {
		return modelField{}, err
	}
	ds, err := b.loadInferDataset(b.ctx, b.tx, fmt.Sprint(target.Dataset))
	if err != nil {
		return modelField{}, err
	}
	c, err := column(ds, target.Field)
	return modelField{ds, c, owner}, err
}

// missingTerm checks a typed reference; callers distinguish missing vocabulary from a database failure.
func missingTerm(err error) bool {
	var d *domain.Error
	return errors.As(err, &d) && d.Status == 404
}
