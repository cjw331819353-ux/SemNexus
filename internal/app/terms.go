package app

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/cjw331819353-ux/SemNexus/internal/store"
)

// ---------------- 輸出結構 ----------------

// TermOut 術語（字段與 Python TermOut 一致）。
type TermOut struct {
	Governance
	ID         int64          `json:"id"`
	Domain     string         `json:"domain"`
	Subject    *string        `json:"subject"`
	Code       string         `json:"code"`
	Name       string         `json:"name"`
	NameEn     *string        `json:"name_en"`
	TermType   string         `json:"term_type"`
	Definition *string        `json:"definition"`
	Formula    *string        `json:"formula"`
	Owner      *string        `json:"owner"`
	Status     string         `json:"status"`
	Version    int            `json:"version"`
	ReplacedBy *int64         `json:"replaced_by"`
	Extra      map[string]any `json:"extra"`
	Spec       any            `json:"spec,omitempty"`     // 結構化定義（元模型）；只在單個術語的接口中返回，未建模時省略
	Revision   *RevisionBrief `json:"revision,omitempty"` // 已發布術語的待審修訂摘要；沒有時省略
	// Origin 為 manual（手建）或 generated（簡化建模推導）；GeneratedBy 指向生成它的主項術語。
	// 兩者只讀，不進入版本快照，避免同一口徑因建立方式不同而產生版本差異。
	Origin      string `json:"origin,omitempty"`
	GeneratedBy *int64 `json:"generated_by,omitempty"`
	ReviewBatch string `json:"review_batch,omitempty"` // 管理詳情中的待辦批次，不寫入發布快照。
	domainID    int64
	subjectID   *int64
}

// TermPage 術語分頁。
type TermPage struct {
	Items []*TermOut `json:"items"`
	Total int        `json:"total"`
}

// AliasBindingOut 別名綁定。
type AliasBindingOut struct {
	Locale        string  `json:"locale"`
	Ambiguous     bool    `json:"ambiguous"`
	Clarification *string `json:"clarification"`
	ID            int64   `json:"id,omitempty"`
	TermID        int64   `json:"term_id"`
	Text          string  `json:"text"`
	AliasType     string  `json:"alias_type"`
	ScopeDomain   *string `json:"scope_domain"`
	ScopeSubject  *string `json:"scope_subject"`
	Weight        float64 `json:"weight"`
	Source        string  `json:"source,omitempty"`
	Status        string  `json:"status"`
}

// ---------------- 輸入結構 ----------------

// AliasIn 新增別名。
type AliasIn struct {
	Locale        string   `json:"locale"`
	Ambiguous     bool     `json:"ambiguous"`
	Clarification *string  `json:"clarification"`
	Text          string   `json:"text"`
	AliasType     string   `json:"alias_type"`
	ScopeDomain   *string  `json:"scope_domain"`
	ScopeSubject  *string  `json:"scope_subject"`
	Weight        *float64 `json:"weight"`
}

// TermCreate 新建術語（創建後為草稿）。
type TermCreate struct {
	Governance
	GovernanceKeys []string       `json:"-"`
	Domain         string         `json:"domain"`
	Subject        *string        `json:"subject"`
	Code           string         `json:"code"`
	Name           string         `json:"name"`
	NameEn         *string        `json:"name_en"`
	TermType       string         `json:"term_type"`
	Definition     *string        `json:"definition"`
	Formula        *string        `json:"formula"`
	Owner          *string        `json:"owner"`
	Extra          map[string]any `json:"extra"`
	Aliases        []AliasIn      `json:"aliases"`
	Spec           map[string]any `json:"spec,omitempty"` // 結構化定義（元模型），可省略
	// Origin / GeneratedBy 只由簡化建模在服務內設定，不接受外部輸入。
	Origin      string `json:"-"`
	GeneratedBy *int64 `json:"-"`
}

// TermPatch 術語局部更新；Set* 表示字段出現在請求中。Subject 為空表示清除主題域。
type TermPatch struct {
	Aliases   []AliasIn       `json:"aliases,omitempty"`
	Relations *[]entityRelRow `json:"relations,omitempty"`
	Governance
	GovernanceKeys                                                                             []string
	Subject, Name, NameEn, TermType, Definition, Formula, Owner                                *string
	Extra                                                                                      map[string]any
	SetSubject, SetName, SetNameEn, SetTermType, SetDefinition, SetFormula, SetOwner, SetExtra bool
	Spec                                                                                       map[string]any // 結構化定義；SetSpec 且為 nil 表示清除
	SetSpec                                                                                    bool
	ManualSpecEdit                                                                             bool `json:"-"`
}

