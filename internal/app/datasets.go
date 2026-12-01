package app

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/cjw331819353-ux/SemNexus/internal/store"
)

// FieldOut 數據集字段：表的列，或 API 的參數 / 響應字段。
type FieldOut struct {
	ID          int64          `json:"id"`
	Name        string         `json:"name"`
	DataType    *string        `json:"data_type"`
	Description *string        `json:"description"`
	Location    string         `json:"location"`
	JSONPath    *string        `json:"json_path"`
	Required    bool           `json:"required"`
	Props       map[string]any `json:"props"`
	SyncState   string         `json:"sync_state"`
}

// DatasetOut 數據集（表 / 視圖 / API 接口）。ref = source:schema.table，全局唯一。
type DatasetOut struct {
	Grain       *string        `json:"grain"`
	SchemaHash  *string        `json:"schema_hash"`
	ID          int64          `json:"id"`
	Ref         string         `json:"ref"`
	Name        string         `json:"name"`
	DataSource  *string        `json:"data_source"`
	Kind        string         `json:"kind"`
	Source      *string        `json:"source"`
	Description *string        `json:"description"`
	Domain      *string        `json:"domain"`
	Props       map[string]any `json:"props"`
	SyncState   string         `json:"sync_state"`
	Fields      []FieldOut     `json:"fields"`
}

// FieldIn 新增字段。
type FieldIn struct {
	Name        string  `json:"name"`
	DataType    *string `json:"data_type"`
	Description *string `json:"description"`
	Location    string  `json:"location"`
	JSONPath    *string `json:"json_path"`
	Required    bool    `json:"required"`
}

// DatasetCreate 手工登記數據集（無法自動同步時使用）。
type DatasetCreate struct {
	Grain       *string        `json:"grain"`
	TableName   string         `json:"table_name"`
	SchemaName  *string        `json:"schema_name"`
	DataSource  *string        `json:"data_source"`
	Kind        string         `json:"kind"`
	Props       map[string]any `json:"props"`
	Source      *string        `json:"source"`
	Description *string        `json:"description"`
	Domain      *string        `json:"domain"`
	Fields      []FieldIn      `json:"fields"`
}

const datasetSelect = `SELECT d.id, concat_ws(':', src.code, q.name), q.name, src.code, d.kind, d.source,
	d.description, dm.code, d.props, d.sync_state,d.grain,d.schema_hash
	FROM dataset d LEFT JOIN data_source src ON src.id = d.data_source_id
	LEFT JOIN business_domain dm ON dm.id = d.domain_id
	CROSS JOIN LATERAL (SELECT concat_ws('.', nullif(d.schema_name, ''), d.table_name) AS name) q`

// scanDataset 讀取一行數據集（不含字段）。
func scanDataset(row pgx.Row) (*DatasetOut, error) {
	d := &DatasetOut{Fields: []FieldOut{}}
	err := row.Scan(&d.ID, &d.Ref, &d.Name, &d.DataSource, &d.Kind, &d.Source, &d.Description, &d.Domain, &d.Props, &d.SyncState, &d.Grain, &d.SchemaHash)
	if d.Props == nil {
		d.Props = map[string]any{}
	}
	return d, err
}

// attachFields 一次性加載多個數據集的字段（按字段 id 排序）。
func attachFields(ctx context.Context, tx pgx.Tx, datasets []*DatasetOut, includeMissing bool) error {
	if len(datasets) == 0 {
		return nil
	}
	byID := make(map[int64]*DatasetOut, len(datasets))
	ids := make([]int64, 0, len(datasets))
	for _, d := range datasets {
		byID[d.ID] = d
		ids = append(ids, d.ID)
	}
	rows, err := tx.Query(ctx, `SELECT dataset_id, id, name, data_type, description, location, json_path, required,
		props, sync_state FROM dataset_field WHERE dataset_id = ANY($1) AND ($2 OR sync_state = 'active') ORDER BY id`,
		ids, includeMissing)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var dsID int64
		var f FieldOut
		if err := rows.Scan(&dsID, &f.ID, &f.Name, &f.DataType, &f.Description, &f.Location, &f.JSONPath,
			&f.Required, &f.Props, &f.SyncState); err != nil {
			return err
		}
		if f.Props == nil {
			f.Props = map[string]any{}
		}
		byID[dsID].Fields = append(byID[dsID].Fields, f)
	}
	return rows.Err()
}

// datasetByID 讀取數據集及字段。
func datasetByID(ctx context.Context, tx pgx.Tx, id int64, includeMissing bool) (*DatasetOut, error) {
	d, err := scanDataset(tx.QueryRow(ctx, datasetSelect+` WHERE d.id = $1`, id))
	if store.IsNoRows(err) {
		return nil, domain.NotFound("數據集不存在：%d", id)
	}
	if err != nil {
		return nil, err
	}
	return d, attachFields(ctx, tx, []*DatasetOut{d}, includeMissing)
}

