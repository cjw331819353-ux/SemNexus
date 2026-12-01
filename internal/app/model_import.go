package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/cjw331819353-ux/SemNexus/internal/store"
)

// ModelImport 是同域聲明式元模型。先登記所有術語，再解析定義，因此可引用清單稍後宣告的對象。
type ModelImport struct {
	Domain    string
	Terms     []TermCreate
	Relations []EntityRelationIn
}

// ModelImportItem 說明單個術語或關係的處置。成功套用才返回可繼續送審的 id。
type ModelImportItem struct {
	Code   string `json:"code"`
	Kind   string `json:"kind"`
	ID     int64  `json:"id,omitempty"`
	Action string `json:"action"`
}

// ModelImportOut 回傳處置統計、錯誤位置與是否真的寫入資料庫。
type ModelImportOut struct {
	Applied   bool              `json:"applied"`
	DryRun    bool              `json:"dry_run"`
	Created   int               `json:"created"`
	Updated   int               `json:"updated"`
	Unchanged int               `json:"unchanged"`
	Errors    int               `json:"errors"`
	Detail    string            `json:"detail,omitempty"`
	Items     []ModelImportItem `json:"items"`
}

// importPatch 比較正規化後的定義，以同義引用、可加性預設值或推導的 key 重匯時仍是冪等。
// 已發布術語與既有修訂合併比較，實際修改交回正常的待審修訂流程。
func (s *Service) importPatch(ctx context.Context, tx pgx.Tx, p domain.Principal, t *TermOut, in TermCreate) (bool, error) {
	patch := TermPatch{SetName: true, Name: &in.Name, SetDefinition: in.Definition != nil, Definition: in.Definition,
		SetSpec: in.Spec != nil, Spec: in.Spec}
	merged := patch
	before, err := s.TermWithSpec(ctx, tx, t.ID)
	if err != nil {
		return false, err
	}
	if before.Revision != nil {
		rev, err := loadRevision(ctx, tx, t.ID)
		if err != nil {
			return false, err
		}
		merged = mergePatch(rev.Patch, patch)
		preview, err := s.GetRevision(ctx, tx, p, t.ID)
		if err != nil {
			return false, err
		}
		before = preview.Preview
	}
	var changed bool
	err = s.trialApply(ctx, tx, p, t, merged, func(sp pgx.Tx) error {
		after, err := s.TermWithSpec(ctx, sp, t.ID)
		if err != nil {
			return err
		}
		changes, err := domain.DiffJSON(before, after, "revision")
		changed = len(changes) > 0
		return err
	})
	if err != nil || !changed {
		return false, err
	}
	if t.Status == "in_review" {
		return false, domain.Conflict("術語正在審核中：%s", t.Code)
	}
	_, err = s.UpdateTerm(ctx, tx, p, t.ID, patch, nil)
	return true, err
}

// importRelation 以兩端實體及名稱識別關係。先解析關聯鍵再比較，避免僅因引用寫法不同而重寫。
func (s *Service) importRelation(ctx context.Context, tx pgx.Tx, p domain.Principal, in EntityRelationIn) (int64, string, error) {
	r, err := s.resolverFor(ctx, tx, in.Domain)
	if err != nil {
		return 0, "", err
	}
	from, err := r.resolve(in.From, "from", "entity")
	if err != nil {
		return 0, "", err
	}
	to, err := r.resolve(in.To, "to", "entity")
	if err != nil {
		return 0, "", err
	}
	if err := r.err(); err != nil {
		return 0, "", err
	}
	rows, err := queryEntityRelations(ctx, tx, "WHERE from_entity_id=$1 AND to_entity_id=$2 AND name=$3", from.ID, to.ID, *in.Name)
	if err != nil {
		return 0, "", err
	}
	if len(rows) == 0 {
		rel, err := s.CreateEntityRelation(ctx, tx, p, in)
		if err != nil {
			return 0, "", err
		}
		return rel.ID, "create", nil
	}
	row := rows[0]
	keys, err := joinKeys(ctx, r, in.JoinKeys, from.ID, to.ID)
	if err != nil {
		return 0, "", err
	}
	if err := r.err(); err != nil {
		return 0, "", err
	}
	if row.Cardinality == *in.Cardinality && eqStr(row.Description, in.Description) && canonical(row.JoinKeys) == canonical(keys) {
		return row.ID, "unchanged", nil
	}
	_, err = s.UpdateEntityRelation(ctx, tx, p, row.ID, in)
	return row.ID, "update", err
}