// TermQuery 術語列表過濾條件。
type TermQuery struct {
	ModelingKind                                           string
	Core, HideGenerated                                    bool
	Domain, Subject, TermType, Status, Code, Q, Visibility string
	Offset, Limit                                          int
}

// ---------------- 術語 ----------------

const termSelect = `SELECT t.id, d.code, s.path, t.code, t.name, t.name_en, t.term_type, t.definition,
	t.formula, t.owner, t.status, t.version, t.replaced_by, t.extra, t.domain_id, t.subject_id,t.steward,t.tags,t.scope,to_char(t.valid_from,'YYYY-MM-DD'),to_char(t.valid_to,'YYYY-MM-DD'),t.external_iri,
	t.visibility,t.origin,t.generated_by
	FROM term t JOIN business_domain d ON d.id = t.domain_id LEFT JOIN subject_area s ON s.id = t.subject_id`

// scanTerm 讀取一行術語。
func scanTerm(row pgx.Row) (*TermOut, error) {
	t := &TermOut{}
	err := row.Scan(&t.ID, &t.Domain, &t.Subject, &t.Code, &t.Name, &t.NameEn, &t.TermType, &t.Definition,
		&t.Formula, &t.Owner, &t.Status, &t.Version, &t.ReplacedBy, &t.Extra, &t.domainID, &t.subjectID, &t.Steward, &t.Tags, &t.Scope, &t.ValidFrom, &t.ValidTo, &t.ExternalIRI,
		&t.Visibility, &t.Origin, &t.GeneratedBy)
	if t.Extra == nil {
		t.Extra = map[string]any{}
	}
	return t, err
}

// GetTerm 按 id 查術語，不存在返回 404。
func (s *Service) GetTerm(ctx context.Context, tx pgx.Tx, id int64) (*TermOut, error) {
	t, err := scanTerm(tx.QueryRow(ctx, termSelect+` WHERE t.id = $1`, id))
	if store.IsNoRows(err) {
		return nil, domain.NotFound("術語不存在：%d", id)
	}
	return t, err
}

// lockTerm 序列化同一術語的修訂與審批，確保版本快照在並行提交時只建立一次。
func lockTerm(ctx context.Context, tx pgx.Tx, id int64) (*TermOut, error) {
	t, err := scanTerm(tx.QueryRow(ctx, termSelect+" WHERE t.id=$1 FOR NO KEY UPDATE OF t", id))
	if store.IsNoRows(err) {
		return nil, domain.NotFound("術語不存在：%d", id)
	}
	return t, err
}

