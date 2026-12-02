package app

// 統一語義元模型（M5.1，docs/11-semantic-metamodel.md）：術語的結構化定義 spec 的讀寫。
//
// 術語仍是唯一的語義對象；按 term_type 掛一張詳情表：
//   entity → entity_def，attribute / dimension → attribute_def，metric → metric_def（+ modifier / dimension），rule → rule_def。
// spec 中引用其他術語時接受整數 id、"code"（同業務域）、"domain:code" 或帶 id 的對象，存儲時一律為 term id；
// 輸出時展開為 {id, domain, code, name, term_type, status}，因此 GET 的結果可以原樣 PATCH 回去。
//
// 保存分兩級校驗：
//   1. 保存時（422）：結構、枚舉、引用存在且類型正確、指標引用無環 —— 草稿可以不完整；
//   2. 提交 / 審批時（ValidateTerm）：完整性與一致性，見 metamodel_validate.go。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/cjw331819353-ux/SemNexus/internal/store"
)

// ---------------- 術語引用 ----------------

// metaTerm 是元模型校驗與展開引用時用到的術語摘要。
type metaTerm struct {
	ID       int64
	DomainID int64
	Domain   string
	Code     string
	Name     string
	TermType string
	Status   string
}

// TermRefOut 是 spec 中引用其他術語時的輸出形式。
type TermRefOut struct {
	Via      []string `json:"via,omitempty"`
	ID       int64    `json:"id"`
	Domain   string   `json:"domain"`
	Code     string   `json:"code"`
	Name     string   `json:"name"`
	TermType string   `json:"term_type"`
	Status   string   `json:"status"`
}

// ref 轉為輸出形式。
func (m *metaTerm) ref() *TermRefOut {
	return &TermRefOut{ID: m.ID, Domain: m.Domain, Code: m.Code, Name: m.Name, TermType: m.TermType, Status: m.Status}
}

// label 返回 domain:code，用於錯誤信息。
func (m *metaTerm) label() string { return m.Domain + ":" + m.Code }

const metaSelect = `SELECT t.id, t.domain_id, d.code, t.code, t.name, t.term_type, t.status
	FROM term t JOIN business_domain d ON d.id = t.domain_id`

