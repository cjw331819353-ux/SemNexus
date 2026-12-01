package app

// 語義關係（docs/11-semantic-metamodel.md 第 5.4 節）：
//   - 通用語義關係 term_relation：is_a / part_of / related / antonym / value_of（replaced_by 只由廢棄動作寫入）；
//   - 實體關係 entity_relation：基數 + 關聯鍵，是後續關聯查詢與 SQL 編譯的依據；
//   - 實體模型視圖：一個實體的屬性、關係、指標與規則一次返回。

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/cjw331819353-ux/SemNexus/internal/store"
)

// ---------------- 通用語義關係 ----------------

// TermRelationIn 新增語義關係（from 為路徑中的術語）。
type TermRelationIn struct {
	To      any            `json:"to"`
	RelType string         `json:"rel_type"`
	Props   map[string]any `json:"props"`
}

// TermRelationOut 語義關係。
type TermRelationOut struct {
	ID        int64          `json:"id"`
	From      *TermRefOut    `json:"from"`
	To        *TermRefOut    `json:"to"`
	RelType   string         `json:"rel_type"`
	Props     map[string]any `json:"props"`
	CreatedBy *string        `json:"created_by"`
}

// relationRow 是 term_relation 的一行。
type relationRow struct {
	ID        int64
	From, To  int64
	RelType   string
	Props     map[string]any
	CreatedBy *string
}

// relationsOut 把關係行展開為輸出（一次查詢術語摘要）。
func relationsOut(ctx context.Context, tx pgx.Tx, rows []relationRow) ([]*TermRelationOut, error) {
	ids := []int64{}
	for _, r := range rows {
		ids = append(ids, r.From, r.To)
	}
	m, err := loadMetaTerms(ctx, tx, ids)
	if err != nil {
		return nil, err
	}
	out := []*TermRelationOut{}
	for _, r := range rows {
		if r.Props == nil {
			r.Props = map[string]any{}
		}
		out = append(out, &TermRelationOut{ID: r.ID, From: refOf(m, &r.From), To: refOf(m, &r.To), RelType: r.RelType,
			Props: r.Props, CreatedBy: r.CreatedBy})
	}
	return out, nil
}

// queryRelations 讀取符合條件的語義關係行。
func queryRelations(ctx context.Context, tx pgx.Tx, cond string, args ...any) ([]relationRow, error) {
	rows, err := tx.Query(ctx, `SELECT id, from_term_id, to_term_id, rel_type, props, created_by FROM term_relation `+
		cond+` ORDER BY id`, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (relationRow, error) {
		var x relationRow
		err := r.Scan(&x.ID, &x.From, &x.To, &x.RelType, &x.Props, &x.CreatedBy)
		return x, err
	})
}

// ListTermRelations 列出術語作為起點或終點的全部語義關係。
func (s *Service) ListTermRelations(ctx context.Context, tx pgx.Tx, termID int64) ([]*TermRelationOut, error) {
	if _, err := getMetaTerm(ctx, tx, termID); err != nil {
		return nil, err
	}
	rows, err := queryRelations(ctx, tx, `WHERE from_term_id = $1 OR to_term_id = $1`, termID)
	if err != nil {
		return nil, err
	}
	return relationsOut(ctx, tx, rows)
}