// applyModel 登記術語、寫入定義和關係後，在保存點套用待審定義校驗整個模型。
// 同域匯入持有域行鎖，並行重試共用相同編碼與關係身分。
func (s *Service) applyModel(ctx context.Context, tx pgx.Tx, p domain.Principal, in ModelImport, out *ModelImportOut) error {
	d, err := s.GetDomain(ctx, tx, in.Domain)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "SELECT id FROM business_domain WHERE id=$1 FOR UPDATE", d.ID); err != nil {
		return err
	}
	terms := make([]*TermOut, len(in.Terms))
	for i, it := range in.Terms {
		var id int64
		err := tx.QueryRow(ctx, "SELECT id FROM term WHERE domain_id=$1 AND code=$2 FOR UPDATE", d.ID, it.Code).Scan(&id)
		action := "unchanged"
		switch {
		case store.IsNoRows(err):
			it.Spec = nil
			terms[i], err = s.CreateTerm(ctx, tx, p, it)
			action = "create"
		case err == nil:
			terms[i], err = s.GetTerm(ctx, tx, id)
		}
		if err != nil {
			return err
		}
		t := terms[i]
		if t.TermType != it.TermType || t.Status == "deprecated" {
			return domain.Conflict("%s 的類型或狀態不允許此匯入", it.Code)
		}
		out.Items = append(out.Items, ModelImportItem{Code: it.Code, Kind: it.TermType, ID: t.ID, Action: action})
	}
	for i, it := range in.Terms {
		changed, err := s.importPatch(ctx, tx, p, terms[i], it)
		if err != nil {
			return fmt.Errorf("%s: %w", it.Code, err)
		}
		if changed && out.Items[i].Action != "create" {
			out.Items[i].Action = "update"
		}
	}
	seen := map[int64]bool{}
	for _, rel := range in.Relations {
		id, action, err := s.importRelation(ctx, tx, p, rel)
		if err != nil {
			return fmt.Errorf("%s: %w", *rel.Name, err)
		}
		if seen[id] {
			return domain.Invalid("清單內關係重複：%s", *rel.Name)
		}
		seen[id] = true
		out.Items = append(out.Items, ModelImportItem{Code: *rel.Name, Kind: "entity_relation", ID: id, Action: action})
	}
	sp, err := tx.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = sp.Rollback(ctx) }()
	for _, t := range terms {
		rev, err := loadRevision(ctx, sp, t.ID)
		if err != nil {
			return err
		}
		if rev != nil {
			if err := s.applyPatch(ctx, sp, p, t, rev.Patch); err != nil {
				return err
			}
		}
	}
	for _, t := range terms {
		if err := s.requireValid(ctx, sp, t.ID); err != nil {
			return fmt.Errorf("%s: %w", t.Code, err)
		}
	}
	return nil
}

// ImportModel 原子套用清單。試跑也會走全部資料庫與元模型校驗，並移除即將回滾的臨時 id。
func (s *Service) ImportModel(ctx context.Context, tx pgx.Tx, p domain.Principal, in ModelImport, dry bool) (*ModelImportOut, error) {
	out := &ModelImportOut{DryRun: dry, Items: []ModelImportItem{}}
	batch, err := tx.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = batch.Rollback(ctx) }()
	if err = s.applyModel(ctx, batch, p, in, out); err != nil {
		var de *domain.Error
		if !errors.As(store.MapError(err), &de) {
			return nil, err
		}
		out.Errors = 1
		out.Detail = err.Error()
		out.Items = []ModelImportItem{}
		return out, nil
	}
	for i, it := range out.Items {
		switch it.Action {
		case "create":
			out.Created++
		case "update":
			out.Updated++
		default:
			out.Unchanged++
		}
		if dry && it.Action == "create" {
			out.Items[i].ID = 0
		}
	}
	if dry {
		return out, nil
	}
	out.Applied = true
	return out, batch.Commit(ctx)
}
