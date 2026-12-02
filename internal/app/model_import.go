package app

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/cjw331819353-ux/SemNexus/internal/store"
)

// ModelImport 是同域聲明式元模型。先登記所有術語，再解析定義，因此可引用清單稍後宣告的對象。
type ModelImport struct {
	Bindings      []ManifestBinding
	Parents       map[string]string // Generated child code to primary term code, assigned after all identities exist.
	Reuse         map[string]bool   // Reference-only declarations from the interactive planner.
	Proofs        []relationProof
	Version       int64
	ChangeSet     string
	TermRelations []ManifestTermRelation
	Domain        string
	Terms         []TermCreate
	Relations     []EntityRelationIn
}

// ManifestTermRelation 以可攜式引用指定語義關係的起點與終點。
type ManifestTermRelation struct {
	From any
	TermRelationIn
}

// importTermRelation 以起點、終點、種類對照既有關係，拒絕範圍不同的重複宣告。
func (s *Service) importTermRelation(ctx context.Context, tx pgx.Tx, p domain.Principal, domainCode string, rel ManifestTermRelation) error {
	r, err := s.resolverFor(ctx, tx, domainCode)
	if err != nil {
		return err
	}
	from, err := r.resolve(rel.From, "from")
	if err != nil {
		return err
	}
	to, err := r.resolve(rel.To, "to")
	if err != nil {
		return err
	}
	if err = r.err(); err != nil {
		return err
	}
	var props map[string]any
	err = tx.QueryRow(ctx, "SELECT props FROM term_relation WHERE from_term_id=$1 AND to_term_id=$2 AND rel_type=$3", from.ID, to.ID, rel.RelType).Scan(&props)
	if store.IsNoRows(err) {
		_, err = s.AddTermRelation(ctx, tx, p, from.ID, rel.TermRelationIn)
		return err
	}
	if err != nil {
		return err
	}
	if rel.Props == nil {
		rel.Props = map[string]any{}
	}
	if canonical(props) != canonical(rel.Props) {
		return domain.Conflict("語義關係 %s 的範圍與現況不一致", rel.RelType)
	}
	return nil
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
	Expanded  map[string]any    `json:"expanded,omitempty"`
	Questions []InferQuestion   `json:"questions,omitempty"`
	Warnings  []Issue           `json:"warnings,omitempty"`
	ChangeSet *ChangeSet        `json:"change_set,omitempty"`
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
	patch := TermPatch{Aliases: in.Aliases, Governance: in.Governance, GovernanceKeys: in.GovernanceKeys, SetName: true, Name: &in.Name, SetDefinition: in.Definition != nil, Definition: in.Definition,
		SetSpec: in.Spec != nil, Spec: in.Spec}
	merged := patch
	before, err := s.TermWithSpec(ctx, tx, t.ID)
	if err != nil {
		return false, err
	}
	priorAliases, err := s.ListAliases(ctx, tx, t.ID)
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
		if preview.Aliases != nil {
			priorAliases = preview.Aliases
		}
	}
	var changed bool
	err = s.trialApply(ctx, tx, p, t, merged, func(sp pgx.Tx) error {
		after, err := s.TermWithSpec(ctx, sp, t.ID)
		if err != nil {
			return err
		}
		changes, err := domain.DiffJSON(before, after, "revision")
		changed = len(changes) > 0
		if err == nil && len(in.Aliases) > 0 {
			aliases, e := s.ListAliases(ctx, sp, t.ID)
			if e != nil {
				return e
			}
			changed = changed || canonical(aliasContents(priorAliases)) != canonical(aliasContents(aliases))
		}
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
	if err == nil {
		rev, e := loadRevision(ctx, tx, from.ID)
		if e != nil {
			return 0, "", e
		}
		if rev != nil && rev.Patch.Relations != nil {
			rows = nil
			for _, row := range *rev.Patch.Relations {
				if row.To == to.ID && row.Name == *in.Name {
					rows = append(rows, row)
				}
			}
		}
	}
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
	roles := row.RelationRoles
	roles.merge(in)
	if canonical(roles) == canonical(row.RelationRoles) && row.Cardinality == *in.Cardinality && eqStr(row.Description, in.Description) && canonical(row.JoinKeys) == canonical(keys) {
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
		if parent := in.Parents[it.Code]; parent != "" && out.Items[i].Action == "create" {
			if _, err := tx.Exec(ctx, "UPDATE term SET origin='generated',generated_by=(SELECT id FROM term WHERE domain_id=$2 AND code=$3) WHERE id=$1", terms[i].ID, d.ID, parent); err != nil {
				return err
			}
		}
		if in.Reuse[it.Code] {
			continue
		}
		// Preserve review ownership before merging a generated change with a published term.
		if in.Reuse != nil && terms[i].Status == "published" {
			var unrelated bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM term_revision r WHERE r.term_id=$1 AND NOT EXISTS(SELECT FROM change_set_item i JOIN change_set g ON g.id=i.change_set_id WHERE i.term_id=r.term_id AND i.pending AND g.code=$2))`, terms[i].ID, in.ChangeSet).Scan(&unrelated); err != nil {
				return err
			}
			if unrelated {
				return domain.Conflict("%s 已有待審修訂，請先完成該修訂或使用其變更集", it.Code)
			}
		}
		changed, err := s.importPatch(ctx, tx, p, terms[i], it)
		if err != nil {
			return fmt.Errorf("%s: %w", it.Code, err)
		}
		if changed && out.Items[i].Action != "create" {
			out.Items[i].Action = "update"
		}
	}
	for _, binding := range in.Bindings {
		if _, _, err := s.applyManifestItem(ctx, tx, binding); err != nil {
			return fmt.Errorf("%s.%s: %w", binding.Dataset, binding.Field, err)
		}
	}
	for _, rel := range in.TermRelations {
		if err := s.importTermRelation(ctx, tx, p, in.Domain, rel); err != nil {
			return err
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
		for _, proof := range in.Proofs {
			if proof.From == rel.From && proof.To == rel.To && proof.Name == *rel.Name && action == "create" {
				if err := s.saveModelProof(ctx, tx, p, id, proof.Suggestion); err != nil {
					return err
				}
			}
		}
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
	for i, t := range terms {
		if in.Reuse[t.Code] {
			continue
		}
		result, err := s.ValidateTerm(ctx, sp, t.ID)
		if err != nil {
			return err
		}
		if in.Reuse != nil {
			for _, warning := range result.Warnings {
				out.Warnings = append(out.Warnings, Issue{Path: t.Code + "." + warning.Path, Message: warning.Message})
			}
		}
		var blocking []Issue
		input := in.Terms[i]
		for _, issue := range result.Issues {
			// M5 清單缺少新引入的策略時，允許保留為待補草稿。提交和批次審批仍使用完整校驗。
			legacyPeriod := issue.Path == "spec.time_attr" && input.Spec["kind"] == "derived" && input.Spec["time_period"] != nil && input.Spec["time_attr"] == nil
			legacyDivision := issue.Path == "spec.zero_division" && input.Spec["kind"] == "composite" && input.Spec["zero_division"] == nil
			if in.Version == 1 && input.TermType == "metric" && (legacyPeriod || legacyDivision) {
				out.Warnings = append(out.Warnings, Issue{Path: t.Code + "." + issue.Path, Message: issue.Message})
			} else {
				blocking = append(blocking, issue)
			}
		}
		if len(blocking) > 0 {
			return fmt.Errorf("%s: %w", t.Code, validationError(blocking))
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
	for _, it := range out.Items {
		switch it.Action {
		case "create":
			out.Created++
		case "update":
			out.Updated++
		default:
			out.Unchanged++
		}
	}
	if in.ChangeSet != "" {
		members := []ChangeItem{}
		for _, item := range out.Items {
			if item.Kind == "entity_relation" {
				continue
			}
			term, err := s.GetTerm(ctx, batch, item.ID)
			if err != nil {
				return nil, err
			}
			rev, err := loadRevision(ctx, batch, item.ID)
			if err != nil {
				return nil, err
			}
			if in.Reuse != nil && term.Status == "published" && item.Action == "unchanged" {
				// A reused source entity may still carry a newly accepted relation revision.
				if !slices.ContainsFunc(in.Relations, func(r EntityRelationIn) bool { return r.From == term.Code }) {
					continue
				}
			}
			if term.Status == "draft" || rev != nil {
				members = append(members, ChangeItem{Term: item.ID, Name: term.Name})
			}
		}
		if len(members) > 0 {
			summary := fmt.Sprintf("匯入 %s 元模型 · %s 等 %d 項", in.Domain, members[0].Name, len(members))
			out.ChangeSet, err = s.PutChange(ctx, batch, p, in.ChangeSet, summary, members)
			if err != nil {
				return nil, err
			}
		}
	}
	if dry {
		for i, it := range out.Items {
			if it.Action == "create" {
				out.Items[i].ID = 0
			}
		}
		if out.ChangeSet != nil {
			out.ChangeSet.ID = 0
			out.ChangeSet.Items = nil
		}
		return out, nil
	}
	out.Applied = true
	return out, batch.Commit(ctx)
}