// AddTermRelation 新增語義關係。is_a 兩端類型相同且不能成環；value_of 從維度取值指向屬性。
// is_a / value_of 同時登記到依賴圖。
func (s *Service) AddTermRelation(ctx context.Context, tx pgx.Tx, actor domain.Principal, termID int64, in TermRelationIn) (*TermRelationOut, error) {
	from, err := getMetaTerm(ctx, tx, termID)
	if err != nil {
		return nil, err
	}
	if from.Status == "deprecated" {
		return nil, domain.Conflict("已廢棄術語不能新增關係")
	}
	r := &refResolver{ctx: ctx, tx: tx, domainID: from.DomainID}
	to, err := r.resolve(in.To, "to")
	if err != nil {
		return nil, err
	}
	if err := r.err(); err != nil {
		return nil, err
	}
	switch {
	case in.RelType == "denotes" && (from.TermType != "concept" || to.TermType == "concept"):
		return nil, domain.Invalid("denotes 必須從 concept 指向非 concept 術語")
	case in.RelType == "equivalent_in_scope" && !scopeDeclared(in.Props["scope"]):
		return nil, domain.Invalid("equivalent_in_scope 必須提供 props.scope")
	case to.ID == from.ID:
		return nil, domain.Invalid("to: 不能指向自己")
	case in.RelType == "is_a" && to.TermType != from.TermType:
		return nil, domain.Invalid("to: is_a 兩端的術語類型必須相同（%s 是 %s，%s 是 %s）",
			from.label(), from.TermType, to.label(), to.TermType)
	case in.RelType == "value_of" && (from.TermType != "dim_value" || !slices.Contains(domain.AttributeTypes, to.TermType)):
		return nil, domain.Invalid("to: value_of 只能從 dim_value 指向 attribute / dimension 術語")
	}
	if in.Props == nil {
		in.Props = map[string]any{}
	}
	var id int64
	err = tx.QueryRow(ctx, `INSERT INTO term_relation (from_term_id, to_term_id, rel_type, props, created_by)
		VALUES ($1, $2, $3, $4, $5) ON CONFLICT DO NOTHING RETURNING id`,
		from.ID, to.ID, in.RelType, in.Props, actor.Name).Scan(&id)
	if store.IsNoRows(err) {
		return nil, domain.Conflict("關係已存在：%s %s %s", from.label(), in.RelType, to.label())
	}
	if err != nil {
		return nil, err
	}
	if in.RelType == "is_a" || in.RelType == "value_of" || in.RelType == "denotes" {
		if err := addDeps(ctx, tx, from.ID, in.RelType, to); err != nil {
			return nil, err
		}
	}
	if in.RelType == "is_a" {
		cyclic, err := reachesSelf(ctx, tx, from.ID, "is_a")
		if err != nil {
			return nil, err
		}
		if cyclic {
			return nil, domain.Invalid("to: is_a 關係形成循環")
		}
	}
	if err := audit(ctx, tx, actor, "add_relation", "term", &from.ID, in); err != nil {
		return nil, err
	}
	rows, err := queryRelations(ctx, tx, `WHERE id = $1`, id)
	if err != nil {
		return nil, err
	}
	out, err := relationsOut(ctx, tx, rows)
	if err != nil {
		return nil, err
	}
	return out[0], nil
}

// DeleteTermRelation 刪除語義關係（replaced_by 由廢棄動作維護，不能手工刪除），並移除對應的依賴邊。
func (s *Service) DeleteTermRelation(ctx context.Context, tx pgx.Tx, actor domain.Principal, id int64) error {
	rows, err := queryRelations(ctx, tx, `WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return domain.NotFound("語義關係不存在：%d", id)
	}
	r := rows[0]
	if r.RelType == "replaced_by" {
		return domain.Conflict("replaced_by 由廢棄動作維護，不能手工刪除")
	}
	if _, err := tx.Exec(ctx, `DELETE FROM term_relation WHERE id = $1`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM term_dependency WHERE term_id = $1 AND depends_on = $2 AND kind = $3`,
		r.From, r.To, r.RelType); err != nil {
		return err
	}
	return audit(ctx, tx, actor, "delete_relation", "term", &r.From, map[string]any{"id": id, "rel_type": r.RelType})
}

// ---------------- 實體關係 ----------------

// RelationRoles 區分同一實體在不同關係中的業務含義與可選性。
type RelationRoles struct {
	FromRole     *string `json:"from_role,omitempty"`
	ToRole       *string `json:"to_role,omitempty"`
	Label        *string `json:"label,omitempty"`
	InverseLabel *string `json:"inverse_label,omitempty"`
	Optional     *bool   `json:"optional,omitempty"`
}

// RelationVerification 指向最近一次資料抽樣證據。
type RelationVerification struct {
	VerificationState string     `json:"verification_state,omitempty"`
	VerifiedAt        *time.Time `json:"verified_at,omitempty"`
	EvidenceID        *int64     `json:"evidence_id,omitempty"`
}

// merge 更新明確提供的角色欄位，保留其他標籤與可選性。
func (v *RelationRoles) merge(in EntityRelationIn) {
	for _, key := range in.RoleKeys {
		switch key {
		case "from_role":
			v.FromRole = in.FromRole
		case "to_role":
			v.ToRole = in.ToRole
		case "label":
			v.Label = in.Label
		case "inverse_label":
			v.InverseLabel = in.InverseLabel
		case "optional":
			v.Optional = in.Optional
		}
	}
}

// JoinKeyIn 一對關聯鍵：from 屬於起點實體，to 屬於終點實體。
type JoinKeyIn struct {
	From any `json:"from"`
	To   any `json:"to"`
}

