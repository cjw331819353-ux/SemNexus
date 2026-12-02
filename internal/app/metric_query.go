package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/cjw331819353-ux/SemNexus/internal/connectors"
	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/jackc/pgx/v5"
)

// QueryRow preserves the projection order of dimensions, including SQL NULL as a distinct group.
type QueryRow struct {
	Dimensions []any `json:"dimensions"`
	Value      any   `json:"value"`
}

// QueryAsset identifies precisely the asset revision used by a query, including calculated metrics and modifier rules.
type QueryAsset struct {
	Ref     string `json:"ref"`
	ID      int64  `json:"id"`
	Version int    `json:"version"`
	Kind    string `json:"kind"`
}

// matchQueryRef accepts a qualified reference, a model-local code or a numeric term identifier.
func matchQueryRef(ref string, t *TermRefOut) bool {
	return t != nil && (ref == t.Code || ref == t.Domain+":"+t.Code || ref == fmt.Sprint(t.ID))
}

// queryModel 保留指定模型的發布解析。省略模型時只在指定快照或各域啟用版本中尋找已授權該指標的分析模型。
func (s *Service) queryModel(ctx context.Context, tx pgx.Tx, release, model, metric string) (int64, string, error) {
	if model != "" {
		rid, err := s.termReleaseID(ctx, tx, release, model)
		return rid, model, err
	}
	var rid int64
	var err error
	if release != "current" {
		rid, err = s.releaseID(ctx, tx, release)
		if err != nil {
			return 0, "", err
		}
	}
	ref := map[string]any{"code": metric}
	if id, ok := parsePositive(metric); ok {
		ref = map[string]any{"id": id}
	} else if d, code, ok := strings.Cut(metric, ":"); ok {
		ref = map[string]any{"domain": d, "code": code}
	}
	rows, err := tx.Query(ctx, `SELECT r.id, (t.snapshot#>>'{term,domain}') || ':' || (t.snapshot#>>'{term,code}'), d.code || '@' || r.tag
		FROM release_term t JOIN semantic_release r ON r.id=t.release_id JOIN business_domain d ON d.id=r.domain_id
		WHERE t.term_type='model' AND r.id=CASE WHEN $1::bigint=0 THEN d.active_release_id ELSE $1 END
		AND t.snapshot#>>'{term,spec,model_kind}'='analytical' AND (t.snapshot#>'{term,spec,metrics}') @> $2::jsonb
		ORDER BY 3,2`, rid, []map[string]any{ref})
	if err != nil {
		return 0, "", err
	}
	defer rows.Close()
	var candidates []string
	for rows.Next() {
		var tag string
		if err := rows.Scan(&rid, &model, &tag); err != nil {
			return 0, "", err
		}
		candidates = append(candidates, model+" ("+tag+")")
	}
	if err := rows.Err(); err != nil {
		return 0, "", err
	}
	switch len(candidates) {
	case 0:
		return 0, "", domain.Invalid("所選發布中沒有分析模型授權指標 %s", metric)
	case 1:
		return rid, model, nil
	default:
		return 0, "", domain.Invalid("請指定模型與發布，可用選項：%s", strings.Join(candidates, "、"))
	}
}

// authorized checks each operation against the frozen model and the effective dimensions of this exact metric.
func (q *queryCompiler) authorized(d domain.QueryDimension, op string, metric int64, allowed []*TermRefOut) (queryMember, error) {
	var choices []queryMember
	for _, m := range q.model.Dimensions {
		if (d.Role != "" && d.Role != m.Role) || !matchQueryRef(d.Attr, m.Attr) || !slices.Contains(m.Operations, op) {
			continue
		}
		if !slices.ContainsFunc(allowed, func(a *TermRefOut) bool { return a.ID == m.Attr.ID }) || len(m.Metrics) > 0 && !slices.ContainsFunc(m.Metrics, func(a *TermRefOut) bool { return a.ID == metric }) {
			continue
		}
		for _, r := range q.model.Roles {
			if r.Code == m.Role {
				if op == "sort" && d.Role == "" && !slices.ContainsFunc(q.groups, func(g queryMember) bool { return g.role.Code == r.Code && g.attr.ID == m.Attr.ID }) {
					continue
				}
				choices = append(choices, queryMember{r, m.Attr})
			}
		}
	}
	if len(choices) == 1 {
		return choices[0], nil
	}
	if len(choices) > 1 {
		labels := make([]string, 0, len(choices))
		for _, c := range choices {
			labels = append(labels, c.role.Code+" / "+c.attr.Domain+":"+c.attr.Code)
		}
		return queryMember{}, domain.Invalid("請指定維度角色與屬性，可用選項：%s", strings.Join(labels, "、"))
	}
	return queryMember{}, domain.Invalid("分析契約未授權 %s / %s 的 %s 操作", d.Role, d.Attr, op)
}

