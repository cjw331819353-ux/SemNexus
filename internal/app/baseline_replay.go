package app

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/cjw331819353-ux/SemNexus/internal/store"
	"github.com/jackc/pgx/v5"
)

// baselineReplay 固定獨立基準、指標版本與分組，選擇該組的限制放在聚合後執行。
type baselineReplay struct {
	id      int64
	version int
	group   []any
}

// VerifyBaseline 直接以登記的期間、角色與參數重算。早期僅登記月份的紀錄可補上模型與發布。
func (s *Service) VerifyBaseline(ctx context.Context, tx pgx.Tx, p domain.Principal, ref string, id int64, model, release string) (map[string]any, error) {
	term, err := s.ResolveTermRef(ctx, tx, ref, "metric")
	if err != nil {
		return nil, err
	}
	var version int
	var raw json.RawMessage
	err = tx.QueryRow(ctx, "SELECT subject_version,scope FROM semantic_evidence WHERE id=$1 AND subject_id=$2 AND subject_kind='metric' AND evidence_type='metric_baseline' AND (expires_at IS NULL OR expires_at>now())", id, term).Scan(&version, &raw)
	if store.IsNoRows(err) {
		return nil, domain.NotFound("找不到此指標的有效基準")
	}
	if err != nil {
		return nil, err
	}
	var scope baselineScope
	if !scope.decode(raw) {
		return nil, domain.Invalid("舊基準範圍缺少可執行的結構化條件")
	}
	if scope.Model != "" {
		if model != "" && model != scope.Model {
			return nil, domain.Invalid("模型與基準登記不符")
		}
		model = scope.Model
	}
	if scope.Release != "" {
		if release != "" && release != scope.Release {
			return nil, domain.Invalid("發布與基準登記不符")
		}
		release = scope.Release
	}
	in := domain.QuerySpec{Model: model, Metric: fmt.Sprint(term), Release: release, TimeRange: scope.TimeRange, Dimensions: scope.Dimensions, Filters: scope.Filters, Qualifiers: scope.Qualifiers, DimensionValues: scope.DimensionValues, Parameters: scope.Parameters}
	return s.executeMetric(ctx, tx, p, in, &baselineReplay{id, version, scope.Group})
}