// EntityRelationIn 新增 / 修改實體關係；Domain 用於解析省略業務域的術語編碼。
type EntityRelationIn struct {
	RelationRoles
	RoleKeys    []string    `json:"-"`
	Domain      string      `json:"domain,omitempty"`
	From        any         `json:"from,omitempty"`
	To          any         `json:"to,omitempty"`
	Name        *string     `json:"name,omitempty"`
	Cardinality *string     `json:"cardinality,omitempty"`
	JoinKeys    []JoinKeyIn `json:"join_keys,omitempty"`
	Description *string     `json:"description,omitempty"`

	SetJoinKeys, SetDescription bool `json:"-"`
}

// JoinKeyOut 一對關聯鍵的輸出。
type JoinKeyOut struct {
	From *TermRefOut `json:"from"`
	To   *TermRefOut `json:"to"`
}

// EntityRelationOut 實體關係。
type EntityRelationOut struct {
	RelationRoles
	RelationVerification
	Pending     bool         `json:"pending,omitempty"`
	ID          int64        `json:"id"`
	From        *TermRefOut  `json:"from"`
	To          *TermRefOut  `json:"to"`
	Name        string       `json:"name"`
	Cardinality string       `json:"cardinality"`
	JoinKeys    []JoinKeyOut `json:"join_keys"`
	Description *string      `json:"description"`
}

// entityRelRow 是 entity_relation 的一行；JoinKeys 為存儲形態 [{"from":id,"to":id}]。
type entityRelRow struct {
	RelationRoles
	RelationVerification
	ID          int64
	From, To    int64
	Name        string
	Cardinality string
	JoinKeys    []map[string]int64
	Description *string
}

// queryEntityRelations 讀取符合條件的實體關係行。
func queryEntityRelations(ctx context.Context, tx pgx.Tx, cond string, args ...any) ([]entityRelRow, error) {
	rows, err := tx.Query(ctx, `SELECT id, from_entity_id, to_entity_id, name, cardinality, join_keys, description,from_role,to_role,label,inverse_label,optional,verification_state,verified_at,evidence_id
		FROM entity_relation `+cond+` ORDER BY id`, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (entityRelRow, error) {
		var x entityRelRow
		err := r.Scan(&x.ID, &x.From, &x.To, &x.Name, &x.Cardinality, &x.JoinKeys, &x.Description, &x.FromRole, &x.ToRole, &x.Label, &x.InverseLabel, &x.Optional, &x.VerificationState, &x.VerifiedAt, &x.EvidenceID)
		return x, err
	})
}

// entityRelationsOut 把實體關係行展開為輸出。
func entityRelationsOut(ctx context.Context, tx pgx.Tx, rows []entityRelRow) ([]*EntityRelationOut, error) {
	ids := []int64{}
	for _, r := range rows {
		ids = append(ids, r.From, r.To)
		for _, k := range r.JoinKeys {
			ids = append(ids, k["from"], k["to"])
		}
	}
	m, err := loadMetaTerms(ctx, tx, ids)
	if err != nil {
		return nil, err
	}
	out := []*EntityRelationOut{}
	for _, r := range rows {
		keys := []JoinKeyOut{}
		for _, k := range r.JoinKeys {
			from, to := k["from"], k["to"]
			keys = append(keys, JoinKeyOut{From: refOf(m, &from), To: refOf(m, &to)})
		}
		out = append(out, &EntityRelationOut{RelationRoles: r.RelationRoles, RelationVerification: r.RelationVerification, ID: r.ID, From: refOf(m, &r.From), To: refOf(m, &r.To), Name: r.Name,
			Cardinality: r.Cardinality, JoinKeys: keys, Description: r.Description})
	}
	return out, nil
}

// getEntityRelation 按 id 讀取實體關係，不存在返回 404。
func getEntityRelation(ctx context.Context, tx pgx.Tx, id int64) (*entityRelRow, error) {
	rows, err := queryEntityRelations(ctx, tx, `WHERE id = $1`, id)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, domain.NotFound("實體關係不存在：%d", id)
	}
	return &rows[0], nil
}

// resolverFor 構造引用解析器；domainCode 非空時，省略業務域的編碼按該業務域解析。
func (s *Service) resolverFor(ctx context.Context, tx pgx.Tx, domainCode string) (*refResolver, error) {
	r := &refResolver{ctx: ctx, tx: tx}
	if domainCode != "" {
		d, err := s.GetDomain(ctx, tx, domainCode)
		if err != nil {
			return nil, err
		}
		r.domainID = d.ID
	}
	return r, nil
}

