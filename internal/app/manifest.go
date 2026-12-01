package app

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/cjw331819353-ux/SemNexus/internal/store"
)

// 映射清單：以聲明式 YAML / JSON 批量加載「術語 → 表字段 / API 字段」的映射。
// 冪等（字段綁定按 術語+字段+role、值映射按 術語+字段 匹配）、原子（任一條出錯整批不落庫）、支持 dry_run。

// ManifestBinding 清單中的一條映射：給 Role 是字段綁定，給 Values 是值映射，二選一（由 API 層校驗）。
type ManifestBinding struct {
	Term       string
	Source     *string
	Dataset    string
	Field      string
	Role       *string
	Expression *string
	Filter     *string
	Priority   int
	IsPrimary  bool
	Operator   string
	Values     []any
	Display    *string
}

// datasetRef 返回 source:dataset（沒有 source 時為 dataset）。
func (m ManifestBinding) datasetRef() string {
	if m.Source != nil && *m.Source != "" {
		return *m.Source + ":" + m.Dataset
	}
	return m.Dataset
}

// ManifestItemResult 一條映射的處理結果。
type ManifestItemResult struct {
	Index  int     `json:"index"`
	Term   string  `json:"term"`
	Target string  `json:"target"`
	Kind   string  `json:"kind"`
	Action string  `json:"action"` // create | update | unchanged | error
	Error  *string `json:"error"`
}

// ManifestImportOut 導入結果。
type ManifestImportOut struct {
	Applied   bool                 `json:"applied"`
	DryRun    bool                 `json:"dry_run"`
	Created   int                  `json:"created"`
	Updated   int                  `json:"updated"`
	Unchanged int                  `json:"unchanged"`
	Errors    int                  `json:"errors"`
	Items     []ManifestItemResult `json:"items"`
}

// resolveTermRef 按 id 或 domain/code 查術語。
func (s *Service) resolveTermRef(ctx context.Context, tx pgx.Tx, ref string) (int64, error) {
	if id, err := strconv.ParseInt(ref, 10, 64); err == nil && !strings.HasPrefix(ref, "+") && !strings.HasPrefix(ref, "-") {
		t, err := s.GetTerm(ctx, tx, id)
		if err != nil {
			return 0, domain.NotFound("術語不存在：%s", ref)
		}
		return t.ID, nil
	}
	dom, code, _ := strings.Cut(ref, "/")
	if code == "" {
		return 0, domain.Invalid("術語引用格式應為 domain/code：%s", ref)
	}
	d, err := s.GetDomain(ctx, tx, dom)
	if err != nil {
		return 0, err
	}
	var id int64
	err = tx.QueryRow(ctx, `SELECT id FROM term WHERE domain_id = $1 AND code = $2`, d.ID, code).Scan(&id)
	if store.IsNoRows(err) {
		return 0, domain.NotFound("術語不存在：%s", ref)
	}
	return id, err
}

