package app

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/cjw331819353-ux/SemNexus/internal/store"
)

// FieldBindingIn 術語 → 字段綁定。
type FieldBindingIn struct {
	Priority   int     `json:"priority"`
	Dataset    string  `json:"dataset"`
	Field      string  `json:"field"`
	Role       string  `json:"role"`
	Expression *string `json:"expression"`
	Filter     *string `json:"filter"`
	IsPrimary  bool    `json:"is_primary"`
}

// ValueMappingIn 術語 → 字段取值映射。
type ValueMappingIn struct {
	Dataset  string  `json:"dataset"`
	Field    string  `json:"field"`
	Operator string  `json:"operator"`
	Values   []any   `json:"values"`
	Display  *string `json:"display"`
}

// TermBindings 一個術語的全部綁定。
type TermBindings struct {
	Spec          any           `json:"spec,omitempty"`
	Release       string        `json:"release,omitempty"`
	TermID        int64         `json:"term_id"`
	FieldBindings []bindingJSON `json:"field_bindings"`
	ValueMappings []bindingJSON `json:"value_mappings"`
}

// TermContext 術語完整上下文：術語、已發布別名、有效綁定。
type TermContext struct {
	RuleExplanation     map[string]any     `json:"rule_explanation,omitempty"`
	Release             string             `json:"release,omitempty"`
	EffectiveDimensions []*TermRefOut      `json:"effective_dimensions,omitempty"`
	Term                *TermOut           `json:"term"`
	Aliases             []*AliasBindingOut `json:"aliases"`
	FieldBindings       []bindingJSON      `json:"field_bindings"`
	ValueMappings       []bindingJSON      `json:"value_mappings"`
}

// bindingTarget 是綁定指向的物理位置（與搜索 / 歸一化輸出的 bindings() 一致）。
const bindingTarget = `jsonb_build_object('dataset', q.name, 'dataset_ref', concat_ws(':', src.code, q.name),
	'data_source', src.code, 'dataset_kind', d.kind, 'field', f.name, 'location', f.location,
	'json_path', f.json_path, 'data_type', f.data_type,
	'api', CASE WHEN d.kind = 'api' THEN jsonb_strip_nulls(jsonb_build_object('method', nullif(d.props->>'method', ''),
		'path', nullif(d.props->>'path', ''), 'base_url', nullif(d.props->>'base_url', ''), 'auth', d.props->'auth',
		'auth_mode', d.props->'auth_mode',
		'request_content_type', d.props->'request_content_type', 'response_types', d.props->'response_types')) END)`

const bindingJoins = ` JOIN dataset_field f ON f.id = b.field_id JOIN dataset d ON d.id = f.dataset_id
	LEFT JOIN data_source src ON src.id = d.data_source_id
	CROSS JOIN LATERAL (SELECT concat_ws('.', nullif(d.schema_name, ''), d.table_name) AS name) q`

// fieldBindingRows 按條件查字段綁定（含已失效字段，供管理視圖），主綁定優先。
func fieldBindingRows(ctx context.Context, tx pgx.Tx, cond string, args ...any) ([]bindingJSON, error) {
	return collectBindings(ctx, tx, `SELECT jsonb_build_object('id', b.id, 'term_id', b.term_id, 'role', b.role,
		'expression', b.expression, 'filter', b.filter_expr, 'is_primary', b.is_primary,'priority',b.priority,'verification_state',b.verification_state,'verified_at',b.verified_at,'evidence_id',b.evidence_id) || `+bindingTarget+`
		FROM field_binding b`+bindingJoins+` WHERE `+cond+` ORDER BY b.priority DESC,b.is_primary DESC, b.id`, args...)
}

// valueMappingRows 按條件查值映射（含已失效字段）。
func valueMappingRows(ctx context.Context, tx pgx.Tx, cond string, args ...any) ([]bindingJSON, error) {
	return collectBindings(ctx, tx, `SELECT jsonb_build_object('id', b.id, 'term_id', b.term_id, 'operator', b.operator,
		'values', b.match_values, 'display', b.display,'verification_state',b.verification_state,'verified_at',b.verified_at,'evidence_id',b.evidence_id) || `+bindingTarget+`
		FROM value_mapping b`+bindingJoins+` WHERE `+cond+` ORDER BY b.id`, args...)
}

// collectBindings 執行查詢並收集 JSON 行。
func collectBindings(ctx context.Context, tx pgx.Tx, q string, args ...any) ([]bindingJSON, error) {
	rows, err := tx.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[bindingJSON])
	if out == nil {
		out = []bindingJSON{}
	}
	return out, err
}

// fieldTarget 是綁定校驗需要的字段信息。
type fieldTarget struct {
	id                    int64
	name, location        string
	datasetRef, kind      string
	fieldState, dataState string
}