// ListTerms 按條件分頁查詢術語（按 id 升序）；主題域過濾只在指定業務域時生效。
func (s *Service) ListTerms(ctx context.Context, tx pgx.Tx, q TermQuery) (*TermPage, error) {
	var where []string
	var args []any
	add := func(cond string, v any) {
		args = append(args, v)
		where = append(where, fmt.Sprintf(cond, len(args)))
	}
	if q.Core {
		where = append(where, `(t.term_type IN ('entity','metric','dimension','dim_value') OR (t.term_type='rule' AND EXISTS(SELECT FROM rule_def r WHERE r.term_id=t.id AND r.rule_kind='filter')) OR (t.term_type='attribute' AND EXISTS(SELECT FROM attribute_def a WHERE a.term_id=t.id AND a.kind IN ('dimension','time'))))`)
	}
	if q.ModelingKind == "dimension" {
		where = append(where, `EXISTS(SELECT FROM attribute_def a WHERE a.term_id=t.id AND a.kind IN ('dimension','time'))`)
	}
	if q.ModelingKind == "qualifier" {
		where = append(where, `EXISTS(SELECT FROM rule_def r WHERE r.term_id=t.id AND r.rule_kind='filter' AND r.execution_mode='compile_to_filter')`)
	}
	if q.HideGenerated {
		where = append(where, "t.origin<>'generated'")
	}
	if q.Domain != "" {
		d, err := s.GetDomain(ctx, tx, q.Domain)
		if err != nil {
			return nil, err
		}
		add("t.domain_id = $%d", d.ID)
		if q.Subject != "" {
			sub, err := s.ResolveSubject(ctx, tx, d, q.Subject)
			if err != nil {
				return nil, err
			}
			add("t.subject_id = $%d", sub.ID)
		}
	}
	if q.TermType != "" {
		add("t.term_type = $%d", q.TermType)
	}
	if q.Status != "" {
		add("t.status = $%d", q.Status)
	}
	if q.Visibility != "" {
		add("t.visibility = $%d", q.Visibility)
	}
	if q.Code != "" {
		add("t.code = $%d", q.Code)
	}
	if q.Q != "" {
		add("t.name ILIKE $%d", "%"+q.Q+"%")
	}
	cond := ""
	if len(where) > 0 {
		cond = " WHERE " + strings.Join(where, " AND ")
	}
	page := &TermPage{Items: []*TermOut{}}
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM term t`+cond, args...).Scan(&page.Total); err != nil {
		return nil, err
	}
	args = append(args, q.Offset, q.Limit)
	rows, err := tx.Query(ctx, fmt.Sprintf(`%s%s ORDER BY t.id OFFSET $%d LIMIT $%d`,
		termSelect, cond, len(args)-1, len(args)), args...)
	if err != nil {
		return nil, err
	}
	items, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (*TermOut, error) { return scanTerm(r) })
	if err != nil {
		return nil, err
	}
	page.Items = append(page.Items, items...)
	return page, nil
}

// DefaultVisibility 決定未明確指定時的可見性。鍵、度量、描述類屬性在沒有別名時是計算管線（internal）；
// 種類為 dimension / time 的屬性是使用者的分組角度，與其餘術語類型一樣為 public。
// 規則與遷移 0016 對既有數據及舊快照的推導一致。
func DefaultVisibility(termType, attrKind string, hasAliases bool) string {
	if termType == "attribute" && !hasAliases && !publicAttrKind(attrKind) {
		return "internal"
	}
	return "public"
}

// publicAttrKind 判斷屬性種類是否屬於使用者會直接用來分組或篩選的角度。
func publicAttrKind(kind string) bool { return kind == "dimension" || kind == "time" }

// specKind 讀取請求 spec 中的屬性種類；沒有或不是字串時返回空字串。
func specKind(spec map[string]any) string {
	k, _ := spec["kind"].(string)
	return k
}

// CreateTerm 新建草稿術語並添加初始別名。
func (s *Service) CreateTerm(ctx context.Context, tx pgx.Tx, actor domain.Principal, in TermCreate) (*TermOut, error) {
	d, err := s.GetDomain(ctx, tx, in.Domain)
	if err != nil {
		return nil, err
	}
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM term WHERE domain_id = $1 AND code = $2)`,
		d.ID, in.Code).Scan(&exists); err != nil {
		return nil, err
	}
	if exists {
		return nil, domain.Conflict("術語 code 已存在：%s/%s", in.Domain, in.Code)
	}
	var subjectID *int64
	if in.Subject != nil && *in.Subject != "" {
		sub, err := s.ResolveSubject(ctx, tx, d, *in.Subject)
		if err != nil {
			return nil, err
		}
		subjectID = &sub.ID
	}
	if in.Visibility == "" {
		in.Visibility = DefaultVisibility(in.TermType, specKind(in.Spec), len(in.Aliases) > 0)
	}
	if in.Origin == "" {
		in.Origin = "manual"
	}
	if err := in.Governance.validate(); err != nil {
		return nil, err
	}
	if in.Extra == nil {
		in.Extra = map[string]any{}
	}
	var id int64
	if err := tx.QueryRow(ctx,
		`INSERT INTO term (domain_id, subject_id, code, name, name_en, term_type, definition, formula, owner,
		                   extra, status, created_by, updated_by,steward,tags,scope,valid_from,valid_to,external_iri,visibility,origin,generated_by)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, 'draft', $11, $11,$12,$13,$14,$15::text::date,$16::text::date,$17,$18,$19,$20) RETURNING id`,
		d.ID, subjectID, in.Code, in.Name, in.NameEn, in.TermType, in.Definition, in.Formula, in.Owner,
		in.Extra, actor.Name, in.Steward, in.Tags, in.Scope, in.ValidFrom, in.ValidTo, in.ExternalIRI,
		in.Visibility, in.Origin, in.GeneratedBy).Scan(&id); err != nil {
		return nil, err
	}
	t, err := s.GetTerm(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	for _, a := range in.Aliases {
		if _, err := s.AddAlias(ctx, tx, actor, t, a, "manual", ""); err != nil {
			return nil, err
		}
	}
	if in.Spec != nil {
		if err := s.saveSpec(ctx, tx, t, in.Spec); err != nil {
			return nil, err
		}
	}
	if err := audit(ctx, tx, actor, "create", "term", &t.ID, in); err != nil {
		return nil, err
	}
	return s.TermWithSpec(ctx, tx, t.ID)
}