// applyManifestItem 處理一條映射，返回（動作, 術語 id）。
func (s *Service) applyManifestItem(ctx context.Context, tx pgx.Tx, it ManifestBinding) (string, int64, error) {
	termID, err := s.resolveTermRef(ctx, tx, it.Term)
	if err != nil {
		return "", 0, err
	}
	f, err := resolveField(ctx, tx, it.datasetRef(), it.Field)
	if err != nil {
		return "", 0, err
	}
	if err := checkBindingTarget(f, it.Role); err != nil {
		return "", 0, err
	}
	if it.Role != nil {
		var id int64
		var expr, filter *string
		var primary bool
		var priority int
		err := tx.QueryRow(ctx, `SELECT id, expression, filter_expr, is_primary,priority FROM field_binding
			WHERE term_id = $1 AND field_id = $2 AND role = $3 ORDER BY id LIMIT 1`, termID, f.id, *it.Role).Scan(&id, &expr, &filter, &primary, &priority)
		if store.IsNoRows(err) {
			_, err = tx.Exec(ctx, `INSERT INTO field_binding (term_id, field_id, role, expression, filter_expr, is_primary,priority)
				VALUES ($1, $2, $3, $4, $5, $6,$7)`, termID, f.id, *it.Role, it.Expression, it.Filter, it.IsPrimary, it.Priority)
			return "create", termID, err
		}
		if err != nil {
			return "", 0, err
		}
		if eqStr(expr, it.Expression) && eqStr(filter, it.Filter) && primary == it.IsPrimary && priority == it.Priority {
			return "unchanged", termID, nil
		}
		_, err = tx.Exec(ctx, `UPDATE field_binding SET expression = $2, filter_expr = $3, is_primary = $4,priority=$5,verification_state='field_mapped', verified_at=NULL,evidence_id=NULL,updated_at = now()
			WHERE id = $1`, id, it.Expression, it.Filter, it.IsPrimary, it.Priority)
		return "update", termID, err
	}
	var id int64
	var operator string
	var values any
	var display *string
	err = tx.QueryRow(ctx, `SELECT id, operator, match_values, display FROM value_mapping
		WHERE term_id = $1 AND field_id = $2 ORDER BY id LIMIT 1`, termID, f.id).Scan(&id, &operator, &values, &display)
	if store.IsNoRows(err) {
		_, err = tx.Exec(ctx, `INSERT INTO value_mapping (term_id, field_id, operator, match_values, display)
			VALUES ($1, $2, $3, $4, $5)`, termID, f.id, it.Operator, it.Values, it.Display)
		return "create", termID, err
	}
	if err != nil {
		return "", 0, err
	}
	if operator == it.Operator && canonical(values) == canonical(it.Values) && eqStr(display, it.Display) {
		return "unchanged", termID, nil
	}
	_, err = tx.Exec(ctx, `UPDATE value_mapping SET operator = $2, match_values = $3, display = $4, updated_at = now()
		WHERE id = $1`, id, it.Operator, it.Values, it.Display)
	return "update", termID, err
}

// ImportManifest 導入映射清單。每條在獨立的保存點中處理，單條出錯不影響後續條目的校驗；
// 有錯誤或 dry_run 時整批回滾。
func (s *Service) ImportManifest(ctx context.Context, tx pgx.Tx, actor domain.Principal, items []ManifestBinding, dryRun bool) (*ManifestImportOut, error) {
	out := &ManifestImportOut{DryRun: dryRun, Items: make([]ManifestItemResult, 0, len(items))}
	batch, err := tx.Begin(ctx)
	if err != nil {
		return nil, err
	}
	touched := map[int64]bool{}
	for i, it := range items {
		res := ManifestItemResult{Index: i, Term: it.Term, Target: it.datasetRef() + "." + it.Field, Kind: "value_mapping"}
		if it.Role != nil {
			res.Kind = "field_binding"
		}
		sp, err := batch.Begin(ctx)
		if err != nil {
			return nil, err
		}
		action, termID, err := s.applyManifestItem(ctx, sp, it)
		var de *domain.Error
		switch {
		case err == nil:
			if err := sp.Commit(ctx); err != nil {
				return nil, err
			}
			res.Action = action
			if action != "unchanged" {
				touched[termID] = true
			}
		case errors.As(store.MapError(err), &de):
			_ = sp.Rollback(ctx)
			res.Action, res.Error = "error", &de.Detail
		default:
			_ = sp.Rollback(ctx)
			_ = batch.Rollback(ctx)
			return nil, err
		}
		switch res.Action {
		case "create":
			out.Created++
		case "update":
			out.Updated++
		case "unchanged":
			out.Unchanged++
		default:
			out.Errors++
		}
		out.Items = append(out.Items, res)
	}
	out.Applied = !dryRun && out.Errors == 0
	if !out.Applied {
		return out, batch.Rollback(ctx)
	}
	changed := make([]int64, 0, len(touched))
	for id := range touched {
		changed = append(changed, id)
	}
	slices.Sort(changed)
	for _, id := range changed {
		if err := enqueueTerm(ctx, batch, id); err != nil {
			return nil, err
		}
	}
	if err := audit(ctx, batch, actor, "import_manifest", "binding", nil,
		map[string]any{"items": len(items), "changed_terms": changed}); err != nil {
		return nil, err
	}
	return out, batch.Commit(ctx)
}
