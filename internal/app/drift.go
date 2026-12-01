package app

import (
	"context"
	"github.com/cjw331819353-ux/SemNexus/internal/connectors"
	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/jackc/pgx/v5"
	"slices"
)

// recordSchema 以欄名索引結構並計算摘要，比對上一次觀測，即使 A→B→A 也正確移動目前指針。
func recordSchema(ctx context.Context, tx pgx.Tx, id int64, spec connectors.DatasetSpec) (map[string]any, error) {
	fields := map[string]any{}
	for _, f := range spec.Fields {
		fields[f.Name] = map[string]any{"type": f.DataType, "required": f.Required, "location": f.Location, "path": f.JSONPath, "ordinal": f.Ordinal}
	}
	snap := map[string]any{"kind": spec.Kind, "fields": fields}
	hash, err := domain.CanonicalHash(snap)
	if err != nil {
		return nil, err
	}
	var prev *string
	var old map[string]any
	err = tx.QueryRow(ctx, "SELECT d.schema_hash,s.snapshot->'fields' FROM dataset d LEFT JOIN dataset_schema s ON s.dataset_id=d.id AND s.schema_hash=d.schema_hash WHERE d.id=$1", id).Scan(&prev, &old)
	if err != nil {
		return nil, err
	}
	if prev != nil && *prev == hash {
		return nil, nil
	}
	added, removed, modified := []string{}, []string{}, []string{}
	for name, v := range fields {
		prior, exists := old[name]
		if !exists {
			added = append(added, name)
		} else if canonical(v) != canonical(prior) {
			modified = append(modified, name)
		}
	}
	for name := range old {
		if _, ok := fields[name]; !ok {
			removed = append(removed, name)
		}
	}
	slices.Sort(added)
	slices.Sort(modified)
	slices.Sort(removed)
	if _, err = tx.Exec(ctx, "INSERT INTO dataset_schema VALUES($1,$2,$3,now()) ON CONFLICT DO NOTHING", id, hash, snap); err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, "UPDATE dataset SET schema_hash=$2 WHERE id=$1", id, hash)
	return map[string]any{"dataset_id": id, "schema_hash": hash, "previous": prev, "added": added, "removed": removed, "changed": modified}, err
}

// driftBindings 把字段與值映射整合成可追溯到術語及數據源的運算集合。
const driftBindings = `SELECT term_id,field_id,verification_state FROM field_binding UNION ALL SELECT term_id,field_id,verification_state FROM value_mapping`

// sourceDrift 以去重的遞迴閉包展開失效綁定的下游，涵蓋複合指標或規則。
func sourceDrift(ctx context.Context, tx pgx.Tx, source int64) (int, []*TermRefOut, error) {
	var count int
	var ids []int64
	err := tx.QueryRow(ctx, `WITH RECURSIVE bad AS(SELECT b.term_id FROM (`+driftBindings+`) b JOIN dataset_field f ON f.id=b.field_id JOIN dataset d ON d.id=f.dataset_id WHERE d.data_source_id=$1 AND b.verification_state='stale'), impact(id) AS(SELECT term_id FROM bad UNION SELECT dep.term_id FROM term_dependency dep JOIN impact i ON dep.depends_on=i.id) SELECT (SELECT count(*) FROM bad),ARRAY(SELECT id FROM impact ORDER BY id)`, source).Scan(&count, &ids)
	if err != nil {
		return 0, nil, err
	}
	m, err := loadMetaTerms(ctx, tx, ids)
	return count, refsOf(m, ids...), err
}

// checkDrift 從資產向上查找失效綁定。完整性報警，嚴格發布另作阻擋。
func (c *checker) checkDrift(id int64) error {
	var bad bool
	err := c.tx.QueryRow(c.ctx, `WITH RECURSIVE deps(id) AS(VALUES($1::bigint) UNION SELECT d.depends_on FROM term_dependency d JOIN deps x ON d.term_id=x.id) SELECT EXISTS(SELECT FROM (`+driftBindings+`) b JOIN deps ON deps.id=b.term_id WHERE verification_state IN ('stale','rejected'))`, id).Scan(&bad)
	if bad {
		c.warnings = append(c.warnings, Issue{"field_bindings", "上游綁定已漂移或未通過數據驗證"})
	}
	return err
}

// CheckStrictRelease 以正式發布的完整成員集合檢查漂移，跨域依賴亦受約束。
func (s *Service) CheckStrictRelease(ctx context.Context, tx pgx.Tx, r *ReleaseDetailOut) error {
	var stale bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM release_item i JOIN (`+driftBindings+`) b ON b.term_id=i.term_id WHERE i.release_id=$1 AND b.verification_state IN ('stale','rejected'))`, r.ID).Scan(&stale)
	if err != nil {
		return err
	}
	if stale {
		return domain.Conflict("嚴格發布要求先修復 stale 或 rejected 綁定")
	}
	return nil
}