// prepareQuery validates presentation limits and resolves every semantic input before opening a warehouse connection.
func (q *queryCompiler) prepareQuery(id int64, m *MetricSpecOut) error {
	dims, err := q.dimensions(id, m)
	if err != nil {
		return err
	}
	q.allowed = dims
	seen := map[domain.QueryDimension]bool{}
	for i, d := range q.spec.Dimensions {
		member, err := q.authorized(d, "group", id, dims)
		if err != nil {
			return err
		}
		d.Role = member.role.Code
		d.Attr = member.attr.Domain + ":" + member.attr.Code
		if seen[d] {
			return domain.Invalid("重複的角色維度")
		}
		seen[d] = true
		q.spec.Dimensions[i] = d
		q.groups = append(q.groups, member)
	}
	for i, f := range q.spec.Filters {
		member, err := q.authorized(f.QueryDimension, "filter", id, dims)
		if err != nil {
			return err
		}
		q.spec.Filters[i].Role = member.role.Code
		q.spec.Filters[i].Attr = member.attr.Domain + ":" + member.attr.Code
		q.filters = append(q.filters, member)
	}
	seenOrder := map[domain.QueryDimension]bool{}
	for i, o := range q.spec.Order {
		member, err := q.authorized(o.QueryDimension, "sort", id, dims)
		if err != nil {
			return err
		}
		o.Role = member.role.Code
		o.Attr = member.attr.Domain + ":" + member.attr.Code
		if !seen[o.QueryDimension] || seenOrder[o.QueryDimension] {
			return domain.Invalid("排序需要唯一的投影維度")
		}
		seenOrder[o.QueryDimension] = true
		q.spec.Order[i] = o
	}
	return nil
}

// QueryMetric pins the release, compiles a read-only statement, executes it and atomically records provenance and matching baselines.
func (s *Service) QueryMetric(ctx context.Context, tx pgx.Tx, p domain.Principal, in domain.QuerySpec) (map[string]any, error) {
	return s.executeMetric(ctx, tx, p, in, nil)
}

