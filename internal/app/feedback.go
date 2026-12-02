package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/cjw331819353-ux/SemNexus/internal/store"
)

// SuggestionIn 提交別名建議。
type SuggestionIn struct {
	Alias     string  `json:"alias"`
	TermID    int64   `json:"term_id"`
	Domain    *string `json:"domain"`
	AliasType string  `json:"alias_type"`
	Reason    *string `json:"reason"`
	Source    string  `json:"source"`
}

// SuggestionOut 別名建議。
type SuggestionOut struct {
	ID        int64   `json:"id"`
	Alias     string  `json:"alias"`
	TermID    int64   `json:"term_id"`
	TermName  string  `json:"term_name"`
	Domain    *string `json:"domain"`
	AliasType string  `json:"alias_type"`
	Reason    *string `json:"reason"`
	Source    string  `json:"source"`
	Status    string  `json:"status"`
	CreatedBy *string `json:"created_by"`
}

// FeedbackIn 對一次查詢結果的確認 / 糾正。
type FeedbackIn struct {
	QueryID       uuid.UUID
	EntityIndex   *int
	Accepted      bool
	CorrectTermID *int64
	Comment       *string
}

// FeedbackOut 反饋記錄；糾正時可能附帶自動生成的建議 id。
type FeedbackOut struct {
	ID           int64  `json:"id"`
	SuggestionID *int64 `json:"suggestion_id"`
}

const suggestionSelect = `SELECT s.id, s.alias_text, s.term_id, d.code, s.alias_type, s.reason, s.source, s.status, s.created_by, t.name
	FROM alias_suggestion s JOIN term t ON t.id=s.term_id LEFT JOIN business_domain d ON d.id = s.scope_domain_id`

// scanSuggestion 讀取一行建議。
func scanSuggestion(row pgx.Row) (*SuggestionOut, error) {
	x := &SuggestionOut{}
	err := row.Scan(&x.ID, &x.Alias, &x.TermID, &x.Domain, &x.AliasType, &x.Reason, &x.Source, &x.Status, &x.CreatedBy, &x.TermName)
	return x, err
}

// CreateSuggestion 提交建議：術語 / 業務域必須存在；同一術語同一別名只能有一條待審建議。
func (s *Service) CreateSuggestion(ctx context.Context, tx pgx.Tx, actor domain.Principal, in SuggestionIn) (*SuggestionOut, error) {
	if _, err := s.GetTerm(ctx, tx, in.TermID); err != nil {
		return nil, err
	}
	var scope *int64
	if in.Domain != nil && *in.Domain != "" {
		d, err := s.GetDomain(ctx, tx, *in.Domain)
		if err != nil {
			return nil, err
		}
		scope = &d.ID
	}
	var dup int64
	err := tx.QueryRow(ctx,
		`SELECT id FROM alias_suggestion WHERE alias_text = $1 AND term_id = $2 AND status = 'pending' LIMIT 1`,
		in.Alias, in.TermID).Scan(&dup)
	if err == nil {
		return nil, domain.Conflict("已有相同的待審建議：#%d", dup)
	}
	if !store.IsNoRows(err) {
		return nil, err
	}
	var id int64
	if err := tx.QueryRow(ctx,
		`INSERT INTO alias_suggestion (alias_text, term_id, scope_domain_id, alias_type, reason, source, created_by)
		 VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`,
		in.Alias, in.TermID, scope, in.AliasType, in.Reason, in.Source, actor.Name).Scan(&id); err != nil {
		return nil, err
	}
	return scanSuggestion(tx.QueryRow(ctx, suggestionSelect+` WHERE s.id = $1`, id))
}

// ListSuggestions 按狀態列出建議（id 倒序）；status 為空表示全部。
func (s *Service) ListSuggestions(ctx context.Context, tx pgx.Tx, status string, offset, limit int) ([]*SuggestionOut, error) {
	q, args := suggestionSelect, []any{}
	if status != "" {
		q, args = q+` WHERE s.status = $1`, append(args, status)
	}
	args = append(args, offset, limit)
	rows, err := tx.Query(ctx, fmt.Sprintf(`%s ORDER BY s.id DESC OFFSET $%d LIMIT $%d`, q, len(args)-1, len(args)), args...)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (*SuggestionOut, error) { return scanSuggestion(r) })
	if out == nil {
		out = []*SuggestionOut{}
	}
	return out, err
}