// resolveField 按數據集引用 + 字段名查字段；API 字段名提示 location.path 格式。
func resolveField(ctx context.Context, tx pgx.Tx, datasetRef, field string) (*fieldTarget, error) {
	dsID, err := datasetID(ctx, tx, datasetRef)
	if err != nil {
		return nil, err
	}
	var ref, kind, dataState string
	if err := tx.QueryRow(ctx, `SELECT concat_ws(':', src.code, concat_ws('.', nullif(d.schema_name, ''), d.table_name)),
		d.kind, d.sync_state FROM dataset d LEFT JOIN data_source src ON src.id = d.data_source_id WHERE d.id = $1`,
		dsID).Scan(&ref, &kind, &dataState); err != nil {
		return nil, err
	}
	f := &fieldTarget{name: field, datasetRef: ref, kind: kind, dataState: dataState}
	err = tx.QueryRow(ctx, `SELECT id, location, sync_state FROM dataset_field WHERE dataset_id = $1 AND name = $2`,
		dsID, field).Scan(&f.id, &f.location, &f.fieldState)
	if store.IsNoRows(err) {
		hint := ""
		if kind == "api" {
			hint = "；API 字段名形如 query.xxx / response.data.xxx"
		}
		return nil, domain.NotFound("字段不存在：%s.%s%s", ref, field, hint)
	}
	return f, err
}

// paramLocations 是 API 的請求參數位置。
var paramLocations = []string{"query", "path", "header", "cookie", "body"}

// checkBindingTarget 綁定合法性：不能綁到已失效字段；API 的指標 / 維度必須是響應字段，過濾條件必須是請求參數。
func checkBindingTarget(f *fieldTarget, role *string) error {
	if f.fieldState != "active" || f.dataState != "active" {
		return domain.Invalid("字段已在數據源中消失（sync_state=missing）：%s.%s", f.datasetRef, f.name)
	}
	if f.kind != "api" || role == nil {
		return nil
	}
	if (*role == "metric" || *role == "dimension") && f.location != "response" {
		return domain.Invalid("API 的 %s 綁定必須指向響應字段（response.*），當前是 %s", *role, f.location)
	}
	if *role == "filter" && !slices.Contains(paramLocations, f.location) {
		return domain.Invalid("API 的 filter 綁定必須指向請求參數（query/path/header/body），當前是 %s", f.location)
	}
	return nil
}

// AddFieldBinding 給術語添加字段綁定。
func (s *Service) AddFieldBinding(ctx context.Context, tx pgx.Tx, actor domain.Principal, termID int64, in FieldBindingIn) (bindingJSON, error) {
	t, err := s.GetTerm(ctx, tx, termID)
	if err != nil {
		return nil, err
	}
	f, err := resolveField(ctx, tx, in.Dataset, in.Field)
	if err != nil {
		return nil, err
	}
	if err := checkBindingTarget(f, &in.Role); err != nil {
		return nil, err
	}
	var id int64
	if err := tx.QueryRow(ctx, `INSERT INTO field_binding (term_id, field_id, role, expression, filter_expr, is_primary,priority)
		VALUES ($1, $2, $3, $4, $5, $6,$7) RETURNING id`, t.ID, f.id, in.Role, in.Expression, in.Filter, in.IsPrimary, in.Priority).Scan(&id); err != nil {
		return nil, err
	}
	if err := enqueueTerm(ctx, tx, t.ID); err != nil { // 數據集過濾依賴綁定
		return nil, err
	}
	if err := audit(ctx, tx, actor, "add_field_binding", "term", &t.ID, in); err != nil {
		return nil, err
	}
	rows, err := fieldBindingRows(ctx, tx, "b.id = $1", id)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return rows[0], nil
}

// AddValueMapping 給術語添加值映射。
func (s *Service) AddValueMapping(ctx context.Context, tx pgx.Tx, actor domain.Principal, termID int64, in ValueMappingIn) (bindingJSON, error) {
	t, err := s.GetTerm(ctx, tx, termID)
	if err != nil {
		return nil, err
	}
	f, err := resolveField(ctx, tx, in.Dataset, in.Field)
	if err != nil {
		return nil, err
	}
	if err := checkBindingTarget(f, nil); err != nil {
		return nil, err
	}
	var id int64
	if err := tx.QueryRow(ctx, `INSERT INTO value_mapping (term_id, field_id, operator, match_values, display)
		VALUES ($1, $2, $3, $4, $5) RETURNING id`, t.ID, f.id, in.Operator, in.Values, in.Display).Scan(&id); err != nil {
		return nil, err
	}
	if err := enqueueTerm(ctx, tx, t.ID); err != nil {
		return nil, err
	}
	if err := audit(ctx, tx, actor, "add_value_mapping", "term", &t.ID, in); err != nil {
		return nil, err
	}
	rows, err := valueMappingRows(ctx, tx, "b.id = $1", id)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return rows[0], nil
}

// ListFieldBindings 術語的全部字段綁定（含已失效，便於修復）。
func (s *Service) ListFieldBindings(ctx context.Context, tx pgx.Tx, termID int64) ([]bindingJSON, error) {
	return fieldBindingRows(ctx, tx, bindingReadScope(ctx), termID)
}