// ResolveTermRef 按 id、domain:code 解析路徑中的術語引用（如 /entities/{ref}/model、?entity=）。
func (s *Service) ResolveTermRef(ctx context.Context, tx pgx.Tx, ref string, types ...string) (int64, error) {
	r := &refResolver{ctx: ctx, tx: tx}
	var v any = ref
	if id, ok := parsePositive(ref); ok {
		v = float64(id)
	}
	t, err := r.resolve(v, "ref", types...)
	if err != nil {
		return 0, err
	}
	if t == nil {
		return 0, domain.NotFound("%s", r.errs[0][len("ref: "):])
	}
	return t.ID, nil
}

// parsePositive 解析正整數字符串。
func parsePositive(s string) (int64, bool) {
	var id int64
	if _, err := fmt.Sscanf(s, "%d", &id); err != nil || id <= 0 || fmt.Sprint(id) != s {
		return 0, false
	}
	return id, true
}

// joinKeys 解析並校驗關聯鍵：from 屬於起點實體、to 屬於終點實體，數據類型一致。
func joinKeys(ctx context.Context, r *refResolver, keys []JoinKeyIn, from, to int64) ([]map[string]int64, error) {
	if len(keys) == 0 {
		r.fail("join_keys", "至少需要一對關聯鍵")
		return nil, nil
	}
	out := []map[string]int64{}
	for i, k := range keys {
		pair := map[string]int64{}
		var types [2]*string
		for j, side := range []struct {
			name   string
			ref    any
			entity int64
		}{{"from", k.From, from}, {"to", k.To, to}} {
			path := fmt.Sprintf("join_keys[%d].%s", i, side.name)
			t, err := r.resolve(side.ref, path, domain.AttributeTypes...)
			if err != nil {
				return nil, err
			}
			if t == nil {
				continue
			}
			a, err := loadAttrDef(ctx, r.tx, t.ID)
			if err != nil {
				return nil, err
			}
			if a == nil || a.Entity == nil || *a.Entity != side.entity {
				r.fail(path, "屬性 %s 不屬於該側的實體", t.label())
				continue
			}
			types[j] = a.DataType
			pair[side.name] = t.ID
		}
		if types[0] != nil && types[1] != nil && *types[0] != *types[1] {
			r.fail(fmt.Sprintf("join_keys[%d]", i), "兩側屬性的數據類型不一致（%s / %s）", *types[0], *types[1])
		}
		out = append(out, pair)
	}
	return out, nil
}

// ListEntityRelations 列出實體關係：指定實體時返回以它為起點或終點的關係，否則返回全部。
func (s *Service) ListEntityRelations(ctx context.Context, tx pgx.Tx, entity string) ([]*EntityRelationOut, error) {
	var rows []entityRelRow
	var err error
	if entity == "" {
		rows, err = queryEntityRelations(ctx, tx, ``)
	} else {
		id, rerr := s.ResolveTermRef(ctx, tx, entity, "entity")
		if rerr != nil {
			return nil, rerr
		}
		rows, err = queryEntityRelations(ctx, tx, `WHERE from_entity_id = $1 OR to_entity_id = $1`, id)
	}
	if err != nil {
		return nil, err
	}
	return entityRelationsOut(ctx, tx, rows)
}

// CreateEntityRelation 新增實體關係；同一對實體下關係名唯一。
func (s *Service) createRelationNow(ctx context.Context, tx pgx.Tx, actor domain.Principal, in EntityRelationIn) (*EntityRelationOut, error) {
	r, err := s.resolverFor(ctx, tx, in.Domain)
	if err != nil {
		return nil, err
	}
	from, err := r.resolve(in.From, "from", "entity")
	if err != nil {
		return nil, err
	}
	to, err := r.resolve(in.To, "to", "entity")
	if err != nil {
		return nil, err
	}
	var keys []map[string]int64
	if from != nil && to != nil {
		if keys, err = joinKeys(ctx, r, in.JoinKeys, from.ID, to.ID); err != nil {
			return nil, err
		}
	}
	if err := r.err(); err != nil {
		return nil, err
	}
	var id int64
	err = tx.QueryRow(ctx, `INSERT INTO entity_relation (from_entity_id, to_entity_id, name, cardinality, join_keys,
		description, created_by,from_role,to_role,label,inverse_label,optional) VALUES ($1, $2, $3, $4, $5, $6, $7,$8,$9,$10,$11,coalesce($12,true)) RETURNING id`,
		from.ID, to.ID, *in.Name, *in.Cardinality, keys, in.Description, actor.Name, in.FromRole, in.ToRole, in.Label, in.InverseLabel, in.Optional).Scan(&id)
	if isUniqueViolation(err) {
		return nil, domain.Conflict("實體關係已存在：%s -[%s]-> %s", from.label(), *in.Name, to.label())
	}
	if err != nil {
		return nil, err
	}
	if err := audit(ctx, tx, actor, "create", "entity_relation", &id, in); err != nil {
		return nil, err
	}
	return s.entityRelation(ctx, tx, id)
}

