// Package app expands the short modeling forms into ordinary, reviewable metamodel definitions.
package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/jackc/pgx/v5"
)

// ModelingItem is shared by the interactive forms and v3 manifests. Column accepts
// table.column, or a field name paired with dataset (including dotted API field names).
type ModelingItem struct {
	Domain         string              `json:"domain"`
	Code           string              `json:"code"`
	Name           string              `json:"name"`
	Aliases        []string            `json:"aliases"`
	Definition     *string             `json:"definition"`
	Dataset        string              `json:"dataset"`
	Table          string              `json:"table"`
	Column         string              `json:"column"`
	Key            any                 `json:"key"`
	Time           string              `json:"time"`
	TemporalMode   string              `json:"temporal_mode"`
	TimeAttr       string              `json:"time_attr"`
	Entity         string              `json:"entity"`
	Aggregation    string              `json:"aggregation"`
	Formula        string              `json:"formula"`
	Base           string              `json:"base"`
	Filters        []string            `json:"filters"`
	TimePeriod     string              `json:"time_period"`
	Comparison     any                 `json:"comparison"`
	Dimension      string              `json:"dimension"`
	Values         any                 `json:"values"`
	FromColumn     bool                `json:"from_column"`
	TopN           int                 `json:"top_n"`
	DimensionPaths map[string][]string `json:"dimension_paths"`
	Routes         []DimensionRoute    `json:"routes"`
	Via            []string            `json:"via"`
	Conditions     []ModelCondition    `json:"conditions"`
	Parameters     []domain.Parameter  `json:"parameters"`
	Suggestions    []SelectedRelation  `json:"suggestions"`
	Spec           map[string]any      `json:"spec"`
	ChangeSet      string              `json:"change_set"`
}

// DimensionRoute names one business interpretation of a physical column reached by a specific path.
type DimensionRoute struct {
	Name string   `json:"name"`
	Code string   `json:"code"`
	Via  []string `json:"via"`
}

// ModelCondition keeps physical comparisons distinct from business value selections.
type ModelCondition struct {
	Dimension string `json:"dimension"`
	Dataset   string `json:"dataset"`
	Column    string `json:"column"`
	Op        string `json:"op"`
	Value     any    `json:"value"`
	Values    []any  `json:"values"`
}

// SelectedRelation identifies the columns to adopt. The server obtains its own evidence.
type SelectedRelation struct {
	From       any    `json:"from"`
	To         any    `json:"to"`
	FromColumn string `json:"from_column"`
	ToColumn   string `json:"to_column"`
	Confirm    bool   `json:"confirm"`
}

// ModelingBatch holds the ordered input groups and optional expert v2 definitions.
type ModelingBatch struct {
	ModelImport
	Groups        map[string][]ModelingItem
	AutoRelations bool
	Manifest      bool
}

// ModelObject reports the portable spec and its origin; scratch transaction IDs are never returned.
type ModelObject struct {
	Code       string         `json:"code"`
	Name       string         `json:"name"`
	Type       string         `json:"term_type"`
	Visibility string         `json:"visibility,omitempty"`
	Action     string         `json:"action"`
	Source     string         `json:"source"`
	Confidence string         `json:"confidence"`
	Parent     string         `json:"parent,omitempty"`
	Spec       map[string]any `json:"spec,omitempty"`
}

// ModelingOut contains both unanswered decisions and the exact transformations seen by the reviewer.
type ModelingOut struct {
	Applied     bool                 `json:"applied"`
	ChangeSet   string               `json:"change_set"`
	Objects     []ModelObject        `json:"objects"`
	Questions   []InferQuestion      `json:"questions"`
	Issues      []Issue              `json:"issues"`
	Suggestions []RelationSuggestion `json:"suggestions,omitempty"`
	Samples     []ModelSample        `json:"samples,omitempty"`
	Predicate   string               `json:"predicate,omitempty"`
	Expanded    map[string]any       `json:"expanded,omitempty"`
	Report      *ModelImportOut      `json:"-"`
}

// modelBuilder materializes prospective terms only inside a disposable savepoint.
// This lets later fields, paths and rules use the regular resolvers even on an empty domain.
type modelBuilder struct {
	*Service
	ctx           context.Context
	tx            pgx.Tx
	actor         domain.Principal
	in            ModelImport
	out           *ModelingOut
	freshEvidence bool
	domainID      int64
	entries       map[string]int
	created       map[string]bool
	objects       map[string]int
	manifest      bool
	newMetrics    map[string]bool
	metricRoutes  map[string]map[string][]string
}

