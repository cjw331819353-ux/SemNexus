package app

import (
	"context"
	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/cjw331819353-ux/SemNexus/internal/store"
	"github.com/jackc/pgx/v5"
)

// applyRelationRows 以來源實體的完整關係清單套用修訂；保留關係 ID 與審核期間更新的資料證據。
func applyRelationRows(ctx context.Context, tx pgx.Tx, owner int64, rows []entityRelRow, actor string) error {
	ids := make([]int64, 0, len(rows))
	for _, r := range rows {
		if r.From != owner {
			return domain.Invalid("來源實體與修訂不一致")
		}
		ids = append(ids, r.ID)
	}
	if _, err := tx.Exec(ctx, "DELETE FROM entity_relation WHERE from_entity_id=$1 AND NOT(id=ANY($2))", owner, ids); err != nil {
		return err
	}
	for _, r := range rows {
		_, err := tx.Exec(ctx, `INSERT INTO entity_relation AS e(id,from_entity_id,to_entity_id,name,cardinality,join_keys,description,created_by,from_role,to_role,label,inverse_label,optional,verification_state,verified_at,evidence_id)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,coalesce(nullif($14,''),'unverified'),$15,$16)
 ON CONFLICT(id) DO UPDATE SET name=EXCLUDED.name,cardinality=EXCLUDED.cardinality,join_keys=EXCLUDED.join_keys,description=EXCLUDED.description,from_role=EXCLUDED.from_role,to_role=EXCLUDED.to_role,label=EXCLUDED.label,inverse_label=EXCLUDED.inverse_label,optional=EXCLUDED.optional,
 verification_state=CASE WHEN (e.join_keys,e.cardinality) IS DISTINCT FROM (EXCLUDED.join_keys,EXCLUDED.cardinality) THEN 'stale' ELSE e.verification_state END,updated_at=now()`, r.ID, owner, r.To, r.Name, r.Cardinality, r.JoinKeys, r.Description, actor, r.FromRole, r.ToRole, r.Label, r.InverseLabel, r.Optional, r.VerificationState, r.VerifiedAt, r.EvidenceID)
		if err != nil {
			return err
		}
	}
	return nil
}

// relationOwner 找到現行或尚未發布的關係所屬實體；新增草稿關係也能繼續修訂或撤回。
func relationOwner(ctx context.Context, tx pgx.Tx, id int64) (int64, error) {
	var owner int64
	err := tx.QueryRow(ctx, `SELECT from_entity_id FROM entity_relation WHERE id=$1 UNION ALL SELECT term_id FROM term_revision WHERE EXISTS(SELECT FROM jsonb_array_elements(patch->'relations') r WHERE (r->>'ID')::bigint=$1) LIMIT 1`, id).Scan(&owner)
	if store.IsNoRows(err) {
		return 0, domain.NotFound("實體關係不存在：%d", id)
	}
	return owner, err
}

// editRelation 以來源實體行鎖序列化編輯。已發布實體先在保存點編輯預覽，回滾後才將清單寫入待審修訂。
func (s *Service) editRelation(ctx context.Context, tx pgx.Tx, p domain.Principal, owner int64, edit func(pgx.Tx) (*EntityRelationOut, error)) (*EntityRelationOut, error) {
	t, err := lockTerm(ctx, tx, owner)
	if err != nil {
		return nil, err
	}
	if t.Status == "deprecated" {
		return nil, domain.Conflict("已廢棄實體不能修改關係")
	}
	if t.Status != "published" {
		return edit(tx)
	}
	rev, err := loadRevision(ctx, tx, owner)
	if err != nil {
		return nil, err
	}
	if rev != nil && rev.Status == "in_review" {
		return nil, domain.Conflict("來源實體正在審核中")
	}
	sp, err := tx.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer sp.Rollback(ctx)
	if rev != nil {
		if err = s.applyPatch(ctx, sp, p, t, rev.Patch); err != nil {
			return nil, err
		}
	}
	out, err := edit(sp)
	if err != nil {
		return nil, err
	}
	rows, err := queryEntityRelations(ctx, sp, "WHERE from_entity_id=$1", owner)
	if err != nil {
		return nil, err
	}
	if err = sp.Rollback(ctx); err != nil {
		return nil, err
	}
	if rows == nil {
		rows = []entityRelRow{}
	}
	if _, err = s.reviseTerm(ctx, tx, p, t, TermPatch{Relations: &rows}, nil); err != nil {
		return nil, err
	}
	if out != nil {
		out.Pending = true
	}
	return out, nil
}

// CreateEntityRelation 按來源實體生命週期新增關係，保存點預留的 ID 直到審批仍保持一致。
func (s *Service) CreateEntityRelation(ctx context.Context, tx pgx.Tx, p domain.Principal, in EntityRelationIn) (*EntityRelationOut, error) {
	r, err := s.resolverFor(ctx, tx, in.Domain)
	if err != nil {
		return nil, err
	}
	from, err := r.resolve(in.From, "from", "entity")
	if err != nil {
		return nil, err
	}
	if err = r.err(); err != nil {
		return nil, err
	}
	return s.editRelation(ctx, tx, p, from.ID, func(sp pgx.Tx) (*EntityRelationOut, error) { return s.createRelationNow(ctx, sp, p, in) })
}

// UpdateEntityRelation 合併前一次待審關係修改，保留發布中使用的版本。
func (s *Service) UpdateEntityRelation(ctx context.Context, tx pgx.Tx, p domain.Principal, id int64, in EntityRelationIn) (*EntityRelationOut, error) {
	owner, err := relationOwner(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	return s.editRelation(ctx, tx, p, owner, func(sp pgx.Tx) (*EntityRelationOut, error) { return s.updateRelationNow(ctx, sp, p, id, in) })
}

// DeleteEntityRelation 將已發布來源的刪除寫入待審清單；未發布來源可直接刪除。
func (s *Service) DeleteEntityRelation(ctx context.Context, tx pgx.Tx, p domain.Principal, id int64) error {
	owner, err := relationOwner(ctx, tx, id)
	if err != nil {
		return err
	}
	_, err = s.editRelation(ctx, tx, p, owner, func(sp pgx.Tx) (*EntityRelationOut, error) { return nil, s.deleteRelationNow(ctx, sp, p, id) })
	return err
}