// loadMetaTerms 一次性讀取多個術語的摘要；不存在的 id 不出現在結果中。
func loadMetaTerms(ctx context.Context, tx pgx.Tx, ids []int64) (map[int64]*metaTerm, error) {
	out := map[int64]*metaTerm{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := tx.Query(ctx, metaSelect+` WHERE t.id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		m := &metaTerm{}
		if err := rows.Scan(&m.ID, &m.DomainID, &m.Domain, &m.Code, &m.Name, &m.TermType, &m.Status); err != nil {
			return nil, err
		}
		out[m.ID] = m
	}
	return out, rows.Err()
}

// getMetaTerm 讀取單個術語摘要，不存在返回 404。
func getMetaTerm(ctx context.Context, tx pgx.Tx, id int64) (*metaTerm, error) {
	m, err := loadMetaTerms(ctx, tx, []int64{id})
	if err != nil {
		return nil, err
	}
	if m[id] == nil {
		return nil, domain.NotFound("術語不存在：%d", id)
	}
	return m[id], nil
}

// refResolver 把請求中的術語引用解析為術語，並累積校驗錯誤（最後一次性返回 422）。
type refResolver struct {
	ctx      context.Context
	tx       pgx.Tx
	domainID int64 // 省略業務域的引用（"code"）按這個業務域解析；0 表示必須寫全 domain:code 或 id
	errs     []string
}

// fail 記錄一條字段錯誤。
func (r *refResolver) fail(path, format string, args ...any) {
	r.errs = append(r.errs, path+": "+fmt.Sprintf(format, args...))
}

// err 返回累積的校驗錯誤（沒有則為 nil）。
func (r *refResolver) err() error {
	if len(r.errs) == 0 {
		return nil
	}
	return domain.Invalid("%s", strings.Join(r.errs, "; "))
}

// resolve 解析一個引用：整數 id、"code"、"domain:code" 或帶 id 的對象。
// types 非空時要求術語類型屬於其中之一。引用無效時記錄錯誤並返回 nil；只有數據庫錯誤才返回 error。
func (r *refResolver) resolve(v any, path string, types ...string) (*metaTerm, error) {
	var id int64
	switch x := v.(type) {
	case float64:
		if x <= 0 || x != float64(int64(x)) {
			r.fail(path, "術語 id 必須是正整數")
			return nil, nil
		}
		id = int64(x)
	case int64:
		id = x
	case map[string]any:
		f, ok := x["id"].(float64)
		if !ok || f <= 0 || f != float64(int64(f)) {
			r.fail(path, "引用對象必須帶正整數 id")
			return nil, nil
		}
		id = int64(f)
	case string:
		dcode, code, cross := strings.Cut(strings.TrimSpace(x), ":")
		var err error
		switch {
		case cross:
			err = r.tx.QueryRow(r.ctx, `SELECT t.id FROM term t JOIN business_domain d ON d.id = t.domain_id
				WHERE d.code = $1 AND t.code = $2`, dcode, code).Scan(&id)
		case r.domainID == 0:
			r.fail(path, "請寫成 domain:code 或術語 id：%s", x)
			return nil, nil
		default:
			err = r.tx.QueryRow(r.ctx, `SELECT id FROM term WHERE domain_id = $1 AND code = $2`,
				r.domainID, dcode).Scan(&id)
		}
		if store.IsNoRows(err) {
			r.fail(path, "術語不存在：%s", x)
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
	default:
		r.fail(path, "必須是術語引用（id、code 或 domain:code）")
		return nil, nil
	}
	m, err := loadMetaTerms(r.ctx, r.tx, []int64{id})
	if err != nil {
		return nil, err
	}
	t := m[id]
	if t == nil {
		r.fail(path, "術語不存在：%d", id)
		return nil, nil
	}
	if len(types) > 0 && !slices.Contains(types, t.TermType) {
		r.fail(path, "%s 的類型是 %s，這裡需要 %s", t.label(), t.TermType, strings.Join(types, " / "))
		return nil, nil
	}
	return t, nil
}

// ---------------- spec 讀取器 ----------------

// specReader 按字段讀取 spec 對象，記錄讀過的字段以便拒絕未知字段。
type specReader struct {
	m    map[string]any
	path string
	r    *refResolver
	seen map[string]bool
}

// newSpecReader 構造讀取器；path 是錯誤信息中的字段前綴（如 "spec"）。
func newSpecReader(m map[string]any, path string, r *refResolver) *specReader {
	return &specReader{m: m, path: path, r: r, seen: map[string]bool{}}
}

// key 返回字段的完整路徑。
func (sr *specReader) key(k string) string { return sr.path + "." + k }

// get 讀取字段；null 與缺省都返回 ok=false。
func (sr *specReader) get(k string) (any, bool) {
	sr.seen[k] = true
	v, ok := sr.m[k]
	return v, ok && v != nil
}

// str 讀取字符串字段；allowed 非空時校驗枚舉，maxLen > 0 時校驗長度。
func (sr *specReader) str(k string, allowed []string, maxLen int) *string {
	v, ok := sr.get(k)
	if !ok {
		return nil
	}
	s, isStr := v.(string)
	switch {
	case !isStr:
		sr.r.fail(sr.key(k), "必須是字符串")
		return nil
	case len(allowed) > 0 && !slices.Contains(allowed, s):
		sr.r.fail(sr.key(k), "取值必須是 %s 之一", strings.Join(allowed, " / "))
		return nil
	case maxLen > 0 && len([]rune(s)) > maxLen:
		sr.r.fail(sr.key(k), "長度不能超過 %d", maxLen)
		return nil
	}
	return &s
}

// boolean 讀取布爾字段。
func (sr *specReader) boolean(k string) *bool {
	v, ok := sr.get(k)
	if !ok {
		return nil
	}
	b, isBool := v.(bool)
	if !isBool {
		sr.r.fail(sr.key(k), "必須是布爾值")
		return nil
	}
	return &b
}

// list 讀取數組字段。
func (sr *specReader) list(k string) []any {
	v, ok := sr.get(k)
	if !ok {
		return nil
	}
	items, isList := v.([]any)
	if !isList {
		sr.r.fail(sr.key(k), "必須是數組")
		return nil
	}
	return items
}

// strList 讀取枚舉字符串數組（去重保序）。
func (sr *specReader) strList(k string, allowed []string) []string {
	var out []string
	for i, it := range sr.list(k) {
		s, ok := it.(string)
		if !ok || (allowed != nil && !slices.Contains(allowed, s)) {
			sr.r.fail(fmt.Sprintf("%s[%d]", sr.key(k), i), "取值必須是 %s 之一", strings.Join(allowed, " / "))
			continue
		}
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// ref 讀取單個術語引用。
func (sr *specReader) ref(k string, types ...string) (*metaTerm, error) {
	v, ok := sr.get(k)
	if !ok {
		return nil, nil
	}
	return sr.r.resolve(v, sr.key(k), types...)
}

// refList 讀取術語引用數組（按 id 去重保序）。
func (sr *specReader) refList(k string, types ...string) ([]*metaTerm, error) {
	var out []*metaTerm
	for i, it := range sr.list(k) {
		t, err := sr.r.resolve(it, fmt.Sprintf("%s[%d]", sr.key(k), i), types...)
		if err != nil {
			return nil, err
		}
		if t != nil && !slices.ContainsFunc(out, func(x *metaTerm) bool { return x.ID == t.ID }) {
			out = append(out, t)
		}
	}
	return out, nil
}

// unused 對指定字段：出現且非 null 時報錯（用於「該類型不使用此字段」）。
func (sr *specReader) unused(reason string, keys ...string) {
	for _, k := range keys {
		if v, ok := sr.m[k]; ok && v != nil {
			sr.r.fail(sr.key(k), "%s", reason)
		}
		sr.seen[k] = true
	}
}

// finish 拒絕未讀過的字段，避免拼錯的字段被靜默忽略。
func (sr *specReader) finish() {
	keys := make([]string, 0, len(sr.m))
	for k := range sr.m {
		if !sr.seen[k] {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	for _, k := range keys {
		sr.r.fail(sr.key(k), "不支持的字段")
	}
}

// ---------------- 詳情行 ----------------

// entityDef 實體詳情。
type entityDef struct {
	EntitySemantics[int64]
	Grain          *string
	PrimaryDataset *int64
}

// attrDef 屬性詳情。
type attrDef struct {
	AttributeSemantics
	Entity     *int64
	Kind       string
	DataType   *string
	IsKey      bool
	Unit       *string
	TimeGrains []string
}

// metricDef 指標詳情。
type metricDef struct {
	MetricPolicies
	TimeAttr         *int64
	NonAdditive      []int64
	Via              map[int64][]string
	Kind             string
	Measure          *int64
	Aggregation      *string
	Base             *int64
	TimePeriod       *int64
	Formula          *string
	Additivity       *string
	DefaultTimeGrain *string
	Unit             *string
	Format           *string
	Direction        *string
	Modifiers        []int64
	Dimensions       []int64
}

// ruleDef 規則詳情；Condition 為存儲形態（葉子中的引用是 term id）。
type ruleDef struct {
	RuleOptions
	Target    *int64
	Kind      string
	Entity    *int64
	Condition any
	Severity  *string
}

// loadEntityDef 讀取實體詳情；沒有返回 nil。
func loadEntityDef(ctx context.Context, tx pgx.Tx, id int64) (*entityDef, error) {
	d := &entityDef{}
	err := tx.QueryRow(ctx, `SELECT grain, primary_dataset_id,entity_kind,abstract,temporal_mode,event_time_attr_id,snapshot_time_attr_id,valid_from_attr_id,valid_to_attr_id,display_attr_id,timezone FROM entity_def WHERE term_id = $1`, id).
		Scan(&d.Grain, &d.PrimaryDataset, &d.EntityKind, &d.Abstract, &d.TemporalMode, &d.EventTime, &d.SnapshotTime, &d.ValidFrom, &d.ValidTo, &d.Display, &d.Timezone)
	if store.IsNoRows(err) {
		return nil, nil
	}
	if err == nil {
		d.AlternateKeys, err = loadEntityKeys(ctx, tx, id)
	}
	return d, err
}

// loadAttrDef 讀取屬性詳情；沒有返回 nil。
func loadAttrDef(ctx context.Context, tx pgx.Tx, id int64) (*attrDef, error) {
	d := &attrDef{}
	err := tx.QueryRow(ctx, `SELECT entity_term_id, kind, data_type, is_key, unit, time_grains,nullable,multi_valued,sensitivity,semantic_role,capabilities,precision,scale,display_format,value_domain,expression
		FROM attribute_def WHERE term_id = $1`, id).
		Scan(&d.Entity, &d.Kind, &d.DataType, &d.IsKey, &d.Unit, &d.TimeGrains, &d.Nullable, &d.MultiValued, &d.Sensitivity, &d.SemanticRole, &d.Capabilities, &d.Precision, &d.Scale, &d.DisplayFormat, &d.ValueDomain, &d.Expression)
	if store.IsNoRows(err) {
		return nil, nil
	}
	return d, err
}

// loadMetricDef 讀取指標詳情（含修飾規則與可用維度，按登記順序）；沒有返回 nil。
func loadMetricDef(ctx context.Context, tx pgx.Tx, id int64) (*metricDef, error) {
	d := &metricDef{}
	err := tx.QueryRow(ctx, `SELECT metric_kind, measure_attr_id, aggregation, base_metric_id, time_period_id,
		formula_expr, additivity, default_time_grain, unit, format, direction,time_attr_id,null_policy,zero_division,comparison,formula_ast,ratio FROM metric_def WHERE term_id = $1`, id).
		Scan(&d.Kind, &d.Measure, &d.Aggregation, &d.Base, &d.TimePeriod, &d.Formula, &d.Additivity,
			&d.DefaultTimeGrain, &d.Unit, &d.Format, &d.Direction, &d.TimeAttr, &d.NullPolicy, &d.ZeroDivision, &d.Comparison, &d.FormulaAST, &d.Ratio)
	if store.IsNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if d.NonAdditive, err = int64Column(ctx, tx, "SELECT attr_term_id FROM metric_non_additive_dim WHERE metric_term_id=$1 ORDER BY attr_term_id", id); err != nil {
		return nil, err
	}
	if d.Modifiers, err = int64Column(ctx, tx,
		`SELECT rule_term_id FROM metric_modifier WHERE metric_term_id = $1 ORDER BY ordinal, rule_term_id`, id); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, "SELECT attr_term_id,via FROM metric_dimension WHERE metric_term_id=$1 ORDER BY ordinal,attr_term_id", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	d.Via = map[int64][]string{}
	for rows.Next() {
		var attr int64
		var via []string
		if err := rows.Scan(&attr, &via); err != nil {
			return nil, err
		}
		d.Dimensions = append(d.Dimensions, attr)
		d.Via[attr] = via
	}
	return d, rows.Err()
}

// loadRuleDef 讀取規則詳情；沒有返回 nil。
func loadRuleDef(ctx context.Context, tx pgx.Tx, id int64) (*ruleDef, error) {
	d := &ruleDef{}
	err := tx.QueryRow(ctx, `SELECT rule_kind, entity_term_id, condition, severity, execution_mode,parameters,decision,target_attr_id,explanation FROM rule_def WHERE term_id = $1`, id).
		Scan(&d.Kind, &d.Entity, &d.Condition, &d.Severity, &d.Mode, &d.Parameters, &d.Decision, &d.Target, &d.Explanation)
	if store.IsNoRows(err) {
		return nil, nil
	}
	return d, err
}

// int64Column 執行只返回一列整數的查詢。
func int64Column(ctx context.Context, tx pgx.Tx, q string, args ...any) ([]int64, error) {
	rows, err := tx.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if out == nil {
		out = []int64{}
	}
	return out, err
}

// ---------------- 保存 spec ----------------

// specDepKinds 是由 spec 推導的依賴種類；重寫 spec 時只替換這些，語義關係（is_a / value_of）推導的依賴不受影響。
var specDepKinds = []string{"owner_entity", "measure", "base_metric", "time_period", "modifier", "formula",
	"dimension", "rule_attr", "rule_term", "derived_from", "time_attr", "non_additive_dim", "hierarchy_level", "rule_input", "rule_output", "model_member"}

// clearSpec 刪除術語的全部詳情行與 spec 推導的依賴。
func clearSpec(ctx context.Context, tx pgx.Tx, id int64) error {
	for _, q := range []string{
		`DELETE FROM concept_def WHERE term_id=$1`,
		`DELETE FROM model_def WHERE term_id=$1`, `DELETE FROM hierarchy_def WHERE term_id=$1`, `DELETE FROM metric_non_additive_dim WHERE metric_term_id=$1`,
		`DELETE FROM entity_key WHERE entity_term_id=$1`,
		`DELETE FROM entity_def WHERE term_id = $1`,
		`DELETE FROM attribute_def WHERE term_id = $1`,
		`DELETE FROM metric_modifier WHERE metric_term_id = $1`,
		`DELETE FROM metric_dimension WHERE metric_term_id = $1`,
		`DELETE FROM metric_def WHERE term_id = $1`,
		`DELETE FROM rule_def WHERE term_id = $1`,
	} {
		if _, err := tx.Exec(ctx, q, id); err != nil {
			return err
		}
	}
	_, err := tx.Exec(ctx, `DELETE FROM term_dependency WHERE term_id = $1 AND kind = ANY($2)`, id, specDepKinds)
	return err
}

// addDeps 登記依賴邊（自引用與重複忽略）。
func addDeps(ctx context.Context, tx pgx.Tx, id int64, kind string, targets ...*metaTerm) error {
	for _, t := range targets {
		if t == nil || t.ID == id {
			continue
		}
		if _, err := tx.Exec(ctx, `INSERT INTO term_dependency (term_id, depends_on, kind) VALUES ($1, $2, $3)
			ON CONFLICT DO NOTHING`, id, t.ID, kind); err != nil {
			return err
		}
	}
	return nil
}

// reachesSelf 判斷沿指定種類的依賴邊能否從術語回到自己（用於檢測指標公式 / is_a 的環）。
func reachesSelf(ctx context.Context, tx pgx.Tx, id int64, kinds ...string) (bool, error) {
	var cyclic bool
	err := tx.QueryRow(ctx, `WITH RECURSIVE r(id) AS (
			SELECT depends_on FROM term_dependency WHERE term_id = $1 AND kind = ANY($2)
			UNION
			SELECT d.depends_on FROM term_dependency d JOIN r ON d.term_id = r.id WHERE d.kind = ANY($2))
		SELECT EXISTS (SELECT 1 FROM r WHERE id = $1)`, id, kinds).Scan(&cyclic)
	return cyclic, err
}

// saveSpec 用請求中的 spec 替換術語的結構化定義；raw 為 nil 表示清除。
func (s *Service) saveSpec(ctx context.Context, tx pgx.Tx, t *TermOut, raw map[string]any) error {
	kind := domain.SpecKind(t.TermType)
	if raw != nil && kind == "" {
		return domain.Invalid("spec: %s 類型的術語沒有結構化定義", t.TermType)
	}
	if err := clearSpec(ctx, tx, t.ID); err != nil {
		return err
	}
	if raw == nil {
		return nil
	}
	r := &refResolver{ctx: ctx, tx: tx, domainID: t.domainID}
	sr := newSpecReader(raw, "spec", r)
	var err error
	switch kind {
	case "concept":
		err = saveConcept(ctx, tx, t.ID, sr)
	case "model":
		err = saveAnalysisModel(ctx, tx, t.ID, sr)
	case "hierarchy":
		err = saveHierarchy(ctx, tx, t.ID, sr)
	case "entity":
		err = saveEntitySpec(ctx, tx, t, sr)
	case "attribute":
		err = saveAttributeSpec(ctx, tx, t, sr)
	case "metric":
		err = saveMetricSpec(ctx, tx, t, sr)
	case "rule":
		err = saveRuleSpec(ctx, tx, t, sr)
	}
	if err != nil {
		return err
	}
	return r.err()
}

// saveEntitySpec 實體：grain（粒度說明）、primary_dataset（數據集引用）。
func saveEntitySpec(ctx context.Context, tx pgx.Tx, t *TermOut, sr *specReader) error {
	sr.get("keys") // 主鍵由屬性推導，允許完整 spec 回寫。
	e, err := readEntitySemantics(sr)
	if err != nil {
		return err
	}
	grain := sr.str("grain", nil, 0)
	var datasetRef *int64
	if v, ok := sr.get("primary_dataset"); ok {
		var ref string
		switch x := v.(type) {
		case string:
			ref = x
		case float64:
			ref = fmt.Sprint(int64(x))
		case map[string]any:
			ref = fmt.Sprint(x["id"])
		}
		if ref == "" {
			sr.r.fail(sr.key("primary_dataset"), "必須是數據集引用（id 或 source:schema.table）")
		} else if id, err := datasetID(ctx, tx, ref); err != nil {
			if !isClientError(err) {
				return err
			}
			sr.r.fail(sr.key("primary_dataset"), "%v", err)
		} else {
			datasetRef = &id
		}
	}
	sr.finish()
	if sr.r.err() != nil {
		return nil
	}
	_, err = tx.Exec(ctx, `INSERT INTO entity_def (term_id, grain, primary_dataset_id,entity_kind,abstract,temporal_mode,event_time_attr_id,snapshot_time_attr_id,valid_from_attr_id,valid_to_attr_id,display_attr_id,timezone) VALUES ($1, $2, $3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`, t.ID, grain, datasetRef, e.EntityKind, e.Abstract, e.TemporalMode, e.EventTime, e.SnapshotTime, e.ValidFrom, e.ValidTo, e.Display, e.Timezone)
	if err != nil {
		return err
	}
	for _, key := range e.AlternateKeys {
		if _, err := tx.Exec(ctx, `INSERT INTO entity_key(entity_term_id,key_name,attr_ids) VALUES($1,$2,$3)`, t.ID, key.Name, key.Attrs); err != nil {
			return err
		}
	}
	return nil
}

// saveAttributeSpec 屬性：entity、kind、data_type、is_key、unit、time_grains。
// dimension 術語支援 dimension 與 time 兩種屬性，預設為 dimension。
func saveAttributeSpec(ctx context.Context, tx pgx.Tx, t *TermOut, sr *specReader) error {
	entity, err := sr.ref("entity", "entity")
	if err != nil {
		return err
	}
	kind := sr.str("kind", domain.AttributeKinds, 0)
	if kind == nil {
		if t.TermType == "attribute" {
			sr.r.fail(sr.key("kind"), "必填")
		} else {
			kind = ptr("dimension")
		}
	}
	if t.TermType == "dimension" && kind != nil && *kind != "dimension" && *kind != "time" {
		sr.r.fail(sr.key("kind"), "dimension 類型的術語只能是 dimension 或 time 屬性；其他種類請使用 attribute 類型")
	}
	dataType := sr.str("data_type", domain.DataTypes, 0)
	isKey := sr.boolean("is_key")
	unit := sr.str("unit", nil, 32)
	grains := sr.strList("time_grains", domain.TimeGrains)
	a := readAttributeSemantics(sr)
	sr.finish()
	if sr.r.err() != nil {
		return nil
	}
	if grains == nil {
		grains = []string{}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO attribute_def (term_id, entity_term_id, kind, data_type, is_key, unit, time_grains,nullable,multi_valued,sensitivity,semantic_role,capabilities,precision,scale,display_format,value_domain,expression)
		VALUES ($1, $2, $3, $4, $5, $6, $7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)`,
		t.ID, termID(entity), *kind, dataType, isKey != nil && *isKey, unit, grains, a.Nullable, a.MultiValued, a.Sensitivity, a.SemanticRole, a.Capabilities, a.Precision, a.Scale, a.DisplayFormat, a.ValueDomain, a.Expression); err != nil {
		return err
	}
	if err := saveDerivedRefs(ctx, tx, t, sr, *kind, a.Expression); err != nil {
		return err
	}
	return addDeps(ctx, tx, t.ID, "owner_entity", entity)
}

// readDimensions 同時接受簡寫引用與 {attr,via} 或展開的 {id,via}，保留每個維度指定的路徑。
func readDimensions(sr *specReader) ([]*metaTerm, map[int64][]string, error) {
	var dims []*metaTerm
	via := map[int64][]string{}
	for i, item := range sr.list("dimensions") {
		ref := item
		var route []string
		path := fmt.Sprintf("spec.dimensions[%d]", i)
		if obj, ok := item.(map[string]any); ok {
			if v, has := obj["attr"]; has {
				ref = v
			}
			if raw := obj["via"]; raw != nil {
				v, err := domain.ParseVia(raw)
				if err != nil {
					sr.r.fail(path+".via", "%v", err)
				}
				route = v
			}
		}
		t, err := sr.r.resolve(ref, path, "attribute", "dimension", "hierarchy")
		if err != nil {
			return nil, nil, err
		}
		if t == nil {
			continue
		}
		if old, ok := via[t.ID]; ok {
			if !slices.Equal(old, route) {
				sr.r.fail(path, "重複維度的 via 不一致")
			}
			continue
		}
		dims = append(dims, t)
		via[t.ID] = route
	}
	return dims, via, nil
}

// saveMetricSpec 指標：kind 決定可用字段。原子：measure + aggregation；派生：base + time_period + modifiers；
// 複合：formula。通用：dimensions、additivity、default_time_grain、unit、format、direction。
func saveMetricSpec(ctx context.Context, tx pgx.Tx, t *TermOut, sr *specReader) error {
	kind := sr.str("kind", domain.MetricKinds, 0)
	if kind == nil {
		if v, present := sr.m["kind"]; !present || v == nil {
			sr.r.fail(sr.key("kind"), "必填")
		}
		return nil // 沒有有效的 kind 無法判斷其餘字段是否適用，先只報 kind 的錯誤
	}
	d := &metricDef{Kind: *kind}
	var measure, base, period *metaTerm
	var modifiers, formulaRefs []*metaTerm
	var err error
	switch d.Kind {
	case "comparison":
		if base, err = sr.ref("base", "metric"); err != nil {
			return err
		}
		alternate, err := sr.ref("base_metric", "metric")
		if err != nil {
			return err
		}
		if base == nil {
			base = alternate
		} else if alternate != nil && alternate.ID != base.ID {
			sr.r.fail(sr.key("base_metric"), "與 base 指向不同指標")
		}
		d.Comparison = readComparison(sr)
	case "atomic":
		if measure, err = sr.ref("measure", domain.AttributeTypes...); err != nil {
			return err
		}
		d.Aggregation = sr.str("aggregation", domain.Aggregations, 0)
		sr.unused("原子指標不使用該字段", "base", "time_period", "modifiers", "formula")
	case "derived":
		if base, err = sr.ref("base", "metric"); err != nil {
			return err
		}
		if period, err = sr.ref("time_period", "time_expr"); err != nil {
			return err
		}
		if modifiers, err = sr.refList("modifiers", "rule"); err != nil {
			return err
		}
		sr.unused("派生指標不使用該字段", "measure", "aggregation", "formula")
	case "composite":
		sr.get("formula_refs") // 已解析依賴由公式重算。
		d.Formula = sr.str("formula", nil, 2000)
		if d.Formula != nil {
			ast, refs, perr := domain.ParseFormulaAST(*d.Formula)
			d.FormulaAST = ast
			if perr != nil {
				sr.r.fail(sr.key("formula"), "%v", perr)
			}
			for _, ref := range refs {
				m, err := sr.r.resolve(ref, sr.key("formula")+"{"+ref+"}", "metric")
				if err != nil {
					return err
				}
				if m != nil {
					formulaRefs = append(formulaRefs, m)
				}
			}
		}
		sr.unused("複合指標不使用該字段", "measure", "aggregation", "base", "time_period", "modifiers")
	}
	dims, via, err := readDimensions(sr)
	if err != nil {
		return err
	}
	d.Additivity = sr.str("additivity", domain.Additivities, 0)
	// GET 返回推導後的值；讀取整份 spec 後回寫時仍沿用推導規則。
	if inferred := sr.boolean("additivity_inferred"); inferred != nil && *inferred {
		d.Additivity = nil
	}
	d.DefaultTimeGrain = sr.str("default_time_grain", domain.TimeGrains, 0)
	d.Unit = sr.str("unit", nil, 32)
	d.Format = sr.str("format", nil, 32)
	if b := sr.boolean("format_inferred"); b != nil && *b && optional(d.Format) == "0.0%" {
		d.Format = nil
	}
	d.Direction = sr.str("direction", domain.Directions, 0)
	d.NullPolicy = sr.str("null_policy", domain.NullPolicies, 0)
	d.ZeroDivision = sr.str("zero_division", domain.ZeroDivisions, 0)
	if b := sr.boolean("ratio"); b != nil {
		d.Ratio = *b
	}
	sr.get("formula_ast")
	sr.get("effective_time_attr")
	anchor, err := sr.ref("time_attr", domain.AttributeTypes...)
	if err != nil {
		return err
	}
	nonAdditive, err := sr.refList("non_additive_dimensions", domain.AttributeTypes...)
	if err != nil {
		return err
	}
	sr.finish()
	if sr.r.err() != nil {
		return nil
	}
	if _, err := tx.Exec(ctx, `INSERT INTO metric_def (term_id, metric_kind, measure_attr_id, aggregation, base_metric_id,
		time_period_id, formula_expr, additivity, default_time_grain, unit, format, direction,time_attr_id,null_policy,zero_division,comparison,formula_ast,ratio)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12,$13,$14,$15,$16,$17,$18)`,
		t.ID, d.Kind, termID(measure), d.Aggregation, termID(base), termID(period), d.Formula, d.Additivity,
		d.DefaultTimeGrain, d.Unit, d.Format, d.Direction, termID(anchor), d.NullPolicy, d.ZeroDivision, d.Comparison, d.FormulaAST, d.Ratio); err != nil {
		return err
	}
	if err := addDeps(ctx, tx, t.ID, "time_attr", anchor); err != nil {
		return err
	}
	if err := addDeps(ctx, tx, t.ID, "non_additive_dim", nonAdditive...); err != nil {
		return err
	}
	for _, a := range nonAdditive {
		if _, err := tx.Exec(ctx, "INSERT INTO metric_non_additive_dim VALUES($1,$2)", t.ID, a.ID); err != nil {
			return err
		}
	}
	for i, m := range modifiers {
		if _, err := tx.Exec(ctx, `INSERT INTO metric_modifier (metric_term_id, rule_term_id, ordinal) VALUES ($1, $2, $3)`,
			t.ID, m.ID, i); err != nil {
			return err
		}
	}
	for i, a := range dims {
		if _, err := tx.Exec(ctx, `INSERT INTO metric_dimension (metric_term_id, attr_term_id, ordinal,via) VALUES ($1, $2, $3,$4)`,
			t.ID, a.ID, i, via[a.ID]); err != nil {
			return err
		}
	}
	for kind, targets := range map[string][]*metaTerm{
		"measure": {measure}, "base_metric": {base}, "time_period": {period}, "modifier": modifiers,
		"formula": formulaRefs, "dimension": dims,
	} {
		if err := addDeps(ctx, tx, t.ID, kind, targets...); err != nil {
			return err
		}
	}
	if (base != nil && base.ID == t.ID) || slices.ContainsFunc(formulaRefs, func(m *metaTerm) bool { return m.ID == t.ID }) {
		return domain.Invalid("spec: 指標不能引用自己")
	}
	cyclic, err := reachesSelf(ctx, tx, t.ID, "base_metric", "formula")
	if err != nil {
		return err
	}
	if cyclic {
		return domain.Invalid("spec: 指標之間的引用形成循環")
	}
	return nil
}

// saveRuleSpec 規則：kind、entity、condition（條件樹）、severity（僅 constraint，缺省 error）。
// 條件樹葉子中的 attr / term 引用解析後以 term id 存儲。
func saveRuleSpec(ctx context.Context, tx pgx.Tx, t *TermOut, sr *specReader) error {
	kind := sr.str("kind", domain.RuleKinds, 0)
	if kind == nil {
		if v, ok := sr.m["kind"]; !ok || v == nil {
			sr.r.fail(sr.key("kind"), "必填")
		}
	}
	entity, err := sr.ref("entity", "entity")
	if err != nil {
		return err
	}
	severity := sr.str("severity", domain.Severities, 0)
	if kind != nil && *kind == "filter" && severity != nil {
		sr.r.fail(sr.key("severity"), "只有 constraint 規則使用 severity")
	}
	if kind != nil && *kind == "constraint" && severity == nil {
		severity = ptr("error")
	}
	opts, target, err := readRuleOptions(ctx, tx, t.ID, sr, optional(kind))
	if err != nil {
		return err
	}
	var stored []byte
	var attrs, terms []*metaTerm
	if raw, ok := sr.get("condition"); ok {
		cond, perr := domain.ParseCondition(raw, sr.key("condition"))
		if perr != nil {
			sr.r.fail(sr.key("condition"), "%v", strings.TrimPrefix(perr.Error(), sr.key("condition")+": "))
		} else {
			err := cond.Walk(func(leaf *domain.Condition, path string) error {
				ref, field, types := leaf.Attr, "attr", domain.AttributeTypes
				if leaf.Term != nil {
					ref, field, types = leaf.Term, "term", []string{"dim_value"}
				}
				m, err := sr.r.resolve(ref, path+"."+field, types...)
				if err != nil || m == nil {
					return err
				}
				if field == "term" {
					leaf.Term = m.ID
					terms = append(terms, m)
				} else {
					leaf.Attr = m.ID
					attrs = append(attrs, m)
				}
				return nil
			}, sr.key("condition"))
			if err != nil {
				return err
			}
			if stored, err = json.Marshal(cond); err != nil {
				return err
			}
		}
	}
	sr.finish()
	if sr.r.err() != nil || kind == nil {
		return nil
	}
	if _, err := tx.Exec(ctx, `INSERT INTO rule_def (term_id, rule_kind, entity_term_id, condition, severity,execution_mode,parameters,decision,target_attr_id,explanation)
		VALUES ($1, $2, $3, $4, $5,$6,$7,$8,$9,$10)`, t.ID, *kind, termID(entity), stored, severity, opts.Mode, opts.Parameters, opts.Decision, termID(target), opts.Explanation); err != nil {
		return err
	}
	if err := addDeps(ctx, tx, t.ID, "owner_entity", entity); err != nil {
		return err
	}
	if err := addDeps(ctx, tx, t.ID, "rule_attr", attrs...); err != nil {
		return err
	}
	return addDeps(ctx, tx, t.ID, "rule_term", terms...)
}

// termID 返回可空引用的 id。
func termID(m *metaTerm) *int64 {
	if m == nil {
		return nil
	}
	return &m.ID
}

// isClientError 判斷錯誤是否為應轉成字段錯誤的業務錯誤（4xx）。
func isClientError(err error) bool {
	var de *domain.Error
	return errors.As(err, &de) && de.Status >= 400 && de.Status < 500
}

// ---------------- 輸出 spec ----------------

// DatasetRefOut 是 spec 中引用數據集時的輸出形式。
type DatasetRefOut struct {
	ID  int64  `json:"id"`
	Ref string `json:"ref"`
}

// EntitySpecOut 實體的結構化定義；keys 由 is_key 屬性推導。
type EntitySpecOut struct {
	EntitySemantics[TermRefOut]
	Grain          *string        `json:"grain"`
	PrimaryDataset *DatasetRefOut `json:"primary_dataset"`
	Keys           []*TermRefOut  `json:"keys"`
}

// AttributeSpecOut 屬性的結構化定義。
type AttributeSpecOut struct {
	AttributeSemantics
	Entity     *TermRefOut `json:"entity"`
	Kind       string      `json:"kind"`
	DataType   *string     `json:"data_type"`
	IsKey      bool        `json:"is_key"`
	Unit       *string     `json:"unit"`
	TimeGrains []string    `json:"time_grains"`
}

// MetricSpecOut 指標的結構化定義；additivity 未顯式指定時給出推導值。
type MetricSpecOut struct {
	MetricPolicies
	FormatInferred     bool          `json:"format_inferred,omitempty"`
	TimeAttr           *TermRefOut   `json:"time_attr,omitempty"`
	EffectiveTime      *TermRefOut   `json:"effective_time_attr,omitempty"`
	NonAdditive        []*TermRefOut `json:"non_additive_dimensions,omitempty"`
	Kind               string        `json:"kind"`
	Measure            *TermRefOut   `json:"measure,omitempty"`
	Aggregation        *string       `json:"aggregation,omitempty"`
	Base               *TermRefOut   `json:"base,omitempty"`
	TimePeriod         *TermRefOut   `json:"time_period,omitempty"`
	Modifiers          []*TermRefOut `json:"modifiers,omitempty"`
	Formula            *string       `json:"formula,omitempty"`
	FormulaRefs        []*TermRefOut `json:"formula_refs,omitempty"`
	Dimensions         []*TermRefOut `json:"dimensions"`
	Additivity         *string       `json:"additivity"`
	AdditivityInferred bool          `json:"additivity_inferred,omitempty"` // 自動推導值在下次編輯時繼續由口徑推導。
	DefaultTimeGrain   *string       `json:"default_time_grain"`
	Unit               *string       `json:"unit"`
	Format             *string       `json:"format"`
	Direction          *string       `json:"direction"`
}

// RuleSpecOut 規則的結構化定義；條件樹中的引用展開為術語摘要。
type RuleSpecOut struct {
	RuleOptions
	Target    *TermRefOut `json:"target_attr,omitempty"`
	Kind      string      `json:"kind"`
	Entity    *TermRefOut `json:"entity"`
	Condition any         `json:"condition"`
	Severity  *string     `json:"severity"`
}

// refsOf 把 id 列表轉為引用輸出（丟棄已不存在的術語）。
func refsOf(m map[int64]*metaTerm, ids ...int64) []*TermRefOut {
	out := []*TermRefOut{}
	for _, id := range ids {
		if t := m[id]; t != nil {
			out = append(out, t.ref())
		}
	}
	return out
}

// refOf 把可空 id 轉為引用輸出。
func refOf(m map[int64]*metaTerm, id *int64) *TermRefOut {
	if id == nil || m[*id] == nil {
		return nil
	}
	return m[*id].ref()
}

// loadSpec 讀取術語的結構化定義；未建模返回 nil。
func (s *Service) loadSpec(ctx context.Context, tx pgx.Tx, t *TermOut) (any, error) {
	switch domain.SpecKind(t.TermType) {
	case "model":
		return readAnalysisModel(ctx, tx, t.ID)
	case "hierarchy":
		return hierarchySpec(ctx, tx, t.ID)
	case "concept":
		return loadConcept(ctx, tx, t.ID)
	case "entity":
		d, err := loadEntityDef(ctx, tx, t.ID)
		if err != nil || d == nil {
			return nil, err
		}
		out := &EntitySpecOut{Grain: d.Grain}
		if d.PrimaryDataset != nil {
			out.PrimaryDataset = &DatasetRefOut{ID: *d.PrimaryDataset}
			if out.PrimaryDataset.Ref, err = datasetLabel(ctx, tx, *d.PrimaryDataset); err != nil {
				return nil, err
			}
		}
		keys, err := int64Column(ctx, tx,
			`SELECT term_id FROM attribute_def WHERE entity_term_id = $1 AND is_key ORDER BY term_id`, t.ID)
		if err != nil {
			return nil, err
		}
		m, err := loadMetaTerms(ctx, tx, append(keys[:len(keys):len(keys)], d.attrIDs()...))
		if err != nil {
			return nil, err
		}
		out.Keys = refsOf(m, keys...)
		out.EntitySemantics = expandEntity(d, m)
		return out, nil
	case "attribute":
		d, err := loadAttrDef(ctx, tx, t.ID)
		if err != nil || d == nil {
			return nil, err
		}
		m, err := loadMetaTerms(ctx, tx, idsOf(d.Entity))
		if err != nil {
			return nil, err
		}
		return &AttributeSpecOut{AttributeSemantics: d.AttributeSemantics, Entity: refOf(m, d.Entity), Kind: d.Kind, DataType: d.DataType, IsKey: d.IsKey,
			Unit: d.Unit, TimeGrains: d.TimeGrains}, nil
	case "metric":
		return s.metricSpecOut(ctx, tx, t)
	case "rule":
		d, err := loadRuleDef(ctx, tx, t.ID)
		if err != nil || d == nil {
			return nil, err
		}
		ids := idsOf(d.Entity, d.Target)
		ids = append(ids, decisionIDs(d.Decision)...)
		collectConditionIDs(d.Condition, &ids)
		m, err := loadMetaTerms(ctx, tx, ids)
		if err != nil {
			return nil, err
		}
		expandDecision(d.Decision, m)
		return &RuleSpecOut{RuleOptions: d.RuleOptions, Target: refOf(m, d.Target), Kind: d.Kind, Entity: refOf(m, d.Entity), Condition: expandCondition(d.Condition, m),
			Severity: d.Severity}, nil
	}
	return nil, nil
}

// metricSpecOut 讀取指標的結構化定義，公式引用按公式中出現的順序展開。
func (s *Service) metricSpecOut(ctx context.Context, tx pgx.Tx, t *TermOut) (any, error) {
	d, err := loadMetricDef(ctx, tx, t.ID)
	if err != nil || d == nil {
		return nil, err
	}
	anchor, err := newChecker(ctx, tx).timeAnchor(t.ID, map[int64]bool{})
	if err != nil {
		return nil, err
	}
	ids := append(idsOf(d.Measure, d.Base, d.TimePeriod, d.TimeAttr, anchor), d.Modifiers...)
	ids = append(ids, d.NonAdditive...)
	ids = append(ids, d.Dimensions...)
	var formulaIDs []int64
	if d.Formula != nil {
		refs, _ := domain.ParseFormula(*d.Formula)
		r := &refResolver{ctx: ctx, tx: tx, domainID: t.domainID}
		for _, ref := range refs {
			m, err := r.resolve(ref, "formula")
			if err != nil {
				return nil, err
			}
			if m != nil {
				formulaIDs = append(formulaIDs, m.ID)
			}
		}
	}
	m, err := loadMetaTerms(ctx, tx, append(ids, formulaIDs...))
	if err != nil {
		return nil, err
	}
	additivity, err := effectiveAdditivity(ctx, tx, d)
	if err != nil {
		return nil, err
	}
	out := &MetricSpecOut{MetricPolicies: d.MetricPolicies, TimeAttr: refOf(m, d.TimeAttr), EffectiveTime: refOf(m, anchor), NonAdditive: refsOf(m, d.NonAdditive...), Kind: d.Kind, Measure: refOf(m, d.Measure), Aggregation: d.Aggregation,
		Base: refOf(m, d.Base), TimePeriod: refOf(m, d.TimePeriod), Formula: d.Formula,
		Dimensions: refsOf(m, d.Dimensions...), Additivity: additivity, AdditivityInferred: d.Additivity == nil && additivity != nil, DefaultTimeGrain: d.DefaultTimeGrain,
		Unit: d.Unit, Format: d.Format, Direction: d.Direction}
	if out.Format == nil && (d.Ratio || d.Comparison != nil && d.Comparison.Output == "ratio") {
		out.Format = ptr("0.0%")
		out.FormatInferred = true
	}
	for _, dim := range out.Dimensions {
		dim.Via = d.Via[dim.ID]
	}
	switch d.Kind {
	case "derived":
		out.Modifiers = refsOf(m, d.Modifiers...)
	case "composite":
		out.FormulaRefs = refsOf(m, formulaIDs...)
	}
	return out, nil
}

// effectiveAdditivity 推導指標的可加性：顯式值優先；原子按聚合方式；派生沿用基礎指標；複合默認不可加。
func effectiveAdditivity(ctx context.Context, tx pgx.Tx, d *metricDef) (*string, error) {
	switch {
	case d.Ratio || d.Comparison != nil && d.Comparison.Output == "ratio":
		return ptr("non_additive"), nil
	case d.Additivity != nil:
		return d.Additivity, nil
	case d.Kind == "atomic" && d.Aggregation != nil:
		return ptr(domain.DefaultAdditivity(*d.Aggregation)), nil
	case d.Kind == "composite":
		return ptr("non_additive"), nil
	case (d.Kind == "derived" || d.Kind == "comparison") && d.Base != nil:
		base, err := loadMetricDef(ctx, tx, *d.Base)
		if err != nil || base == nil {
			return nil, err
		}
		return effectiveAdditivity(ctx, tx, base)
	}
	return nil, nil
}

// datasetLabel 返回數據集的全局引用 source:schema.table。
func datasetLabel(ctx context.Context, tx pgx.Tx, id int64) (string, error) {
	var ref string
	err := tx.QueryRow(ctx, `SELECT concat_ws(':', src.code, concat_ws('.', nullif(d.schema_name, ''), d.table_name))
		FROM dataset d LEFT JOIN data_source src ON src.id = d.data_source_id WHERE d.id = $1`, id).Scan(&ref)
	if store.IsNoRows(err) {
		return fmt.Sprintf("#%d", id), nil
	}
	return ref, err
}

// idsOf 收集非空 id。
func idsOf(ids ...*int64) []int64 {
	out := []int64{}
	for _, id := range ids {
		if id != nil {
			out = append(out, *id)
		}
	}
	return out
}

// collectConditionIDs 收集條件樹的 attr / term 引用，支援存儲 id、即時摘要與快照 JSON。
func collectConditionIDs(v any, out *[]int64) {
	switch x := v.(type) {
	case map[string]any:
		for k, child := range x {
			switch k {
			case "attr", "term":
				var id int64
				switch ref := child.(type) {
				case *TermRefOut:
					id = ref.ID
				case map[string]any:
					id = toID(ref["id"])
				default:
					id = toID(child)
				}
				if id > 0 {
					*out = append(*out, id)
				}
			case "and", "or", "not":
				collectConditionIDs(child, out)
			}
		}
	case []any:
		for _, child := range x {
			collectConditionIDs(child, out)
		}
	}
}

// expandCondition 把存儲形態條件樹中的 term id 展開為術語摘要（返回新的樹，不修改原值）。
func expandCondition(v any, m map[int64]*metaTerm) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, child := range x {
			if f, ok := child.(float64); ok && (k == "attr" || k == "term") {
				if t := m[int64(f)]; t != nil {
					out[k] = t.ref()
				} else {
					out[k] = int64(f)
				}
				continue
			}
			out[k] = expandCondition(child, m)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, child := range x {
			out[i] = expandCondition(child, m)
		}
		return out
	}
	return v
}

// TermWithSpec 讀取術語並附上結構化定義與待審修訂摘要（GET /terms/{id} 等單個術語的輸出）。
func (s *Service) TermWithSpec(ctx context.Context, tx pgx.Tx, id int64) (*TermOut, error) {
	t, err := s.GetTerm(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if t.Spec, err = s.loadSpec(ctx, tx, t); err != nil {
		return nil, err
	}
	t.Revision, err = revisionBrief(ctx, tx, id)
	return t, err
}