// modelCode supplies a stable, bounded code for names or physical identifiers that are not valid codes.
func modelCode(prefix, name string) string {
	lower := strings.ToLower(name)
	if domain.TermCodePattern.MatchString(lower) {
		return lower
	}
	hash := sha256.Sum256([]byte(name))
	return fmt.Sprintf("%s_%x", prefix, hash[:8])
}

// stringsAny builds a JSON-shaped list for the existing spec parser.
func stringsAny(in []string) []any {
	out := make([]any, len(in))
	for i, v := range in {
		out[i] = v
	}
	return out
}

// specMap converts the expanded read representation back to the JSON shape accepted by saveSpec.
func specMap(v any) (map[string]any, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	err = json.Unmarshal(b, &out)
	return out, err
}

// lookup finds an existing non-deprecated term by local code or business name, rejecting ambiguous names.
func (b *modelBuilder) lookup(ref string, types ...string) (*TermOut, error) {
	if dom, code, ok := strings.Cut(ref, ":"); ok {
		if dom != b.in.Domain {
			return nil, domain.Invalid("建模引用必須位於業務域 %s", b.in.Domain)
		}
		ref = code
	}
	var ids []int64
	rows, err := b.tx.Query(b.ctx, `SELECT id FROM term WHERE domain_id=$1 AND (code=$2 OR name=$2 OR id::text=$2) AND status<>'deprecated' AND (cardinality($3::text[])=0 OR term_type=ANY($3)) ORDER BY (code=$2) DESC,id LIMIT 2`, b.domainID, ref, append([]string{}, types...))
	if err != nil {
		return nil, err
	}
	ids, err = pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, domain.NotFound("找不到術語 %s", ref)
	}
	t, err := b.GetTerm(b.ctx, b.tx, ids[0])
	if err == nil && len(ids) > 1 && t.Code != ref {
		return nil, domain.Invalid("名稱 %s 不唯一，請指定編碼", ref)
	}
	return t, err
}

// remember adds a single portable declaration and preview row per term. Existing rows are
// referenced without repatching their user-maintained definitions or enrolling unrelated revisions.
func (b *modelBuilder) remember(t *TermOut, in TermCreate, parent, source, confidence string, created bool) {
	if _, ok := b.entries[t.Code]; ok {
		return
	}
	b.entries[t.Code] = len(b.in.Terms)
	b.in.Terms = append(b.in.Terms, in)
	action := "reuse"
	if created {
		action = "create"
		b.created[t.Code] = true
	} else {
		b.in.Reuse[t.Code] = true
	}
	if created && parent != "" {
		b.in.Parents[t.Code] = parent
	}
	b.objects[t.Code] = len(b.out.Objects)
	b.out.Objects = append(b.out.Objects, ModelObject{Code: t.Code, Name: t.Name, Type: t.TermType, Visibility: t.Visibility, Action: action, Source: source, Confidence: confidence, Parent: parent})
}

