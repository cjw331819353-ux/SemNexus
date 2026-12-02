package app

import (
	"context"
	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/cjw331819353-ux/SemNexus/internal/store"
	"github.com/jackc/pgx/v5"
	"slices"
	"time"
)

// ChangeItem 保存操作種類與提交當下的內容摘要。
type ChangeItem struct {
	Parent *int64  `json:"parent_term_id,omitempty"`
	Term   int64   `json:"term_id"`
	Kind   string  `json:"change_kind"`
	Hash   *string `json:"expected_hash"`
	Name   string  `json:"name,omitempty"`
}

// ChangeSet 是以單次交易核准的有序工作項目。
type ChangeSet struct {
	ID      int64        `json:"id"`
	Code    string       `json:"code"`
	Summary string       `json:"summary"`
	State   string       `json:"state"`
	Hash    *string      `json:"manifest_hash"`
	Items   []ChangeItem `json:"items"`
}

// ChangeSummary 是供批次選單使用的識別資料，不會載入或鎖定成員。
type ChangeSummary struct {
	Code    string `json:"code"`
	Summary string `json:"summary"`
	State   string `json:"state"`
}

// ListChanges 依建立順序分頁並以字面子字串比對摘要及編碼。
func (s *Service) ListChanges(ctx context.Context, tx pgx.Tx, search, state string, limit, offset int) ([]ChangeSummary, error) {
	rows, err := tx.Query(ctx, `SELECT code,summary,state FROM change_set
		WHERE ($2 = '' OR state = $2) AND (strpos(lower(code),lower($1))>0 OR strpos(lower(summary),lower($1))>0)
		ORDER BY id DESC LIMIT $3 OFFSET $4`, search, state, limit, offset)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[ChangeSummary])
}

// Review 是含審核摘要的不可變歷史。
type Review struct {
	ID       int64     `json:"id"`
	Action   string    `json:"action"`
	Comment  *string   `json:"comment"`
	Hash     *string   `json:"content_hash"`
	Reviewer string    `json:"reviewer"`
	At       time.Time `json:"created_at"`
}

// writeReview 在工作流交易內記錄被審核的確切版本、作者與意見。
func writeReview(ctx context.Context, tx pgx.Tx, kind string, id int64, action string, comment, hash *string, actor string) error {
	_, err := tx.Exec(ctx, "INSERT INTO review_record(subject_kind,subject_id,action,comment,content_hash,reviewer) VALUES($1,$2,$3,$4,$5,$6)", kind, id, action, comment, hash, actor)
	return err
}

// Reviews 依對象讀取最新在前的完整審核歷史。
func (s *Service) Reviews(ctx context.Context, tx pgx.Tx, kind string, id int64) ([]Review, error) {
	rows, err := tx.Query(ctx, "SELECT id,action,comment,content_hash,reviewer,created_at FROM review_record WHERE subject_kind=$1 AND subject_id=$2 ORDER BY id DESC", kind, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Review])
}