// UpdateEntityRelation 修改實體關係的名稱、基數、關聯鍵或說明（兩端實體不可改，需要時刪除重建）。
func (s *Service) updateRelationNow(ctx context.Context, tx pgx.Tx, actor domain.Principal, id int64, in EntityRelationIn) (*EntityRelationOut, error) {
	row, err := getEntityRelation(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	row.RelationRoles.merge(in)
	if in.Name != nil {
		row.Name = *in.Name
	}
	if in.Cardinality != nil {
		row.Cardinality = *in.Cardinality
	}
	if in.SetDescription {
		row.Description = in.Description
	}
	if in.SetJoinKeys {
		r, err := s.resolverFor(ctx, tx, in.Domain)
		if err != nil {
			return nil, err
		}
		if row.JoinKeys, err = joinKeys(ctx, r, in.JoinKeys, row.From, row.To); err != nil {
			return nil, err
		}
		if err := r.err(); err != nil {
			return nil, err
		}
	}
	_, err = tx.Exec(ctx, `UPDATE entity_relation SET name = $2, cardinality = $3, join_keys = $4, description = $5,
		from_role=$6,to_role=$7,label=$8,inverse_label=$9,optional=$10,
 verification_state=CASE WHEN (cardinality,join_keys) IS DISTINCT FROM ($3::varchar,$4::jsonb) THEN 'stale' ELSE verification_state END,updated_at=now() WHERE id=$1`, id, row.Name, row.Cardinality, row.JoinKeys, row.Description, row.FromRole, row.ToRole, row.Label, row.InverseLabel, row.Optional)
	if isUniqueViolation(err) {
		return nil, domain.Conflict("同一對實體之間已有同名關係：%s", row.Name)
	}
	if err != nil {
		return nil, err
	}
	if err := audit(ctx, tx, actor, "update", "entity_relation", &id, in); err != nil {
		return nil, err
	}
	return s.entityRelation(ctx, tx, id)
}

// DeleteEntityRelation 刪除實體關係。
func (s *Service) deleteRelationNow(ctx context.Context, tx pgx.Tx, actor domain.Principal, id int64) error {
	if _, err := getEntityRelation(ctx, tx, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM entity_relation WHERE id = $1`, id); err != nil {
		return err
	}
	return audit(ctx, tx, actor, "delete", "entity_relation", &id, nil)
}

// entityRelation 讀取單條實體關係的輸出。
func (s *Service) entityRelation(ctx context.Context, tx pgx.Tx, id int64) (*EntityRelationOut, error) {
	row, err := getEntityRelation(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	out, err := entityRelationsOut(ctx, tx, []entityRelRow{*row})
	if err != nil {
		return nil, err
	}
	return out[0], nil
}

// isUniqueViolation 判斷是否違反唯一約束。
func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// ---------------- 實體模型視圖 ----------------

// MetricBrief 實體模型中的指標摘要。
type MetricBrief struct {
	*TermRefOut
	Kind string `json:"kind"`
}

// EntityModelOut 一個實體的完整模型：實體本身、屬性、關係、以它為主體的指標與規則。
type EntityModelOut struct {
	Release           string               `json:"release,omitempty"`
	RelationsRecorded *bool                `json:"relations_recorded,omitempty"`
	Entity            *TermOut             `json:"entity"`
	Attributes        []*TermOut           `json:"attributes"`
	Relations         []*EntityRelationOut `json:"relations"`
	Metrics           []MetricBrief        `json:"metrics"`
	Rules             []*TermRefOut        `json:"rules"`
}

// EntityModel 讀取實體模型。指標包括：度量屬於該實體的原子指標，以及以這些原子指標為基礎的派生指標。
func (s *Service) EntityModel(ctx context.Context, tx pgx.Tx, ref string, publishedOnly bool) (*EntityModelOut, error) {
	id, err := s.ResolveTermRef(ctx, tx, ref, "entity")
	if err != nil {
		return nil, err
	}
	out := &EntityModelOut{Attributes: []*TermOut{}, Metrics: []MetricBrief{}, Rules: []*TermRefOut{}}
	if out.Entity, err = s.TermWithSpec(ctx, tx, id); err != nil {
		return nil, err
	}
	if publishedOnly && out.Entity.Status != "published" {
		return nil, domain.NotFound("實體尚未發布：%s", ref)
	}
	attrs, err := int64Column(ctx, tx, `SELECT a.term_id FROM attribute_def a JOIN term t ON t.id = a.term_id
		WHERE a.entity_term_id = $1 ORDER BY a.is_key DESC, t.code`, id)
	if err != nil {
		return nil, err
	}
	for _, a := range attrs {
		t, err := s.TermWithSpec(ctx, tx, a)
		if err != nil {
			return nil, err
		}
		out.Attributes = append(out.Attributes, t)
	}
	if out.Relations, err = s.ListEntityRelations(ctx, tx, fmt.Sprint(id)); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `WITH atomic AS (
			SELECT m.term_id FROM metric_def m JOIN attribute_def a ON a.term_id = m.measure_attr_id
			WHERE m.metric_kind = 'atomic' AND a.entity_term_id = $1)
		SELECT term_id, 'atomic' FROM atomic
		UNION ALL
		SELECT m.term_id, 'derived' FROM metric_def m WHERE m.metric_kind = 'derived' AND m.base_metric_id IN (SELECT term_id FROM atomic)`, id)
	if err != nil {
		return nil, err
	}
	type pair struct {
		id   int64
		kind string
	}
	metrics, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (pair, error) {
		var p pair
		err := r.Scan(&p.id, &p.kind)
		return p, err
	})
	if err != nil {
		return nil, err
	}
	rules, err := int64Column(ctx, tx, `SELECT term_id FROM rule_def WHERE entity_term_id = $1 ORDER BY term_id`, id)
	if err != nil {
		return nil, err
	}
	ids := slices.Clone(rules)
	for _, p := range metrics {
		ids = append(ids, p.id)
	}
	m, err := loadMetaTerms(ctx, tx, ids)
	if err != nil {
		return nil, err
	}
	for _, p := range metrics {
		if t := m[p.id]; t != nil {
			out.Metrics = append(out.Metrics, MetricBrief{TermRefOut: t.ref(), Kind: p.kind})
		}
	}
	out.Rules = refsOf(m, rules...)
	if publishedOnly {
		out.Entity.Revision = nil
		if spec, ok := out.Entity.Spec.(*EntitySpecOut); ok {
			spec.Keys = slices.DeleteFunc(spec.Keys, func(t *TermRefOut) bool { return t.Status != "published" })
		}
		out.Attributes = slices.DeleteFunc(out.Attributes, func(t *TermOut) bool { t.Revision = nil; return t.Status != "published" })
		out.Metrics = slices.DeleteFunc(out.Metrics, func(t MetricBrief) bool { return t.Status != "published" })
		out.Rules = slices.DeleteFunc(out.Rules, func(t *TermRefOut) bool { return t.Status != "published" })
		out.Relations = slices.DeleteFunc(out.Relations, func(r *EntityRelationOut) bool {
			if r.From.Status != "published" || r.To.Status != "published" {
				return true
			}
			return slices.ContainsFunc(r.JoinKeys, func(k JoinKeyOut) bool { return k.From.Status != "published" || k.To.Status != "published" })
		})
	}

	return out, nil
}

// ---------------- 術語類型變更 ----------------

// guardTypeChange 術語類型變更會使結構化定義失效：被其他術語依賴時拒絕（409），否則清除舊定義。
func guardTypeChange(ctx context.Context, tx pgx.Tx, t *TermOut, newType string) error {
	if domain.SpecKind(newType) == domain.SpecKind(t.TermType) {
		return nil
	}
	rows, err := tx.Query(ctx, `SELECT DISTINCT d.code || ':' || x.code FROM term_dependency dep
		JOIN term x ON x.id = dep.term_id JOIN business_domain d ON d.id = x.domain_id
		WHERE dep.depends_on = $1 ORDER BY 1`, t.ID)
	if err != nil {
		return err
	}
	users, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	if len(users) > 0 {
		return domain.Conflict("術語被以下術語引用，不能修改類型：%v", users)
	}
	return clearSpec(ctx, tx, t.ID)
}