// declare reserves the term identity before its spec, allowing entity keys, forward formula
// references and analysis contracts to use standard typed references throughout expansion.
func (b *modelBuilder) declare(in TermCreate, parent, source, confidence string) (*TermOut, error) {
	in.Domain = b.in.Domain
	if !domain.TermCodePattern.MatchString(in.Code) || strings.TrimSpace(in.Name) == "" || utf8.RuneCountInString(in.Name) > 256 {
		return nil, domain.Invalid("術語需要合法的編碼及名稱：%s", in.Code)
	}
	var id int64
	err := b.tx.QueryRow(b.ctx, "SELECT id FROM term WHERE domain_id=$1 AND code=$2", b.domainID, in.Code).Scan(&id)
	if err == nil {
		t, err := b.GetTerm(b.ctx, b.tx, id)
		if err != nil {
			return nil, err
		}
		if t.TermType != in.TermType || t.Status == "deprecated" {
			return nil, domain.Conflict("術語 %s 的類型或狀態與建模不符", in.Code)
		}
		b.remember(t, in, parent, source, confidence, false)
		return t, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	if parent != "" {
		in.Origin = "generated"
	}
	if in.Visibility == "" {
		in.Visibility = DefaultVisibility(in.TermType, specKind(in.Spec), len(in.Aliases) > 0)
		in.GovernanceKeys = append(in.GovernanceKeys, "visibility")
	}
	stub := in
	stub.Spec = nil
	t, err := b.CreateTerm(b.ctx, b.tx, b.actor, stub)
	if err != nil {
		return nil, err
	}
	b.remember(t, in, parent, source, confidence, true)
	return t, nil
}

// use records an existing dependency in the preview without touching its definition.
func (b *modelBuilder) use(t *TermOut) {
	b.remember(t, TermCreate{Domain: t.Domain, Code: t.Code, Name: t.Name, TermType: t.TermType, Governance: t.Governance}, "", "metadata", "high", false)
}

// define writes the planned spec to the scratch catalog and keeps the portable input for v2 import.
// Only explicit manifest definitions and model-managed updates can change an existing term.
func (b *modelBuilder) define(t *TermOut, spec map[string]any, update bool) error {
	if !b.created[t.Code] && !update {
		return nil
	}
	idx := b.entries[t.Code]
	in := &b.in.Terms[idx]
	checkExisting := b.in.Reuse[t.Code] && !b.manifest
	var before string
	if checkExisting {
		current, err := b.loadSpec(b.ctx, b.tx, t)
		if err != nil {
			return err
		}
		before = canonical(current)
	}
	if err := b.saveSpec(b.ctx, b.tx, t, spec); err != nil {
		return err
	}
	if checkExisting {
		after, err := b.loadSpec(b.ctx, b.tx, t)
		if err != nil {
			return err
		}
		if before == canonical(after) {
			return nil
		}
	}
	in.Spec = spec
	delete(b.in.Reuse, t.Code)
	obj := &b.out.Objects[b.objects[t.Code]]
	obj.Spec = spec
	if !b.created[t.Code] {
		obj.Action = "update"
	}
	return nil
}

// bind records the physical mapping and installs it in the scratch catalog for subsequent inference.
func (b *modelBuilder) bind(it ManifestBinding) error {
	action, _, err := b.applyManifestItem(b.ctx, b.tx, it)
	if err == nil {
		b.in.Bindings = append(b.in.Bindings, it)
		kind := "field_binding"
		source := "metadata"
		spec := map[string]any{"dataset": it.datasetRef(), "field": it.Field}
		if it.Role != nil {
			spec["role"] = *it.Role
		} else {
			kind = "value_mapping"
			source = "user"
			spec["operator"] = it.Operator
			spec["values"] = it.Values
		}
		if action == "unchanged" {
			action = "reuse"
		}
		b.out.Objects = append(b.out.Objects, ModelObject{Code: it.Term + "@" + it.datasetRef() + "." + it.Field, Name: it.Field, Type: kind, Action: action, Parent: strings.TrimPrefix(it.Term, b.in.Domain+"/"), Spec: spec, Source: source, Confidence: "high"})
	}
	return err
}

// question adds a structured choice to the preview. The caller rolls back the complete batch.
func (b *modelBuilder) question(field, prompt string, options []InferOption) error {
	b.out.Questions = append(b.out.Questions, InferQuestion{Field: field, Prompt: prompt, Options: options})
	return errModelQuestion
}

var errModelQuestion = errors.New("modeling needs an answer")

// primary builds the user-facing term and preserves aliases as ordinary reviewable alias bindings.
func (b *modelBuilder) primary(it ModelingItem, typ string) (*TermOut, error) {
	code := it.Code
	if code == "" {
		code = modelCode(typ, it.Name)
	}
	in := TermCreate{Code: code, Name: it.Name, Definition: it.Definition, TermType: typ, Governance: Governance{Visibility: "public"}, GovernanceKeys: []string{"visibility"}}
	for _, a := range it.Aliases {
		if strings.TrimSpace(a) == "" || utf8.RuneCountInString(a) > 256 {
			return nil, domain.Invalid("別名需為 1 到 256 字")
		}
		in.Aliases = append(in.Aliases, AliasIn{Text: a, AliasType: "synonym"})
	}
	return b.declare(in, "", "user", "high")
}

// modelingChangeCode reuses this writer's open modeling batch in the domain, or allocates a new code.
// Callers hold the domain lock so concurrent requests from the same writer join one batch.
func modelingChangeCode(ctx context.Context, tx pgx.Tx, actor string, domainID int64) (string, error) {
	var code string
	err := tx.QueryRow(ctx, `SELECT g.code FROM change_set g
		WHERE g.state='open' AND g.created_by=$1 AND left(g.code,6)='model_'
		AND EXISTS(SELECT FROM change_set_item i JOIN term t ON t.id=i.term_id WHERE i.change_set_id=g.id AND t.domain_id=$2)
		ORDER BY g.id DESC LIMIT 1`, actor, domainID).Scan(&code)
	if errors.Is(err, pgx.ErrNoRows) {
		return "model_" + strings.ToLower(rand.Text()[:16]), nil
	}
	return code, err
}

// RunModeling projects the current open batch in a savepoint, expands the inputs, then passes
// only portable declarations through the existing atomic importer. Dry runs never commit drafts or evidence.
func (s *Service) RunModeling(ctx context.Context, tx pgx.Tx, p domain.Principal, req ModelingBatch, dry bool) (*ModelingOut, error) {
	d, err := s.GetDomain(ctx, tx, req.Domain)
	if err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, "SELECT id FROM business_domain WHERE id=$1 FOR UPDATE", d.ID); err != nil {
		return nil, err
	}
	if req.ChangeSet == "" {
		req.ChangeSet, err = modelingChangeCode(ctx, tx, p.Name, d.ID)
		if err != nil {
			return nil, err
		}
	}
	if !domain.CodePattern.MatchString(req.ChangeSet) {
		return nil, domain.Invalid("變更集編碼無效")
	}
	sp, err := tx.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer sp.Rollback(ctx)
	out := &ModelingOut{ChangeSet: req.ChangeSet, Objects: []ModelObject{}, Questions: []InferQuestion{}, Issues: []Issue{}}
	b := &modelBuilder{Service: s, ctx: ctx, tx: sp, actor: p, freshEvidence: !dry, domainID: d.ID, out: out, manifest: req.Manifest, entries: map[string]int{}, created: map[string]bool{}, objects: map[string]int{}, newMetrics: map[string]bool{}, metricRoutes: map[string]map[string][]string{}, in: ModelImport{Domain: d.Code, Version: 2, ChangeSet: req.ChangeSet, Parents: map[string]string{}, Reuse: map[string]bool{}}}
	if req.ChangeSet != "" {
		var exists bool
		if err = sp.QueryRow(ctx, "SELECT EXISTS(SELECT FROM change_set WHERE code=$1 AND state='open')", req.ChangeSet).Scan(&exists); err != nil {
			return nil, err
		}
		if exists {
			g, err := loadChange(ctx, sp, req.ChangeSet)
			if err != nil {
				return nil, err
			}
			if err = s.stageChange(ctx, sp, p, g); err != nil {
				return nil, err
			}
		}
	}
	err = b.expand(req)
	if errors.Is(err, errModelQuestion) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	if req.Manifest {
		out.Expanded, err = b.expandedManifest()
		if err != nil {
			return nil, err
		}
	}
	if err = sp.Rollback(ctx); err != nil {
		return nil, err
	}
	report, err := s.ImportModel(ctx, tx, p, b.in, dry)
	if err != nil {
		return nil, err
	}
	// Scratch term IDs are never valid links outside this request.
	for i := range out.Suggestions {
		for _, r := range []*TermRefOut{&out.Suggestions[i].From, &out.Suggestions[i].To} {
			if b.created[r.Code] {
				r.ID = 0
				for _, item := range report.Items {
					if item.Kind == "entity" && item.Code == r.Code {
						r.ID = item.ID
						break
					}
				}
			}
		}
	}
	out.Report = report
	out.Applied = report.Applied
	out.Issues = append(out.Issues, report.Warnings...)
	if report.Errors > 0 {
		out.Issues = append(out.Issues, Issue{Path: "model", Message: report.Detail})
	}
	for _, item := range report.Items {
		if i, ok := b.objects[item.Code]; ok && item.Kind != "entity_relation" {
			if item.Action == "unchanged" {
				out.Objects[i].Action = "reuse"
			} else {
				out.Objects[i].Action = item.Action
			}
		}
	}
	return out, nil
}