// loadChange 鎖定批次後讀取其固定順序的成員，避免同一批次兩人同時審核。
func loadChange(ctx context.Context, tx pgx.Tx, code string) (*ChangeSet, error) {
	g := &ChangeSet{}
	err := tx.QueryRow(ctx, "SELECT id,code,summary,state,manifest_hash FROM change_set WHERE code=$1 FOR UPDATE", code).Scan(&g.ID, &g.Code, &g.Summary, &g.State, &g.Hash)
	if store.IsNoRows(err) {
		return nil, domain.NotFound("變更集不存在：%s", code)
	}
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT i.parent_term_id,i.term_id,i.change_kind,i.expected_hash,t.name FROM change_set_item i
		JOIN term t ON t.id=i.term_id WHERE i.change_set_id=$1 ORDER BY i.term_id`, g.ID)
	if err != nil {
		return nil, err
	}
	g.Items, err = pgx.CollectRows(rows, pgx.RowToStructByPos[ChangeItem])
	return g, err
}

// PutChange 建立或補充未提交的變更集；指定相同項目可重試，其他批次已鎖定的成員回報衝突。
func (s *Service) PutChange(ctx context.Context, tx pgx.Tx, p domain.Principal, code, summary string, items []ChangeItem) (*ChangeSet, error) {
	if !domain.CodePattern.MatchString(code) || summary == "" {
		return nil, domain.Invalid("需要變更集編碼與摘要")
	}
	if _, err := tx.Exec(ctx, "INSERT INTO change_set(code,summary,created_by) VALUES($1,$2,$3) ON CONFLICT(code) DO NOTHING", code, summary, p.Name); err != nil {
		return nil, err
	}
	g, err := loadChange(ctx, tx, code)
	if err != nil {
		return nil, err
	}
	if g.State != "open" {
		return nil, domain.Conflict("變更集目前為 %s", g.State)
	}
	// A generated child and its owning term always share the review, including later
	// edits to a released child. Stage a parent revision to freeze that review together.
	parents := map[int64]bool{}
	for _, item := range items {
		var parent *int64
		if err := tx.QueryRow(ctx, "SELECT generated_by FROM term WHERE id=$1 AND visibility='internal'", item.Term).Scan(&parent); err != nil && !store.IsNoRows(err) {
			return nil, err
		}
		if parent != nil {
			parents[*parent] = true
		}
	}
	var parentIDs []int64
	for id := range parents {
		parentIDs = append(parentIDs, id)
	}
	slices.Sort(parentIDs)
	for _, id := range parentIDs {
		owner, err := lockTerm(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		if owner.Status == "published" {
			rev, err := loadRevision(ctx, tx, id)
			if err != nil {
				return nil, err
			}
			if rev == nil {
				if _, err = s.reviseTerm(ctx, tx, p, owner, TermPatch{}, nil); err != nil {
					return nil, err
				}
			}
		}
		if !slices.ContainsFunc(items, func(v ChangeItem) bool { return v.Term == id }) {
			items = append(items, ChangeItem{Term: id})
		}
	}
	for _, item := range items {
		t, err := lockTerm(ctx, tx, item.Term)
		if err != nil {
			return nil, err
		}
		rev, err := loadRevision(ctx, tx, item.Term)
		if err != nil {
			return nil, err
		}
		if item.Kind == "" {
			item.Kind = "create"
			if t.Status == "published" {
				item.Kind = "update"
			}
		}
		if !(item.Kind == "create" && t.Status == "draft" || item.Kind == "update" && t.Status == "published" && rev != nil && rev.Status == "draft" || item.Kind == "deprecate" && t.Status == "published" && rev == nil) {
			return nil, domain.Conflict("成員 %s 的狀態不適用 %s", t.Code, item.Kind)
		}
		var parent *int64
		if t.Visibility == "internal" {
			parent = t.GeneratedBy
		}
		_, err = tx.Exec(ctx, "INSERT INTO change_set_item(change_set_id,term_id,change_kind,parent_term_id) VALUES($1,$2,$3,$4) ON CONFLICT(change_set_id,term_id) DO UPDATE SET change_kind=EXCLUDED.change_kind,parent_term_id=EXCLUDED.parent_term_id", g.ID, item.Term, item.Kind, parent)
		if isUniqueViolation(err) {
			return nil, domain.Conflict("術語已在其他變更集中")
		}
		if err != nil {
			return nil, err
		}
	}
	return loadChange(ctx, tx, code)
}

// stageChange 將所有修訂套用到同一保存點；正式審批前可在完整的預期模型上校驗。
func (s *Service) stageChange(ctx context.Context, tx pgx.Tx, p domain.Principal, g *ChangeSet) error {
	for _, i := range g.Items {
		t, err := lockTerm(ctx, tx, i.Term)
		if err != nil {
			return err
		}
		if i.Kind == "update" {
			rev, err := loadRevision(ctx, tx, i.Term)
			if err != nil {
				return err
			}
			if rev == nil {
				return domain.Conflict("缺少修訂 %s", t.Code)
			}
			if err = s.applyPatch(ctx, tx, p, t, rev.Patch); err != nil {
				return err
			}
		}
	}
	return nil
}

// changeHashes 收集成員的完整快照及待審別名，涵蓋物理綁定與來源實體關係的同步修改。
func (s *Service) changeHashes(ctx context.Context, tx pgx.Tx, g *ChangeSet) (map[int64]string, error) {
	out := map[int64]string{}
	for _, i := range g.Items {
		snap, err := s.snapshot(ctx, tx, i.Term)
		if err != nil {
			return nil, err
		}
		aliases, err := s.ListAliases(ctx, tx, i.Term)
		if err != nil {
			return nil, err
		}
		snap["pending_aliases"] = aliasContents(aliases)
		snap["change_kind"] = i.Kind
		h, err := domain.CanonicalHash(snap)
		if err != nil {
			return nil, err
		}
		out[i.Term] = h
	}
	return out, nil
}

// changeOrder 從資料庫依賴建立拓撲順序，外部依賴須已發布，組內循環直接回報。
func changeOrder(ctx context.Context, tx pgx.Tx, g *ChangeSet) ([]int64, error) {
	members := map[int64]string{}
	for _, i := range g.Items {
		members[i.Term] = i.Kind
	}
	wait := map[int64][]int64{}
	for _, i := range g.Items {
		rows, err := tx.Query(ctx, "SELECT DISTINCT depends_on,t.status FROM term_dependency d JOIN term t ON t.id=d.depends_on WHERE d.term_id=$1", i.Term)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var dep int64
			var status string
			if err := rows.Scan(&dep, &status); err != nil {
				rows.Close()
				return nil, err
			}
			if k, ok := members[dep]; ok {
				if k == "deprecate" && i.Kind != "deprecate" {
					rows.Close()
					return nil, domain.Conflict("依賴將廢棄")
				}
				if i.Kind == "deprecate" {
					wait[dep] = append(wait[dep], i.Term)
				} else {
					wait[i.Term] = append(wait[i.Term], dep)
				}
			} else if status != "published" && i.Kind != "deprecate" {
				rows.Close()
				return nil, domain.Conflict("仍有未發布的外部依賴")
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	done := map[int64]bool{}
	var order []int64
	for len(order) < len(g.Items) {
		old := len(order)
		for _, i := range g.Items {
			if done[i.Term] || slices.ContainsFunc(wait[i.Term], func(id int64) bool { return !done[id] }) {
				continue
			}
			order = append(order, i.Term)
			done[i.Term] = true
		}
		if old == len(order) {
			return nil, domain.Invalid("變更集包含依賴循環")
		}
	}
	return order, nil
}

// reopenChange 撤銷原批次的送審摘要與成員摘要，並保留失效當下的審核紀錄。呼叫前須鎖定批次。
func reopenChange(ctx context.Context, tx pgx.Tx, actor string, g *ChangeSet) error {
	if _, err := tx.Exec(ctx, "UPDATE change_set SET state='open',manifest_hash=NULL,submitted_at=NULL WHERE id=$1", g.ID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "UPDATE change_set_item SET expected_hash=NULL WHERE change_set_id=$1", g.ID); err != nil {
		return err
	}
	return writeReview(ctx, tx, "change_set", g.ID, "invalidate", nil, g.Hash, actor)
}

// ChangeAction 以保存點比較提交與現況的摘要，再整批驗證、按依賴順序套用並凍結正式版本。
func (s *Service) ChangeAction(ctx context.Context, tx pgx.Tx, p domain.Principal, code, action string, comment *string) (*ChangeSet, error) {
	g, err := loadChange(ctx, tx, code)
	if err != nil {
		return nil, err
	}
	if action == "inspect" && g.State != "in_review" {
		return g, nil
	}
	if action == "reject" || action == "withdraw" {
		if (action == "reject" && g.State != "in_review") || (action == "withdraw" && g.State != "in_review" && g.State != "open") {
			return nil, domain.Conflict("變更集狀態不容許此操作")
		}
		state := map[string]string{"reject": "rejected", "withdraw": "withdrawn"}[action]
		if _, err = tx.Exec(ctx, "UPDATE change_set SET state=$2,decided_at=now() WHERE id=$1", g.ID, state); err != nil {
			return nil, err
		}
		if _, err = tx.Exec(ctx, "UPDATE change_set_item SET pending=false WHERE change_set_id=$1", g.ID); err != nil {
			return nil, err
		}
		if err = writeReview(ctx, tx, "change_set", g.ID, action, comment, g.Hash, p.Name); err != nil {
			return nil, err
		}
		for _, i := range g.Items {
			if err = writeReview(ctx, tx, "term", i.Term, action, comment, i.Hash, p.Name); err != nil {
				return nil, err
			}
		}
		return loadChange(ctx, tx, code)
	}
	if !(action == "submit" && g.State == "open" || (action == "approve" || action == "inspect") && g.State == "in_review") {
		return nil, domain.Conflict("狀態 %s 無法 %s", g.State, action)
	}
	if len(g.Items) == 0 {
		return nil, domain.Invalid("變更集沒有成員")
	}
	// 成員鎖在保存點之外取得，避免預覽回滾後與其他編輯交錯。
	for _, i := range g.Items {
		if _, err := lockTerm(ctx, tx, i.Term); err != nil {
			return nil, err
		}
	}
	sp, err := tx.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer sp.Rollback(ctx)
	if err = s.stageChange(ctx, sp, p, g); err != nil {
		return nil, err
	}
	hs, err := s.changeHashes(ctx, sp, g)
	if err != nil {
		return nil, err
	}
	hash, err := domain.CanonicalHash(hs)
	if err != nil {
		return nil, err
	}
	if g.State == "in_review" && (g.Hash == nil || *g.Hash != hash) {
		if err = sp.Rollback(ctx); err != nil {
			return nil, err
		}
		if err = reopenChange(ctx, tx, p.Name, g); err != nil {
			return nil, err
		}
		return loadChange(ctx, tx, code)
	}
	if action == "inspect" {
		return g, nil
	}
	for _, i := range g.Items {
		if i.Parent != nil && !slices.ContainsFunc(g.Items, func(other ChangeItem) bool { return other.Term == *i.Parent }) {
			return nil, domain.Conflict("系統生成項目 %s 須與主項一同審查", i.Name)
		}
	}
	order, err := changeOrder(ctx, sp, g)
	if err != nil {
		return nil, err
	}
	for _, id := range order {
		if err = s.requireValid(ctx, sp, id); err != nil {
			return nil, err
		}
	}
	if action == "submit" {
		if err = sp.Rollback(ctx); err != nil {
			return nil, err
		}
		for id, h := range hs {
			if _, err = tx.Exec(ctx, "UPDATE change_set_item SET expected_hash=$3 WHERE change_set_id=$1 AND term_id=$2", g.ID, id, h); err != nil {
				return nil, err
			}
		}
		_, err = tx.Exec(ctx, "UPDATE change_set SET state='in_review',submitted_at=now(),manifest_hash=$2 WHERE id=$1", g.ID, hash)
	} else {
		if err = sp.Commit(ctx); err != nil {
			return nil, err
		}
		kinds := map[int64]string{}
		for _, i := range g.Items {
			kinds[i.Term] = i.Kind
		}
		for _, id := range order {
			state := "published"
			if kinds[id] == "deprecate" {
				state = "deprecated"
				t, err := lockTerm(ctx, tx, id)
				if err != nil {
					return nil, err
				}
				if err = s.prepareDeprecate(ctx, tx, t, nil, nil, map[string]any{}); err != nil {
					return nil, err
				}
			}
			_, err = tx.Exec(ctx, "UPDATE term SET status=$2,version=version+CASE WHEN $3::boolean THEN 1 ELSE 0 END,updated_by=$4,updated_at=now() WHERE id=$1", id, state, kinds[id] == "update", p.Name)
			if err != nil {
				return nil, err
			}
			if _, err = tx.Exec(ctx, "DELETE FROM term_revision WHERE term_id=$1", id); err != nil {
				return nil, err
			}
			if err = publishDraftAliases(ctx, tx, id); err != nil {
				return nil, err
			}
		}
		for _, id := range order {
			if kinds[id] != "deprecate" {
				if err = s.recordVersion(ctx, tx, id, comment, p.Name); err != nil {
					return nil, err
				}
			}
			h := hs[id]
			if err = writeReview(ctx, tx, "term", id, "approve", comment, &h, p.Name); err != nil {
				return nil, err
			}
			if err = enqueueTerm(ctx, tx, id); err != nil {
				return nil, err
			}
		}
		if _, err = tx.Exec(ctx, "UPDATE change_set_item SET pending=false WHERE change_set_id=$1", g.ID); err != nil {
			return nil, err
		}
		_, err = tx.Exec(ctx, "UPDATE change_set SET state='approved',decided_at=now() WHERE id=$1", g.ID)
	}
	if err != nil {
		return nil, err
	}
	if err = writeReview(ctx, tx, "change_set", g.ID, action, comment, &hash, p.Name); err != nil {
		return nil, err
	}
	if err = audit(ctx, tx, p, action, "change_set", &g.ID, map[string]any{"hash": hash}); err != nil {
		return nil, err
	}
	return loadChange(ctx, tx, code)
}