// executeMetric 讓一般查詢與基準重播共用授權、SQL 及證據交易，重播只返回指定群組。
func (s *Service) executeMetric(ctx context.Context, tx pgx.Tx, p domain.Principal, in domain.QuerySpec, replay *baselineReplay) (map[string]any, error) {
	in.Dimensions = slices.Clone(in.Dimensions)
	in.Filters = slices.Clone(in.Filters)
	in.Order = slices.Clone(in.Order)
	start := time.Now()
	if in.Metric == "" || len(in.Dimensions) > 8 || len(in.Filters) > 32 || len(in.Order) > 8 || len(in.Parameters) > 32 || in.Limit < 0 || in.Limit > 500 {
		return nil, domain.Invalid("請提供指標及有效查詢範圍（維度 8、篩選 32、列數 500 以內）")
	}
	if in.Dimensions == nil {
		in.Dimensions = []domain.QueryDimension{}
	}
	if in.Limit == 0 {
		in.Limit = 100
	}
	if in.Release == "" {
		in.Release = "current"
	}
	w, err := parseWindow(in.TimeRange)
	if err != nil {
		return nil, err
	}
	rid, modelRef, err := s.queryModel(ctx, tx, in.Release, in.Model, in.Metric)
	if err != nil {
		return nil, err
	}
	rel, err := scanRelease(tx.QueryRow(ctx, releaseSelect+" WHERE r.id=$1", rid))
	if err != nil {
		return nil, err
	}
	in.Release = rel.Ref
	in.Model = modelRef
	if !strings.Contains(in.Model, ":") {
		if _, ok := parsePositive(in.Model); !ok {
			in.Model = rel.Domain + ":" + in.Model
		}
	}
	c := &queryCatalog{modelReader: s.newModelReader(ctx, tx, rid), tables: map[int64]queryTable{}, fields: map[int64]string{}, bound: map[int64]queryBinding{}, usedEdges: map[int64]map[string]any{}, assets: map[int64]*TermOut{}, usedRules: map[string]bool{}}
	mid, err := c.ref(in.Model, "model")
	if err != nil {
		return nil, err
	}
	model, err := c.asset(mid)
	if err != nil {
		return nil, err
	}
	m, ok := model.Spec.(*AnalysisModel)
	if !ok || model.Status != "published" || m.Fact == nil || m.Kind != "analytical" {
		return nil, domain.Invalid("需要已發布的分析模型")
	}
	c.model = m
	in.Model = model.Domain + ":" + model.Code
	var chosen *TermRefOut
	for _, r := range m.Metrics {
		if matchQueryRef(in.Metric, r) {
			if chosen != nil {
				return nil, domain.Invalid("請指定包含業務域的指標引用")
			}
			chosen = r
		}
	}
	if chosen == nil {
		return nil, domain.Invalid("模型未授權此指標")
	}
	t, err := c.asset(chosen.ID)
	if err != nil {
		return nil, err
	}
	metric, ok := t.Spec.(*MetricSpecOut)
	if !ok || t.Status != "published" {
		return nil, domain.Invalid("指標缺少已發布的口徑")
	}
	in.Metric = t.Domain + ":" + t.Code
	if replay != nil && t.Version != replay.version {
		return nil, domain.Conflict("基準的指標版本與選定發布不符")
	}
	q := &queryCompiler{queryCatalog: c, spec: in, cache: map[string]int{}, replay: replay}
	if err := q.prepareQuery(t.ID, metric); err != nil {
		return nil, err
	}
	err = tx.QueryRow(ctx, "SELECT coalesce(entity_relations,'[]') FROM semantic_release WHERE id=$1", rid).Scan(&c.relations)
	if err != nil {
		return nil, err
	}
	tab, err := c.table(m.Fact.ID)
	if err != nil {
		return nil, err
	}
	c.source = tab.source
	var secrets []string
	c.connector, secrets, err = s.sourceConnector(ctx, tx, &profileTarget{Source: tab.source, Kind: "sql"})
	if err != nil || c.connector == nil {
		return nil, domain.Unavailable("無法開啟模型資料來源 %s", tab.source)
	}
	plan, err := q.compile(t.ID, w)
	if err != nil {
		return nil, err
	}
	data, truncated, err := c.connector.ExecuteMetric(ctx, plan, in.Limit)
	if err != nil {
		if errors.Is(err, connectors.ErrMetricFanout) {
			return nil, domain.Conflict("%s", err)
		}
		if errors.Is(err, connectors.ErrMetricDivision) {
			return nil, domain.Invalid("%s", err)
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		slog.Warn("metric execution failed", "release", rel.Ref, "source", tab.source, "error", connectors.Redact(err.Error(), secrets...))
		return nil, domain.Unavailable("指標執行失敗或逾時，請核對資料來源 %s 與欄位結構", tab.source)
	}
	rows := make([]QueryRow, 0, len(data))
	for _, r := range data {
		rows = append(rows, QueryRow{r[:len(r)-1], r[len(r)-1]})
	}
	assets := []QueryAsset{}
	definitions := []map[string]any{}
	for _, a := range c.assets {
		assets = append(assets, QueryAsset{a.Domain + ":" + a.Code, a.ID, a.Version, a.TermType})
		if a.TermType == "metric" || a.TermType == "rule" {
			definitions = append(definitions, map[string]any{"ref": a.Domain + ":" + a.Code, "name": a.Name, "definition": a.Definition, "version": a.Version, "spec": a.Spec})
		}
	}
	sort.Slice(assets, func(i, j int) bool { return assets[i].ID < assets[j].ID })
	sort.Slice(definitions, func(i, j int) bool { return definitions[i]["ref"].(string) < definitions[j]["ref"].(string) })
	log, err := logQuery(ctx, tx, p, "metric", in.Metric, q.spec, map[string]any{"release": rel.Ref, "row_count": len(rows), "truncated": truncated}, start)
	if err != nil {
		return nil, err
	}
	scope := map[string]any{"model": in.Model, "release": rel.Ref, "query_id": log["query_id"]}
	obs := &Evidence{Type: "metric_query", Kind: "metric", Subject: t.ID, Version: &t.Version, State: "passed", Scope: scope, Result: map[string]any{"source": tab.source, "dialect": c.connector.MetricDialect(), "assets": assets, "bindings": c.bound, "relations": c.usedEdges, "sql_hash": fmt.Sprintf("%x", sha256.Sum256([]byte(plan.Statement))), "release_hash": rel.ContentHash, "row_count": len(rows), "truncated": truncated}}
	if err := recordEvidence(ctx, tx, p, obs); err != nil {
		return nil, err
	}
	comparisons, err := q.compareBaselines(ctx, tx, p, t, obs, rows, truncated)
	if err != nil {
		return nil, err
	}
	if replay != nil && len(comparisons) != 1 {
		return nil, domain.Conflict("基準範圍與固定發布不符")
	}
	return map[string]any{"query_id": log["query_id"], "model": in.Model, "metric": in.Metric, "release": rel.Ref, "release_hash": rel.ContentHash, "source": tab.source, "dialect": c.connector.MetricDialect(), "dimensions": q.spec.Dimensions, "rows": rows, "truncated": truncated, "definition": definitions, "assets": assets, "evidence": obs, "baseline_checks": comparisons}, nil
}