// ReviewSuggestion 採納或駁回待審建議；採納時按建議內容添加別名（術語已發布則直接生效）。
func (s *Service) ReviewSuggestion(ctx context.Context, tx pgx.Tx, actor domain.Principal, id int64, accept bool) (*SuggestionOut, error) {
	if err := actor.Require("reviewer"); err != nil {
		return nil, err
	}
	x, err := scanSuggestion(tx.QueryRow(ctx, suggestionSelect+` WHERE s.id = $1`, id))
	if store.IsNoRows(err) {
		return nil, domain.NotFound("建議不存在：%d", id)
	}
	if err != nil {
		return nil, err
	}
	if x.Status != "pending" {
		return nil, domain.Conflict("建議已處理：%s", x.Status)
	}
	if accept {
		t, err := s.GetTerm(ctx, tx, x.TermID)
		if err != nil {
			return nil, err
		}
		force := "draft"
		if t.Status == "published" {
			force = "published"
		}
		in := AliasIn{Text: x.Alias, AliasType: x.AliasType, ScopeDomain: x.Domain}
		if _, err := s.AddAlias(ctx, tx, actor, t, in, "suggest:"+x.Source, force); err != nil {
			return nil, err
		}
	}
	action := "reject"
	x.Status = "rejected"
	if accept {
		x.Status, action = "accepted", "accept"
	}
	if _, err := tx.Exec(ctx,
		`UPDATE alias_suggestion SET status = $2, reviewed_by = $3, reviewed_at = now() WHERE id = $1`,
		x.ID, x.Status, actor.Name); err != nil {
		return nil, err
	}
	return x, audit(ctx, tx, actor, action, "alias_suggestion", &x.ID, nil)
}

// queryLog 是反饋需要的查詢日誌字段。
type queryLog struct {
	Kind     string
	Request  map[string]any
	Response struct {
		Entities []struct {
			Text string `json:"text"`
		} `json:"entities"`
	}
}

// SubmitFeedback 記錄反饋；糾正 normalize 結果時自動生成「原話 → 正確術語」的待審建議。
func (s *Service) SubmitFeedback(ctx context.Context, tx pgx.Tx, actor domain.Principal, in FeedbackIn) (*FeedbackOut, error) {
	var q queryLog
	var respRaw []byte
	err := tx.QueryRow(ctx, `SELECT kind, request, response FROM query_log WHERE id = $1`, in.QueryID).
		Scan(&q.Kind, &q.Request, &respRaw)
	if store.IsNoRows(err) {
		return nil, domain.NotFound("query_id 不存在：%s", in.QueryID)
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal(respRaw, &q.Response) // 響應結構不符時視為沒有實體
	out := &FeedbackOut{}
	if err := tx.QueryRow(ctx,
		`INSERT INTO feedback (query_id, entity_index, accepted, correct_term_id, comment, principal)
		 VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`,
		in.QueryID, in.EntityIndex, in.Accepted, in.CorrectTermID, in.Comment, actor.Name).Scan(&out.ID); err != nil {
		return nil, err
	}
	if in.Accepted || in.CorrectTermID == nil || q.Kind != "normalize" || in.EntityIndex == nil {
		return out, nil
	}
	idx := *in.EntityIndex
	if idx < 0 || idx >= len(q.Response.Entities) {
		return out, nil
	}
	var scope *string
	if d, ok := q.Request["domain"].(string); ok && d != "" {
		scope = &d
	}
	reason := fmt.Sprintf("feedback on %s", in.QueryID)
	sug, err := s.withSavepoint(ctx, tx, func(sp pgx.Tx) (*SuggestionOut, error) {
		return s.CreateSuggestion(ctx, sp, actor, SuggestionIn{
			Alias: q.Response.Entities[idx].Text, TermID: *in.CorrectTermID, Domain: scope,
			AliasType: "slang", Reason: &reason, Source: "feedback",
		})
	})
	var de *domain.Error
	if errors.As(err, &de) && de.Status == 409 {
		return out, nil // 已有相同的待審建議
	}
	if err != nil {
		return nil, err
	}
	out.SuggestionID = &sug.ID
	return out, nil
}

// withSavepoint 在子事務中執行 fn，失敗時只回滾子事務。
func (s *Service) withSavepoint(ctx context.Context, tx pgx.Tx, fn func(pgx.Tx) (*SuggestionOut, error)) (*SuggestionOut, error) {
	sp, err := tx.Begin(ctx)
	if err != nil {
		return nil, err
	}
	out, err := fn(sp)
	if err != nil {
		_ = sp.Rollback(ctx)
		return nil, err
	}
	return out, sp.Commit(ctx)
}
