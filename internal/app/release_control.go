package app

import (
	"context"
	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/jackc/pgx/v5"
)

// recordTermReview 針對獨立審核寫入內容摘要，駁回修訂時仍保留當次被審核的預覽。
func (s *Service) recordTermReview(ctx context.Context, tx pgx.Tx, p domain.Principal, id int64, action string, comment *string) error {
	if action != "approve" && action != "reject" {
		return nil
	}
	var value any
	rev, err := loadRevision(ctx, tx, id)
	if err != nil {
		return err
	}
	if rev != nil {
		v, err := s.GetRevision(ctx, tx, p, id)
		if err != nil {
			return err
		}
		value = v.Preview
	} else {
		value, err = s.snapshot(ctx, tx, id)
		if err != nil {
			return err
		}
	}
	h, err := domain.CanonicalHash(value)
	if err != nil {
		return err
	}
	return writeReview(ctx, tx, "term", id, action, comment, &h, p.Name)
}

// ActivateRelease 域行鎖序列化啟用與回復。一次更新指針、審計和審核記錄。
func (s *Service) ActivateRelease(ctx context.Context, tx pgx.Tx, p domain.Principal, code, tag string, comment *string) (*ReleaseDetailOut, error) {
	if _, err := tx.Exec(ctx, "SELECT id FROM business_domain WHERE code=$1 FOR UPDATE", code); err != nil {
		return nil, err
	}
	r, err := s.getRelease(ctx, tx, code, tag)
	if err != nil {
		return nil, err
	}
	if r.Status == "retired" {
		return nil, domain.Conflict("已停用的發布不可啟用")
	}
	if _, err = tx.Exec(ctx, "UPDATE business_domain SET active_release_id=$2 WHERE code=$1", code, r.ID); err != nil {
		return nil, err
	}
	if err = writeReview(ctx, tx, "release", r.ID, "activate", comment, r.ContentHash, p.Name); err != nil {
		return nil, err
	}
	if err = audit(ctx, tx, p, "activate", "release", &r.ID, map[string]any{"domain": code, "tag": tag}); err != nil {
		return nil, err
	}
	return s.GetRelease(ctx, tx, code, tag)
}

// PreviewRelease 在保存點建立候選發布並比較現用標籤，返回下游影響後捨棄全部臨時寫入。
func (s *Service) PreviewRelease(ctx context.Context, tx pgx.Tx, p domain.Principal, code, tag string, notes *string, strict bool) (map[string]any, error) {
	sp, err := tx.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer sp.Rollback(ctx)
	var active *string
	err = sp.QueryRow(ctx, "SELECT r.tag FROM business_domain d LEFT JOIN semantic_release r ON r.id=d.active_release_id WHERE d.code=$1 FOR UPDATE OF d", code).Scan(&active)
	if err != nil {
		return nil, err
	}
	r, err := s.CreateRelease(ctx, sp, p, code, tag, notes)
	if err != nil {
		return nil, err
	}
	if strict {
		if err = s.CheckStrictRelease(ctx, sp, r); err != nil {
			return nil, err
		}
	}
	var diff *ReleaseDiffOut
	if active != nil {
		diff, err = s.DiffReleases(ctx, sp, code, tag, *active)
	} else {
		diff = &ReleaseDiffOut{Domain: code, To: tag, Added: r.Items, Changed: []ReleaseChangeOut{}, Removed: []ReleaseItemOut{}}
	}
	if err != nil {
		return nil, err
	}
	ids := []int64{}
	for _, i := range diff.Changed {
		ids = append(ids, i.Term.ID)
	}
	for _, i := range append(diff.Added[:len(diff.Added):len(diff.Added)], diff.Removed...) {
		ids = append(ids, i.Term.ID)
	}
	impact, err := int64Column(ctx, sp, `WITH RECURSIVE impact(id) AS(SELECT unnest($1::bigint[]) UNION SELECT d.term_id FROM term_dependency d JOIN impact i ON d.depends_on=i.id) SELECT id FROM impact ORDER BY id`, ids)
	if err != nil {
		return nil, err
	}
	terms, err := loadMetaTerms(ctx, sp, impact)
	return map[string]any{"dry_run": true, "diff": diff, "affected_terms": refsOf(terms, impact...)}, err
}