// UpdateTerm 局部更新術語：草稿 / 審核中的術語直接修改；已發布的術語修改存為待審修訂，
// 審批後才生效並升版本（當前發布版在此期間繼續對外）；已廢棄不可改。note 是修訂說明，只用於已發布術語。
func (s *Service) UpdateTerm(ctx context.Context, tx pgx.Tx, actor domain.Principal, id int64, p TermPatch, note *string) (*TermOut, error) {
	// 優先取得批次鎖以便在本次編輯內撤銷失效審核。若另一審批已持鎖，它會在成員鎖上重查摘要。
	var group string
	err := tx.QueryRow(ctx, `SELECT g.code FROM change_set g JOIN change_set_item i ON i.change_set_id=g.id WHERE i.term_id=$1 AND i.pending AND g.state='in_review' FOR UPDATE OF g SKIP LOCKED`, id).Scan(&group)
	if err != nil && !store.IsNoRows(err) {
		return nil, err
	}
	out, err := s.updateTermContent(ctx, tx, actor, id, p, note)
	if err == nil && group != "" {
		_, err = s.ChangeAction(ctx, tx, actor, group, "inspect", nil)
	}
	return out, err
}

// TermDetail 附加術語現在所屬的待審批次，提供詳情頁入口。版本與消費接口繼續讀取各自的快照。
func (s *Service) TermDetail(ctx context.Context, tx pgx.Tx, id int64) (*TermOut, error) {
	t, err := s.TermWithSpec(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	err = tx.QueryRow(ctx, `SELECT g.code FROM change_set g JOIN change_set_item i ON i.change_set_id=g.id
		WHERE i.term_id=$1 AND i.pending`, id).Scan(&t.ReviewBatch)
	if store.IsNoRows(err) {
		return t, nil
	}
	return t, err
}

// EditTerm 將人工修訂的生成項加入主項的批次。若批次只審過主項便先撤銷原摘要，再原子加入新成員。
// 首次修訂沿用作者在同域的開放批次，直接編輯及簡化建模以相同順序鎖定業務域。
func (s *Service) EditTerm(ctx context.Context, tx pgx.Tx, actor domain.Principal, id int64, p TermPatch, note *string) (*TermOut, error) {
	t, err := s.GetTerm(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	p.ManualSpecEdit = p.SetSpec
	if t.Visibility != "internal" || t.GeneratedBy == nil {
		return s.UpdateTerm(ctx, tx, actor, id, p, note)
	}
	if _, err = tx.Exec(ctx, "SELECT id FROM business_domain WHERE id=$1 FOR UPDATE", t.domainID); err != nil {
		return nil, err
	}
	var member int64
	var batch ChangeSet
	err = tx.QueryRow(ctx, `SELECT i.term_id,g.id,g.code,g.state,g.manifest_hash
		FROM change_set_item i JOIN change_set g ON g.id=i.change_set_id
		WHERE i.pending AND i.term_id IN ($1,$2) ORDER BY (i.term_id=$1) DESC LIMIT 1 FOR UPDATE OF g`,
		id, *t.GeneratedBy).Scan(&member, &batch.ID, &batch.Code, &batch.State, &batch.Hash)
	switch {
	case store.IsNoRows(err):
		batch.Code, err = modelingChangeCode(ctx, tx, actor.Name, t.domainID)
	case err == nil && member != id && batch.State == "in_review":
		err = reopenChange(ctx, tx, actor.Name, &batch)
	}
	if err != nil {
		return nil, err
	}
	out, err := s.UpdateTerm(ctx, tx, actor, id, p, note)
	if err != nil {
		return nil, err
	}
	if member != id {
		if _, err = s.PutChange(ctx, tx, actor, batch.Code, "修訂 "+t.Name, []ChangeItem{{Term: id}}); err != nil {
			return nil, err
		}
	}
	out.ReviewBatch = batch.Code
	return out, nil
}

// updateTermContent 在術語鎖內套用草稿或建立待審修訂，沿用版本與搜尋索引流程。
func (s *Service) updateTermContent(ctx context.Context, tx pgx.Tx, actor domain.Principal, id int64, p TermPatch, note *string) (*TermOut, error) {
	t, err := lockTerm(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if t.Status == "deprecated" {
		return nil, domain.Conflict("已廢棄術語不能修改")
	}
	if p.ManualSpecEdit {
		key := ""
		if t.TermType == "model" && t.Origin == "generated" {
			key = "modeling_custom"
		}
		if _, explicit := p.Spec["dimensions"]; explicit && t.TermType == "metric" {
			var managed bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM term WHERE generated_by=$1 AND term_type='model' AND origin='generated')", id).Scan(&managed); err != nil {
				return nil, err
			}
			if managed {
				key = "modeling_fixed_dimensions"
			}
		}
		if key != "" {
			if !p.SetExtra {
				p.Extra = t.Extra
				rev, err := loadRevision(ctx, tx, t.ID)
				if err != nil {
					return nil, err
				}
				if rev != nil && rev.Patch.SetExtra {
					p.Extra = rev.Patch.Extra
				}
			}
			if p.Extra == nil {
				p.Extra = map[string]any{}
			}
			p.Extra[key] = true
			p.SetExtra = true
		}
	}
	if t.Status == "published" {
		return s.reviseTerm(ctx, tx, actor, t, p, note)
	}
	if err := s.applyPatch(ctx, tx, actor, t, p); err != nil {
		return nil, err
	}
	if err := enqueueTerm(ctx, tx, t.ID); err != nil {
		return nil, err
	}
	if err := audit(ctx, tx, actor, "update", "term", &t.ID, p); err != nil {
		return nil, err
	}
	return s.TermWithSpec(ctx, tx, t.ID)
}

// applyPatch 把局部修改寫入術語行與結構化定義（不改狀態與版本）；t 會被就地修改。
func (s *Service) applyPatch(ctx context.Context, tx pgx.Tx, actor domain.Principal, t *TermOut, p TermPatch) error {
	if err := s.applyImportAliases(ctx, tx, actor, t, p.Aliases); err != nil {
		return err
	}
	t.Governance.apply(p.Governance, p.GovernanceKeys)
	if err := t.Governance.validate(); err != nil {
		return err
	}
	if p.SetSubject {
		t.subjectID = nil
		if p.Subject != nil && *p.Subject != "" {
			sub, err := s.ResolveSubject(ctx, tx, &DomainOut{ID: t.domainID, Code: t.Domain}, *p.Subject)
			if err != nil {
				return err
			}
			t.subjectID = &sub.ID
		}
	}
	if p.SetName {
		t.Name = *p.Name
	}
	if p.SetNameEn {
		t.NameEn = p.NameEn
	}
	if p.SetTermType && *p.TermType != t.TermType {
		if err := guardTypeChange(ctx, tx, t, *p.TermType); err != nil {
			return err
		}
		t.TermType = *p.TermType
		// 屬性升為維度等使用者詞彙時，未明確指定可見性就改為 public，否則維度會從檢索中消失。
		if t.TermType != "attribute" && t.Visibility == "internal" && !slices.Contains(p.GovernanceKeys, "visibility") {
			t.Visibility = "public"
		}
		if t.TermType == "dimension" && !p.SetSpec {
			// attribute → dimension 時沿用原定義，但 維度可沿用 dimension 或 time 種類
			if a, err := loadAttrDef(ctx, tx, t.ID); err != nil {
				return err
			} else if a != nil && a.Kind != "dimension" && a.Kind != "time" {
				return domain.Invalid("term_type: 屬性種類是 %s，不能改為 dimension（請同時提交 spec 或改用 attribute）", a.Kind)
			}
		}
	}
	// 屬性改為 dimension / time 種類時自動升為 public；只升不降，避免使用者已公開的詞被悄悄隱藏。
	if p.SetSpec && t.TermType == "attribute" && t.Visibility == "internal" && publicAttrKind(specKind(p.Spec)) &&
		!slices.Contains(p.GovernanceKeys, "visibility") {
		t.Visibility = "public"
	}
	if p.SetDefinition {
		t.Definition = p.Definition
	}
	if p.SetFormula {
		t.Formula = p.Formula
	}
	if p.SetOwner {
		t.Owner = p.Owner
	}
	if p.SetExtra {
		t.Extra = p.Extra
	}
	if _, err := tx.Exec(ctx,
		`UPDATE term SET subject_id = $2, name = $3, name_en = $4, term_type = $5, definition = $6, formula = $7,
		        owner = $8, extra = $9, updated_by = $10, updated_at = now(),steward=$11,tags=$12,scope=$13,valid_from=$14::text::date,valid_to=$15::text::date,external_iri=$16,visibility=$17 WHERE id = $1`,
		t.ID, t.subjectID, t.Name, t.NameEn, t.TermType, t.Definition, t.Formula, t.Owner, t.Extra,
		actor.Name, t.Steward, t.Tags, t.Scope, t.ValidFrom, t.ValidTo, t.ExternalIRI, t.Visibility); err != nil {
		return err
	}
	if p.Relations != nil {
		if err := applyRelationRows(ctx, tx, t.ID, *p.Relations, actor.Name); err != nil {
			return err
		}
	}
	if p.SetSpec {
		return s.saveSpec(ctx, tx, t, p.Spec)
	}
	return nil
}

// Transition 執行生命週期動作。審批時一併發布草稿別名並寫版本快照；廢棄時可指定替代術語。
// 已發布術語有待審修訂時，submit / reject / approve 作用於修訂（見 reviewRevision）。
func (s *Service) Transition(ctx context.Context, tx pgx.Tx, actor domain.Principal, id int64, action string, replacedBy *int64, comments ...*string) (*TermOut, error) {
	var comment *string
	if len(comments) > 0 {
		comment = comments[0]
	}
	t, err := lockTerm(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if err := actor.Require(domain.RequiredRole(action)); err != nil {
		return nil, err
	}
	rev, err := loadRevision(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	var pending bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM change_set_item WHERE term_id=$1 AND pending)", id).Scan(&pending); err != nil {
		return nil, err
	}
	if pending || (t.Visibility == "internal" && t.GeneratedBy != nil && (action == "submit" || action == "approve")) {
		return nil, domain.Conflict("術語已在變更集中，請整批審查")
	}
	if t.Status == "published" && rev != nil && action != "deprecate" {
		out, err := s.reviewRevision(ctx, tx, actor, t, rev, action)
		if err == nil {
			err = s.recordTermReview(ctx, tx, actor, t.ID, action, comment)
		}
		return out, err
	}
	next, err := domain.NextStatus(t.Status, action)
	if err != nil {
		return nil, err
	}
	// 元模型：提交與審批前運行完整性校驗；審批還要求依賴的術語都已發布
	if action == "submit" || action == "approve" {
		if err := s.requireValid(ctx, tx, t.ID); err != nil {
			return nil, err
		}
	}
	if action == "approve" {
		if err := requireDepsPublished(ctx, tx, t.ID); err != nil {
			return nil, err
		}
		if err := publishDraftAliases(ctx, tx, t.ID); err != nil {
			return nil, err
		}
	}
	payload := map[string]any{}
	if action == "deprecate" {
		if err := s.prepareDeprecate(ctx, tx, t, replacedBy, rev, payload); err != nil {
			return nil, err
		}
	}
	if _, err := tx.Exec(ctx,
		`UPDATE term SET status = $2, replaced_by = $3, updated_by = $4, updated_at = now() WHERE id = $1`,
		t.ID, next, t.ReplacedBy, actor.Name); err != nil {
		return nil, err
	}
	if action == "deprecate" && t.ReplacedBy != nil {
		if _, err := tx.Exec(ctx, `INSERT INTO term_relation (from_term_id, to_term_id, rel_type, created_by)
			VALUES ($1, $2, 'replaced_by', $3) ON CONFLICT DO NOTHING`, t.ID, *t.ReplacedBy, actor.Name); err != nil {
			return nil, err
		}
	}
	if action == "approve" {
		if err := s.recordVersion(ctx, tx, t.ID, nil, actor.Name); err != nil {
			return nil, err
		}
	}
	if err := enqueueTerm(ctx, tx, t.ID); err != nil {
		return nil, err
	}
	var auditPayload any
	if len(payload) > 0 {
		auditPayload = payload
	}
	if err := s.recordTermReview(ctx, tx, actor, t.ID, action, comment); err != nil {
		return nil, err
	}
	if err := audit(ctx, tx, actor, action, "term", &t.ID, auditPayload); err != nil {
		return nil, err
	}
	return s.TermWithSpec(ctx, tx, t.ID)
}

// prepareDeprecate 廢棄前的檢查：替代術語必須存在且不是自己；沒有替代術語時，不能仍被已發布術語引用（廢棄保護）。
// 有待審修訂時一併丟棄。payload 收集審計信息。
func (s *Service) prepareDeprecate(ctx context.Context, tx pgx.Tx, t *TermOut, replacedBy *int64, rev *revisionRow, payload map[string]any) error {
	if replacedBy != nil {
		if *replacedBy == t.ID {
			return domain.Invalid("replaced_by 不能指向自己")
		}
		if _, err := s.GetTerm(ctx, tx, *replacedBy); err != nil {
			return err
		}
		t.ReplacedBy = replacedBy
		payload["replaced_by"] = *replacedBy
	} else {
		users, err := publishedDependents(ctx, tx, t.ID)
		if err != nil {
			return err
		}
		if len(users) > 0 {
			return domain.Conflict("仍被以下已發布術語引用，請指定 replaced_by 或先修改下游：%s", strings.Join(users, ", "))
		}
	}
	if rev != nil {
		if _, err := tx.Exec(ctx, `DELETE FROM term_revision WHERE term_id = $1`, t.ID); err != nil {
			return err
		}
		payload["discarded_revision"] = true
	}
	return nil
}

// requireDepsPublished 審批時要求依賴的術語都已發布。
func requireDepsPublished(ctx context.Context, tx pgx.Tx, id int64) error {
	pending, err := unpublishedDeps(ctx, tx, id)
	if err != nil {
		return err
	}
	if len(pending) > 0 {
		return domain.Conflict("依賴的術語尚未發布：%s", strings.Join(pending, ", "))
	}
	return nil
}

// publishDraftAliases 審批時一併發布術語的草稿別名。
func publishDraftAliases(ctx context.Context, tx pgx.Tx, id int64) error {
	_, err := tx.Exec(ctx,
		`UPDATE alias_binding SET status = 'published', updated_at = now() WHERE term_id = $1 AND status = 'draft'`, id)
	return err
}

// ---------------- 別名 ----------------

const bindingSelect = `SELECT b.id, b.term_id, a.text, b.alias_type, sd.code, ss.path, b.weight, b.source, b.status,b.locale,b.ambiguous,b.clarification
	FROM alias_binding b JOIN alias a ON a.id = b.alias_id
	LEFT JOIN business_domain sd ON sd.id = b.scope_domain_id
	LEFT JOIN subject_area ss ON ss.id = b.scope_subject_id`

// scanBinding 讀取一行別名綁定。
func scanBinding(row pgx.Row) (*AliasBindingOut, error) {
	b := &AliasBindingOut{}
	err := row.Scan(&b.ID, &b.TermID, &b.Text, &b.AliasType, &b.ScopeDomain, &b.ScopeSubject, &b.Weight, &b.Source, &b.Status, &b.Locale, &b.Ambiguous, &b.Clarification)
	return b, err
}

// getOrCreateAlias 按歸一化文本去重；歸一化與拼音由智能語義引擎計算（不需要詞典）。
func (s *Service) getOrCreateAlias(ctx context.Context, tx pgx.Tx, text string) (int64, error) {
	text = strings.TrimSpace(text)
	items, err := s.Engine.Analyze(ctx, []string{text}, -1, true)
	if err != nil {
		return 0, err
	}
	norm := items[0].GetNormalized()
	var pinyin *string
	if p := items[0].GetPinyin(); p != "" {
		pinyin = &p
	}
	var id int64
	err = tx.QueryRow(ctx, `SELECT id FROM alias WHERE text_norm = $1`, norm).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !store.IsNoRows(err) {
		return 0, err
	}
	err = tx.QueryRow(ctx, `INSERT INTO alias (text, text_norm, pinyin) VALUES ($1, $2, $3) RETURNING id`,
		text, norm, pinyin).Scan(&id)
	return id, err
}

// AddAlias 給術語添加別名綁定。forceStatus 為空時：術語已發布且操作者是審核員 → 直接生效，否則草稿。
func (s *Service) AddAlias(ctx context.Context, tx pgx.Tx, actor domain.Principal, t *TermOut, in AliasIn, source, forceStatus string) (*AliasBindingOut, error) {
	var scopeDomain *DomainOut
	var scopeDomainID, scopeSubjectID *int64
	if in.ScopeDomain != nil && *in.ScopeDomain != "" {
		d, err := s.GetDomain(ctx, tx, *in.ScopeDomain)
		if err != nil {
			return nil, err
		}
		scopeDomain, scopeDomainID = d, &d.ID
	}
	if in.ScopeSubject != nil && *in.ScopeSubject != "" {
		within := scopeDomain
		if within == nil {
			within = &DomainOut{ID: t.domainID, Code: t.Domain}
		}
		sub, err := s.ResolveSubject(ctx, tx, within, *in.ScopeSubject)
		if err != nil {
			return nil, err
		}
		scopeSubjectID = &sub.ID
	}
	aliasID, err := s.getOrCreateAlias(ctx, tx, in.Text)
	if err != nil {
		return nil, err
	}
	var exists bool
	if err := tx.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM alias_binding WHERE alias_id = $1 AND term_id = $2
		   AND scope_domain_id IS NOT DISTINCT FROM $3 AND scope_subject_id IS NOT DISTINCT FROM $4)`,
		aliasID, t.ID, scopeDomainID, scopeSubjectID).Scan(&exists); err != nil {
		return nil, err
	}
	if exists {
		return nil, domain.Conflict("別名綁定已存在：%s → %s", in.Text, t.Code)
	}
	status := forceStatus
	if status == "" {
		status = "draft"
		if t.Status == "published" && actor.Has("reviewer") {
			status = "published"
		}
	}
	weight, aliasType := 1.0, in.AliasType
	if in.Weight != nil {
		weight = *in.Weight
	}
	if in.Locale == "" {
		in.Locale = "zh"
	}
	if aliasType == "" {
		aliasType = "slang"
	}
	var id int64
	if err := tx.QueryRow(ctx,
		`INSERT INTO alias_binding (alias_id, term_id, alias_type, scope_domain_id, scope_subject_id, weight, source, status,locale,ambiguous,clarification)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8,$9,$10,$11) RETURNING id`,
		aliasID, t.ID, aliasType, scopeDomainID, scopeSubjectID, weight, source, status, in.Locale, in.Ambiguous, in.Clarification).Scan(&id); err != nil {
		return nil, err
	}
	if err := enqueueTerm(ctx, tx, t.ID); err != nil {
		return nil, err
	}
	if err := audit(ctx, tx, actor, "add_alias", "term", &t.ID, in); err != nil {
		return nil, err
	}
	return scanBinding(tx.QueryRow(ctx, bindingSelect+` WHERE b.id = $1`, id))
}

// ListAliases 列出術語的全部別名綁定（按 id 升序）。
func (s *Service) ListAliases(ctx context.Context, tx pgx.Tx, termID int64) ([]*AliasBindingOut, error) {
	if _, err := s.GetTerm(ctx, tx, termID); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, bindingSelect+` WHERE b.term_id = $1 ORDER BY b.id`, termID)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (*AliasBindingOut, error) { return scanBinding(r) })
	if out == nil {
		out = []*AliasBindingOut{}
	}
	return out, err
}

// getBinding 按 id 查別名綁定，不存在返回 404。
func (s *Service) getBinding(ctx context.Context, tx pgx.Tx, id int64) (*AliasBindingOut, error) {
	b, err := scanBinding(tx.QueryRow(ctx, bindingSelect+` WHERE b.id = $1`, id))
	if store.IsNoRows(err) {
		return nil, domain.NotFound("別名綁定不存在：%d", id)
	}
	return b, err
}

// ApproveBinding 審核通過一條別名綁定（需要 reviewer）。
func (s *Service) ApproveBinding(ctx context.Context, tx pgx.Tx, actor domain.Principal, id int64) (*AliasBindingOut, error) {
	if err := actor.Require("reviewer"); err != nil {
		return nil, err
	}
	b, err := s.getBinding(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `UPDATE alias_binding SET status = 'published', updated_at = now() WHERE id = $1`, id); err != nil {
		return nil, err
	}
	b.Status = "published"
	if err := enqueueTerm(ctx, tx, b.TermID); err != nil {
		return nil, err
	}
	return b, audit(ctx, tx, actor, "approve_alias", "alias_binding", &b.ID, nil)
}

// DeleteBinding 刪除一條別名綁定。
func (s *Service) DeleteBinding(ctx context.Context, tx pgx.Tx, actor domain.Principal, id int64) error {
	b, err := s.getBinding(ctx, tx, id)
	if err != nil {
		return err
	}
	if err := enqueueTerm(ctx, tx, b.TermID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM alias_binding WHERE id = $1`, id); err != nil {
		return err
	}
	return audit(ctx, tx, actor, "delete_alias", "alias_binding", &b.ID, nil)
}