// GetDataset 按引用（id、source:schema.table、schema.table、table、source:operationId）讀取數據集。
func (s *Service) GetDataset(ctx context.Context, tx pgx.Tx, ref string, includeMissing bool) (*DatasetOut, error) {
	id, err := datasetID(ctx, tx, ref)
	if err != nil {
		return nil, err
	}
	return datasetByID(ctx, tx, id, includeMissing)
}

// ListDatasets 按數據源 / 類型列出數據集（按 id）。
func (s *Service) ListDatasets(ctx context.Context, tx pgx.Tx, source, kind string) ([]*DatasetOut, error) {
	var sourceID int64
	if source != "" {
		src, err := s.GetSource(ctx, tx, source)
		if err != nil {
			return nil, err
		}
		sourceID = src.ID
	}
	rows, err := tx.Query(ctx, datasetSelect+` WHERE ($1::bigint = 0 OR d.data_source_id = $1) AND ($2 = '' OR d.kind = $2)
		ORDER BY d.id`, sourceID, kind)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (*DatasetOut, error) { return scanDataset(r) })
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []*DatasetOut{}
	}
	return out, attachFields(ctx, tx, out, true)
}

// CreateDataset 手工登記數據集；api 類型必須提供 props.method 與 props.path。
func (s *Service) CreateDataset(ctx context.Context, tx pgx.Tx, actor domain.Principal, in DatasetCreate) (*DatasetOut, error) {
	var sourceID *int64
	if in.DataSource != nil && *in.DataSource != "" {
		src, err := s.GetSource(ctx, tx, *in.DataSource)
		if err != nil {
			return nil, err
		}
		sourceID = &src.ID
	}
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM dataset WHERE data_source_id IS NOT DISTINCT FROM $1
		AND table_name = $2 AND schema_name IS NOT DISTINCT FROM $3)`, sourceID, in.TableName, in.SchemaName).Scan(&exists); err != nil {
		return nil, err
	}
	if exists {
		schema := ""
		if in.SchemaName != nil {
			schema = *in.SchemaName
		}
		return nil, domain.Conflict("數據集已存在：%s.%s", schema, in.TableName)
	}
	if in.Props == nil {
		in.Props = map[string]any{}
	}
	if in.Kind == "api" {
		if _, ok := in.Props["method"]; !ok {
			return nil, domain.Invalid("api 數據集需要 props.method 與 props.path")
		}
		if _, ok := in.Props["path"]; !ok {
			return nil, domain.Invalid("api 數據集需要 props.method 與 props.path")
		}
	}
	var domainID *int64
	if in.Domain != nil && *in.Domain != "" {
		d, err := s.GetDomain(ctx, tx, *in.Domain)
		if err != nil {
			return nil, err
		}
		domainID = &d.ID
	}
	var id int64
	if err := tx.QueryRow(ctx, `INSERT INTO dataset (data_source_id, source, schema_name, table_name, kind, props, description, domain_id,grain)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8,$9) RETURNING id`,
		sourceID, in.Source, in.SchemaName, in.TableName, in.Kind, in.Props, in.Description, domainID, in.Grain).Scan(&id); err != nil {
		return nil, err
	}
	for i, f := range in.Fields {
		if err := insertField(ctx, tx, id, f, ptr(i)); err != nil {
			return nil, err
		}
	}
	if err := audit(ctx, tx, actor, "create", "dataset", &id, in); err != nil {
		return nil, err
	}
	return datasetByID(ctx, tx, id, true)
}

// insertField 寫入一個字段。
func insertField(ctx context.Context, tx pgx.Tx, datasetID int64, f FieldIn, ordinal *int) error {
	_, err := tx.Exec(ctx, `INSERT INTO dataset_field (dataset_id, name, data_type, description, location, json_path, required, ordinal)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, datasetID, f.Name, f.DataType, f.Description, f.Location, f.JSONPath, f.Required, ordinal)
	return err
}

// AddFields 給數據集追加字段；已存在的同名字段返回 409。
func (s *Service) AddFields(ctx context.Context, tx pgx.Tx, actor domain.Principal, datasetID int64, fields []FieldIn) (*DatasetOut, error) {
	d, err := datasetByID(ctx, tx, datasetID, true)
	if err != nil {
		return nil, err
	}
	existing := map[string]bool{}
	for _, f := range d.Fields {
		existing[f.Name] = true
	}
	names := make([]string, 0, len(fields))
	for _, f := range fields {
		if existing[f.Name] {
			return nil, domain.Conflict("字段已存在：%s", f.Name)
		}
		if err := insertField(ctx, tx, d.ID, f, nil); err != nil {
			return nil, err
		}
		names = append(names, f.Name)
	}
	if err := audit(ctx, tx, actor, "add_fields", "dataset", &d.ID, map[string]any{"fields": names}); err != nil {
		return nil, err
	}
	return datasetByID(ctx, tx, d.ID, true)
}