// ListValueMappings 術語的全部值映射（含已失效）。
func (s *Service) ListValueMappings(ctx context.Context, tx pgx.Tx, termID int64) ([]bindingJSON, error) {
	return valueMappingRows(ctx, tx, bindingReadScope(ctx), termID)
}

// bindingReadScope 讓綁定管理讀取與消費介面使用相同的受限屬性遮蔽，亦保護取值所屬的屬性。
func bindingReadScope(ctx context.Context) string {
	if domain.RequestPrincipal(ctx).Has("reviewer") {
		return "b.term_id=$1"
	}
	return `b.term_id=$1 AND NOT EXISTS(SELECT FROM attribute_def a WHERE a.sensitivity='restricted' AND (a.term_id=b.term_id OR a.term_id IN(SELECT to_term_id FROM term_relation WHERE from_term_id=b.term_id AND rel_type='value_of')))`
}

// DeleteFieldBinding 刪除字段綁定。
func (s *Service) DeleteFieldBinding(ctx context.Context, tx pgx.Tx, actor domain.Principal, id int64) error {
	return deleteBindingRow(ctx, tx, actor, "field_binding", "字段綁定不存在：%d", id)
}

// DeleteValueMapping 刪除值映射。
func (s *Service) DeleteValueMapping(ctx context.Context, tx pgx.Tx, actor domain.Principal, id int64) error {
	return deleteBindingRow(ctx, tx, actor, "value_mapping", "值映射不存在：%d", id)
}

// deleteBindingRow 刪除一條綁定 / 映射並觸發術語重建索引。
func deleteBindingRow(ctx context.Context, tx pgx.Tx, actor domain.Principal, table, notFound string, id int64) error {
	var termID int64
	err := tx.QueryRow(ctx, `DELETE FROM `+table+` WHERE id = $1 RETURNING term_id`, id).Scan(&termID)
	if store.IsNoRows(err) {
		return domain.NotFound(notFound, id)
	}
	if err != nil {
		return err
	}
	if err := enqueueTerm(ctx, tx, termID); err != nil {
		return err
	}
	return audit(ctx, tx, actor, "delete", table, &id, nil)
}

// LookupBindings 批量取術語的有效綁定（NL2SQL 專用），可限定數據集；按請求順序返回，重複 id 合併。
func (s *Service) LookupBindings(ctx context.Context, tx pgx.Tx, termIDs []int64, dataset, release string) ([]TermBindings, error) {
	release, err := releaseForIDs(ctx, tx, release, termIDs)
	if err != nil {
		return nil, err
	}
	f, err := s.scope(ctx, tx, nil, dataset, release)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for _, id := range termIDs {
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	m := s.newModelReader(ctx, tx, f.ReleaseID)
	specs, err := m.specSummaries(ids)
	if err != nil {
		return nil, err
	}
	bound, err := f.queryBindings(ctx, tx, ids, true)
	if err != nil {
		return nil, err
	}
	out := make([]TermBindings, 0, len(ids))
	for _, id := range ids {
		b, ok := bound[id]
		if f.ReleaseID != 0 && !ok {
			return nil, domain.NotFound("術語 %d 不在發布 %s 中", id, release)
		}
		out = append(out, TermBindings{Spec: specs[id], Release: release, TermID: id, FieldBindings: b.Fields, ValueMappings: b.Values})
	}
	return out, nil
}

// GetTermContext 術語完整上下文：術語、已發布別名、有效綁定。
func (s *Service) GetTermContext(ctx context.Context, tx pgx.Tx, termID int64) (*TermContext, error) {
	t, err := s.TermWithSpec(ctx, tx, termID)
	if err != nil {
		return nil, err
	}
	t.Revision = nil // 消費上下文只展開目前的術語及 spec。
	all, err := s.ListAliases(ctx, tx, termID)
	if err != nil {
		return nil, err
	}
	published := []*AliasBindingOut{}
	for _, a := range all {
		if a.Status == "published" {
			published = append(published, a)
		}
	}
	bound, err := bindings(ctx, tx, []int64{termID}, 0, true)
	if err != nil {
		return nil, err
	}
	b := bound[termID]
	return &TermContext{Term: t, Aliases: published, FieldBindings: b.Fields, ValueMappings: b.Values}, nil
}

// TermContextInRelease 讀取完整的凍結術語，以相同界面供 SDK 與 MCP 消費。
func (s *Service) TermContextInRelease(ctx context.Context, tx pgx.Tx, id int64, release string) (*TermContext, error) {
	release, err := releaseForIDs(ctx, tx, release, []int64{id})
	if err != nil {
		return nil, err
	}
	rid, err := s.releaseID(ctx, tx, release)
	if err != nil {
		return nil, err
	}
	out, err := s.newModelReader(ctx, tx, rid).context(id)
	if err == nil {
		out.Release = release
	}
	return out, err
}