// expand registers forward references first, then materializes owners, bindings, edges,
// dimensions, predicates and metrics in the order their physical evidence becomes available.
func (b *modelBuilder) expand(req ModelingBatch) error {
	var dimensions []ModelingItem
	names := map[string]bool{}
	for _, it := range req.Groups["dimensions"] {
		if len(it.Routes) == 0 {
			dimensions = append(dimensions, it)
			continue
		}
		if len(it.Via) > 0 || len(it.Routes) < 2 || len(it.Routes) > 16 {
			return domain.Invalid("多路徑維度需要 2 到 16 個具名路徑，請在各路徑指定 via")
		}
		paths := map[string]bool{}
		for _, route := range it.Routes {
			key := strings.Join(route.Via, "/")
			if key == "" || paths[key] || strings.TrimSpace(route.Name) == "" {
				return domain.Invalid("每個維度都需要名稱與不同的關係路徑")
			}
			paths[key] = true
			variant := it
			variant.Name, variant.Via, variant.Code, variant.Routes = route.Name, route.Via, route.Code, nil
			if variant.Code == "" {
				variant.Code = modelCode("dimension", route.Name)
			}
			if names[variant.Code] {
				return domain.Invalid("路徑維度編碼重複：%s", variant.Code)
			}
			names[variant.Code] = true
			dimensions = append(dimensions, variant)
		}
	}
	req.Groups["dimensions"] = dimensions
	for _, t := range req.Terms {
		if _, err := b.declare(t, "", "user", "high"); err != nil {
			return err
		}
	}
	for _, group := range []string{"entities", "dimensions", "qualifiers", "metrics"} {
		typ := map[string]string{"entities": "entity", "dimensions": "dimension", "qualifiers": "rule", "metrics": "metric"}[group]
		for _, it := range req.Groups[group] {
			if _, err := b.primary(it, typ); err != nil {
				return err
			}
		}
	}
	// Expert declarations may refer to short-form terms registered above.
	for _, in := range req.Terms {
		t, err := b.lookup(in.Code)
		if err != nil {
			return err
		}
		if in.TermType == "attribute" && in.Spec != nil && in.Spec["data_type"] == nil {
			for _, binding := range req.Bindings {
				if binding.Term == req.Domain+"/"+in.Code {
					ds, err := b.loadInferDataset(b.ctx, b.tx, binding.datasetRef())
					if err != nil {
						return err
					}
					c, err := column(ds, binding.Field)
					if err != nil {
						return err
					}
					in.Spec["data_type"] = domain.LogicalTypeFor(ds.Dialect, c.Physical).DataType
					break
				}
			}
		}
		if err = b.define(t, in.Spec, true); err != nil {
			return err
		}
	}
	for _, it := range req.Bindings {
		if err := b.bind(it); err != nil {
			return err
		}
	}
	for _, it := range req.Groups["entities"] {
		if err := b.entity(it); err != nil {
			return err
		}
	}
	for _, rel := range req.Relations {
		if _, _, err := b.importRelation(b.ctx, b.tx, b.actor, rel); err != nil {
			return err
		}
		b.in.Relations = append(b.in.Relations, rel)
	}
	for _, rel := range req.TermRelations {
		if err := b.importTermRelation(b.ctx, b.tx, b.actor, b.in.Domain, rel); err != nil {
			return err
		}
		b.in.TermRelations = append(b.in.TermRelations, rel)
	}
	for _, it := range req.Groups["relations"] {
		if err := b.accept(it.Suggestions); err != nil {
			return err
		}
	}
	if req.AutoRelations {
		if err := b.autoRelations(req.Groups["entities"]); err != nil {
			return err
		}
	}
	for _, group := range []string{"dimensions", "dimension-values", "qualifiers", "metrics"} {
		for _, it := range req.Groups[group] {
			var err error
			switch group {
			case "dimensions":
				err = b.dimension(it)
			case "dimension-values":
				err = b.values(it)
			case "qualifiers":
				err = b.qualifier(it)
			case "metrics":
				err = b.metric(it)
			}
			if err != nil {
				return err
			}
		}
	}
	if !req.Manifest {
		var owners []int64
		for _, group := range []string{"entities", "dimensions"} {
			for _, it := range req.Groups[group] {
				typ := "entity"
				if group == "dimensions" {
					typ = "dimension"
				}
				t, err := b.primary(it, typ)
				if err != nil {
					return err
				}
				id := t.ID
				if typ == "dimension" {
					attr, err := loadAttrDef(b.ctx, b.tx, id)
					if err != nil {
						return err
					}
					if attr == nil || attr.Entity == nil {
						continue
					}
					id = *attr.Entity
				}
				if !slices.Contains(owners, id) {
					owners = append(owners, id)
				}
			}
		}
		for _, id := range owners {
			sg, err := b.SuggestRelations(b.ctx, b.tx, fmt.Sprint(id), true)
			if err != nil {
				return err
			}
			b.out.Suggestions = append(b.out.Suggestions, sg.Suggestions...)
		}
	}
	if len(req.Groups["metrics"])+len(req.Groups["relations"])+len(req.Groups["dimensions"]) == 0 && !req.AutoRelations {
		return nil
	}
	if slices.ContainsFunc(req.Terms, func(t TermCreate) bool { return t.TermType == "model" }) {
		return nil
	}
	return b.refreshContracts()
}

// mergeSpec overlays an explicit expert override onto inferred defaults without sharing input maps.
func mergeSpec(inferred, explicit map[string]any) map[string]any {
	out := maps.Clone(inferred)
	if out == nil {
		out = map[string]any{}
	}
	maps.Copy(out, explicit)
	return out
}
