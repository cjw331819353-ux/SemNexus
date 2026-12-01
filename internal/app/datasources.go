package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/cjw331819353-ux/SemNexus/internal/connectors"
	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/cjw331819353-ux/SemNexus/internal/store"
)

// ---------------- 輸出 / 輸入結構（字段與 Python schemas 一致） ----------------

// DataSourceOut 數據源。credential_ref 只是引用名，不含明文。
type DataSourceOut struct {
	ID                  int64          `json:"id"`
	Code                string         `json:"code"`
	Name                string         `json:"name"`
	Kind                string         `json:"kind"`
	Description         *string        `json:"description"`
	Domain              *string        `json:"domain"`
	Config              map[string]any `json:"config"`
	CredentialRef       *string        `json:"credential_ref"`
	SyncIntervalMinutes *int           `json:"sync_interval_minutes"`
	Status              string         `json:"status"`
	LastSyncAt          *time.Time     `json:"last_sync_at"`
	LastSyncStatus      *string        `json:"last_sync_status"`
	DatasetCount        int            `json:"dataset_count"`
	domainID            *int64
	configRaw           []byte
}

// DataSourceCreate 新建數據源。
type DataSourceCreate struct {
	Code                string         `json:"code"`
	Name                string         `json:"name"`
	Kind                string         `json:"kind"`
	Description         *string        `json:"description"`
	Domain              *string        `json:"domain"`
	Config              map[string]any `json:"config"`
	CredentialRef       *string        `json:"credential_ref"`
	SyncIntervalMinutes *int           `json:"sync_interval_minutes"`
}

// DataSourcePatch 數據源局部更新；Set* 表示字段出現在請求中。
type DataSourcePatch struct {
	Name, Description, Domain, CredentialRef, Status                                     *string
	Config                                                                               map[string]any
	ConfigPatch                                                                          map[string]any
	SyncIntervalMinutes                                                                  *int
	SetName, SetDescription, SetDomain, SetCredential, SetStatus, SetConfig, SetInterval bool
}

// SyncRunOut 一次同步的記錄。
type SyncRunOut struct {
	ID          int64          `json:"id"`
	DataSource  string         `json:"data_source"`
	Status      string         `json:"status"`
	DryRun      bool           `json:"dry_run"`
	Stats       map[string]any `json:"stats"`
	Error       *string        `json:"error"`
	TriggeredBy *string        `json:"triggered_by"`
	StartedAt   time.Time      `json:"started_at"`
	FinishedAt  *time.Time     `json:"finished_at"`
}

// ConnectionTestOut 連通性測試結果（錯誤信息已脫敏）。
type ConnectionTestOut struct {
	OK    bool           `json:"ok"`
	Info  map[string]any `json:"info"`
	Error *string        `json:"error"`
}

// BrokenBinding 指向已消失字段 / 數據集的綁定。
type BrokenBinding struct {
	Kind    string `json:"kind"`
	ID      int64  `json:"id"`
	TermID  int64  `json:"term_id"`
	Term    string `json:"term"`
	Dataset string `json:"dataset"`
	Field   string `json:"field"`
	Reason  string `json:"reason"`
}

// DataSourceHealth 數據源健康狀況。
type DataSourceHealth struct {
	StaleBindings   int             `json:"stale_bindings"`
	AffectedTerms   []*TermRefOut   `json:"affected_terms"`
	DataSource      string          `json:"data_source"`
	DatasetsActive  int             `json:"datasets_active"`
	DatasetsMissing int             `json:"datasets_missing"`
	FieldsMissing   int             `json:"fields_missing"`
	BrokenBindings  []BrokenBinding `json:"broken_bindings"`
}

// ---------------- 查詢 ----------------

const sourceSelect = `SELECT s.id, s.code, s.name, s.kind, s.description, d.code, s.config::text, s.credential_ref,
	s.sync_interval_minutes, s.status, s.last_sync_at, s.last_sync_status, s.domain_id,
	(SELECT count(*) FROM dataset x WHERE x.data_source_id = s.id AND x.sync_state = 'active')
	FROM data_source s LEFT JOIN business_domain d ON d.id = s.domain_id`

// scanSource 讀取一行數據源；內聯 OpenAPI 文檔可能很大，輸出時只保留摘要。
func scanSource(row pgx.Row) (*DataSourceOut, error) {
	s := &DataSourceOut{}
	var cfg string
	err := row.Scan(&s.ID, &s.Code, &s.Name, &s.Kind, &s.Description, &s.Domain, &cfg, &s.CredentialRef,
		&s.SyncIntervalMinutes, &s.Status, &s.LastSyncAt, &s.LastSyncStatus, &s.domainID, &s.DatasetCount)
	if err != nil {
		return nil, err
	}
	s.configRaw = []byte(cfg)
	s.Config = map[string]any{}
	_ = json.Unmarshal(s.configRaw, &s.Config)
	if spec, ok := s.Config["spec"].(map[string]any); ok {
		info, _ := spec["info"].(map[string]any)
		s.Config["spec"] = map[string]any{"inline": true, "title": info["title"], "version": info["version"]}
	}
	if s.LastSyncAt != nil {
		t := s.LastSyncAt.UTC()
		s.LastSyncAt = &t
	}
	return s, nil
}

// GetSource 按編碼查數據源，不存在返回 404。
func (s *Service) GetSource(ctx context.Context, tx pgx.Tx, code string) (*DataSourceOut, error) {
	src, err := scanSource(tx.QueryRow(ctx, sourceSelect+` WHERE s.code = $1`, code))
	if store.IsNoRows(err) {
		return nil, domain.NotFound("數據源不存在：%s", code)
	}
	return src, err
}

// ListSources 列出全部數據源（按 id）。
func (s *Service) ListSources(ctx context.Context, tx pgx.Tx) ([]*DataSourceOut, error) {
	rows, err := tx.Query(ctx, sourceSelect+` ORDER BY s.id`)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (*DataSourceOut, error) { return scanSource(r) })
	if out == nil {
		out = []*DataSourceOut{}
	}
	return out, err
}

// validateSource 把連接器的配置錯誤轉為 REST 可讀的 422。
func validateSource(kind string, config map[string]any, ref *string) error {
	if err := connectors.ValidateConfig(kind, config, ref); err != nil {
		return domain.Invalid("%s", err.Error())
	}
	return nil
}

// CreateSource 新建數據源（調用方需 admin）。
func (s *Service) CreateSource(ctx context.Context, tx pgx.Tx, actor domain.Principal, in DataSourceCreate) (*DataSourceOut, error) {
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM data_source WHERE code = $1)`, in.Code).Scan(&exists); err != nil {
		return nil, err
	}
	if exists {
		return nil, domain.Conflict("數據源已存在：%s", in.Code)
	}
	if in.Config == nil {
		in.Config = map[string]any{}
	}
	if err := validateSource(in.Kind, in.Config, in.CredentialRef); err != nil {
		return nil, err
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
	if err := tx.QueryRow(ctx,
		`INSERT INTO data_source (code, name, kind, description, domain_id, config, credential_ref, sync_interval_minutes)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id`,
		in.Code, in.Name, in.Kind, in.Description, domainID, in.Config, in.CredentialRef, in.SyncIntervalMinutes).Scan(&id); err != nil {
		return nil, err
	}
	if err := audit(ctx, tx, actor, "create", "data_source", &id,
		map[string]any{"code": in.Code, "kind": in.Kind, "credential_ref": in.CredentialRef}); err != nil {
		return nil, err
	}
	return s.GetSource(ctx, tx, in.Code)
}

// UpdateSource 局部更新數據源；按合併後的狀態重新校驗。
func (s *Service) UpdateSource(ctx context.Context, tx pgx.Tx, actor domain.Principal, code string, p DataSourcePatch) (*DataSourceOut, error) {
	// 先鎖定要合併的設定，兩次同時編輯不同欄位時會依序讀取最新版本。
	src, err := scanSource(tx.QueryRow(ctx, sourceSelect+` WHERE s.code = $1 FOR UPDATE OF s`, code))
	if store.IsNoRows(err) {
		return nil, domain.NotFound("數據源不存在：%s", code)
	}
	if err != nil {
		return nil, err
	}
	config := map[string]any{}
	if err := json.Unmarshal(src.configRaw, &config); err != nil {
		return nil, err
	}
	changes := map[string]any{"config_changed": p.SetConfig || p.ConfigPatch != nil}
	if p.SetDomain {
		src.domainID = nil
		if p.Domain != nil && *p.Domain != "" {
			d, err := s.GetDomain(ctx, tx, *p.Domain)
			if err != nil {
				return nil, err
			}
			src.domainID = &d.ID
		}
		changes["domain"] = p.Domain
	}
	if p.SetName {
		src.Name, changes["name"] = *p.Name, *p.Name
	}
	if p.SetDescription {
		src.Description, changes["description"] = p.Description, p.Description
	}
	if p.SetConfig {
		config = p.Config
	}
	if config == nil {
		config = map[string]any{}
	}
	// config_patch 僅取代指定頂層鍵，null 移除欄位，省略的內聯規格與進階選項沿用原值。
	for key, value := range p.ConfigPatch {
		if value == nil {
			delete(config, key)
		} else {
			config[key] = value
		}
	}
	if p.SetCredential {
		src.CredentialRef, changes["credential_ref"] = p.CredentialRef, p.CredentialRef
	}
	if p.SetInterval {
		src.SyncIntervalMinutes, changes["sync_interval_minutes"] = p.SyncIntervalMinutes, p.SyncIntervalMinutes
	}
	if p.SetStatus {
		src.Status, changes["status"] = *p.Status, *p.Status
	}
	if err := validateSource(src.Kind, config, src.CredentialRef); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx,
		`UPDATE data_source SET name = $2, description = $3, domain_id = $4, config = $5, credential_ref = $6,
		        sync_interval_minutes = $7, status = $8, updated_at = now() WHERE id = $1`,
		src.ID, src.Name, src.Description, src.domainID, config, src.CredentialRef, src.SyncIntervalMinutes, src.Status); err != nil {
		return nil, err
	}
	if err := audit(ctx, tx, actor, "update", "data_source", &src.ID, changes); err != nil {
		return nil, err
	}
	return s.GetSource(ctx, tx, code)
}

// DeleteSource 刪除數據源及其數據集；仍有術語綁定時返回 409。
func (s *Service) DeleteSource(ctx context.Context, tx pgx.Tx, actor domain.Principal, code string) error {
	src, err := s.GetSource(ctx, tx, code)
	if err != nil {
		return err
	}
	var bound int
	if err := tx.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM field_binding b JOIN dataset_field f ON f.id = b.field_id JOIN dataset d ON d.id = f.dataset_id WHERE d.data_source_id = $1)
	  + (SELECT count(*) FROM value_mapping v JOIN dataset_field f ON f.id = v.field_id JOIN dataset d ON d.id = f.dataset_id WHERE d.data_source_id = $1)`,
		src.ID).Scan(&bound); err != nil {
		return err
	}
	if bound > 0 {
		return domain.Conflict("數據源下仍有 %d 條術語綁定，請先刪除綁定或改為 inactive", bound)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM dataset WHERE data_source_id = $1`, src.ID); err != nil { // 字段級聯刪除
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM data_source WHERE id = $1`, src.ID); err != nil {
		return err
	}
	return audit(ctx, tx, actor, "delete", "data_source", &src.ID, map[string]any{"code": code})
}

// ---------------- 連通性與同步 ----------------

// TestConnection 測試連通性；錯誤不拋出，而是脫敏後放在結果中。
func (s *Service) TestConnection(ctx context.Context, src *DataSourceOut) *ConnectionTestOut {
	b, err := connectors.Build(src.Kind, src.configRaw, src.CredentialRef)
	var info map[string]any
	if err == nil {
		info, err = b.Connector.Test(ctx)
	}
	if err != nil {
		var secrets []string
		if b != nil {
			secrets = b.Secrets
		}
		msg := connectors.Redact(err.Error(), secrets...)
		return &ConnectionTestOut{OK: false, Info: map[string]any{}, Error: &msg}
	}
	return &ConnectionTestOut{OK: true, Info: info}
}

// SyncSource 讀取物理數據源元數據並寫入平台。先完成網絡讀取再開事務，避免長事務；
// 失敗不返回錯誤，而是記錄為 status=failed 的同步記錄（信息已脫敏）。actor 為 nil 表示定時任務。
func (s *Service) SyncSource(ctx context.Context, pool *pgxpool.Pool, actor *domain.Principal, code string, dryRun bool) (*SyncRunOut, error) {
	var src *DataSourceOut
	if err := store.InTx(ctx, pool, func(tx pgx.Tx) (err error) {
		src, err = s.GetSource(ctx, tx, code)
		return err
	}); err != nil {
		return nil, err
	}
	started := time.Now().UTC()
	var specs []connectors.DatasetSpec
	b, err := connectors.Build(src.Kind, src.configRaw, src.CredentialRef)
	if err == nil {
		specs, err = b.Connector.Introspect(ctx)
	}
	var secrets []string
	if b != nil {
		secrets = b.Secrets
	}
	triggeredBy := "scheduler"
	if actor != nil {
		triggeredBy = actor.Name
	}

	var out *SyncRunOut
	txErr := store.InTx(ctx, pool, func(tx pgx.Tx) error {
		// 同一數據源串行同步
		if _, err := tx.Exec(ctx, `SELECT 1 FROM data_source WHERE id = $1 FOR UPDATE`, src.ID); err != nil {
			return err
		}
		status, stats := "success", map[string]any{}
		var errMsg *string
		if err != nil {
			status = "failed"
			errMsg = ptr(truncate(connectors.Redact(err.Error(), secrets...), 4000))
		} else {
			sp, spErr := tx.Begin(ctx)
			if spErr != nil {
				return spErr
			}
			applied, applyErr := s.applySpecs(ctx, sp, src, specs)
			if applyErr != nil || dryRun {
				_ = sp.Rollback(ctx)
			} else if cErr := sp.Commit(ctx); cErr != nil {
				return cErr
			}
			if applyErr != nil {
				var ce *connectors.Error
				if !errors.As(applyErr, &ce) {
					slog.Error("sync apply failed", "source", code, "err", applyErr)
				}
				status, errMsg = "failed", ptr(truncate(connectors.Redact(applyErr.Error(), secrets...), 4000))
			} else {
				stats = applied
			}
		}
		finished := time.Now().UTC()
		run := &SyncRunOut{DataSource: code, Status: status, DryRun: dryRun, Stats: stats, Error: errMsg,
			TriggeredBy: &triggeredBy, StartedAt: started, FinishedAt: &finished}
		if err := tx.QueryRow(ctx,
			`INSERT INTO sync_run (data_source_id, status, dry_run, stats, error, triggered_by, started_at, finished_at)
			 VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id`,
			src.ID, status, dryRun, stats, errMsg, triggeredBy, started, finished).Scan(&run.ID); err != nil {
			return err
		}
		if !dryRun {
			if _, err := tx.Exec(ctx, `UPDATE data_source SET last_sync_at = $2, last_sync_status = $3 WHERE id = $1`,
				src.ID, finished, status); err != nil {
				return err
			}
		}
		if actor != nil {
			if err := audit(ctx, tx, *actor, "sync", "data_source", &src.ID,
				map[string]any{"dry_run": dryRun, "status": status}); err != nil {
				return err
			}
		}
		out = run
		return nil
	})
	return out, txErr
}

// truncate 截斷過長的錯誤信息。
func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// existingDataset 是同步比對用的數據集快照。
type existingDataset struct {
	id              int64
	kind, syncState string
	description     *string
	props           map[string]any
	fields          map[string]*existingField
	fieldIDs        []int64
}

// existingField 是同步比對用的字段快照。
type existingField struct {
	id                  int64
	dataType, jsonPath  *string
	description         *string
	location, syncState string
	required            bool
	ordinal             *int
	props               map[string]any
}

// canonical 把 JSON 值序列化為穩定字符串，用於比較（鍵排序、數字統一）。
func canonical(v any) string {
	raw, _ := json.Marshal(v)
	var back any
	_ = json.Unmarshal(raw, &back)
	raw, _ = json.Marshal(back)
	return string(raw)
}

// eqStr 比較兩個可空字符串。
func eqStr(a, b *string) bool { return (a == nil && b == nil) || (a != nil && b != nil && *a == *b) }

// eqInt 比較兩個可空整數。
func eqInt(a, b *int) bool { return (a == nil && b == nil) || (a != nil && b != nil && *a == *b) }

// applySpecs 冪等地把元數據寫入平台：新增 / 更新 / 恢復 / 標記消失，並觸發相關術語重建索引。
func (s *Service) applySpecs(ctx context.Context, tx pgx.Tx, src *DataSourceOut, specs []connectors.DatasetSpec) (map[string]any, error) {
	now := time.Now().UTC()
	counts := map[string]int{}
	existing := map[string]*existingDataset{}
	rows, err := tx.Query(ctx, `SELECT id, schema_name, table_name, kind, description, props, sync_state
		FROM dataset WHERE data_source_id = $1`, src.ID)
	if err != nil {
		return nil, err
	}
	byID := map[int64]*existingDataset{}
	for rows.Next() {
		d := &existingDataset{fields: map[string]*existingField{}}
		var schema *string
		var table string
		if err := rows.Scan(&d.id, &schema, &table, &d.kind, &d.description, &d.props, &d.syncState); err != nil {
			rows.Close()
			return nil, err
		}
		existing[connectors.DatasetSpec{Name: table, Schema: schema}.Key()] = d
		byID[d.id] = d
	}
	rows.Close()
	if len(byID) > 0 {
		ids := make([]int64, 0, len(byID))
		for id := range byID {
			ids = append(ids, id)
		}
		frows, err := tx.Query(ctx, `SELECT id, dataset_id, name, data_type, description, location, json_path, required,
			ordinal, props, sync_state FROM dataset_field WHERE dataset_id = ANY($1)`, ids)
		if err != nil {
			return nil, err
		}
		for frows.Next() {
			f := &existingField{}
			var dsID int64
			var name string
			if err := frows.Scan(&f.id, &dsID, &name, &f.dataType, &f.description, &f.location, &f.jsonPath,
				&f.required, &f.ordinal, &f.props, &f.syncState); err != nil {
				frows.Close()
				return nil, err
			}
			byID[dsID].fields[name] = f
			byID[dsID].fieldIDs = append(byID[dsID].fieldIDs, f.id)
		}
		frows.Close()
	}

	var changes []map[string]any
	seen := map[string]bool{}
	changed := map[int64]bool{} // 狀態發生變化的字段，相關術語需重建索引
	for _, spec := range specs {
		key := spec.Key()
		if seen[key] {
			schema := "None"
			if spec.Schema != nil {
				schema = *spec.Schema
			}
			return nil, connectors.Errorf("數據源返回了重複的數據集：%s.%s", schema, spec.Name)
		}
		seen[key] = true
		if spec.Props == nil {
			spec.Props = map[string]any{}
		}
		d := existing[key]
		if d == nil {
			d = &existingDataset{fields: map[string]*existingField{}}
			if err := tx.QueryRow(ctx,
				`INSERT INTO dataset (data_source_id, schema_name, table_name, kind, description, props, domain_id, synced_at)
				 VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id`,
				src.ID, spec.Schema, spec.Name, spec.Kind, spec.Description, spec.Props, src.domainID, now).Scan(&d.id); err != nil {
				return nil, err
			}
			counts["datasets_added"]++
		} else {
			if d.syncState == "missing" {
				counts["datasets_restored"]++
				for _, fid := range d.fieldIDs {
					changed[fid] = true
				}
			}
			dirty := d.kind != spec.Kind || canonical(d.props) != canonical(spec.Props)
			desc := d.description
			if spec.Description != nil && !eqStr(d.description, spec.Description) {
				desc, dirty = spec.Description, true
			}
			if dirty {
				counts["datasets_updated"]++
			}
			if _, err := tx.Exec(ctx,
				`UPDATE dataset SET kind = $2, props = $3, description = $4, sync_state = 'active', synced_at = $5,
				        updated_at = now() WHERE id = $1`, d.id, spec.Kind, spec.Props, desc, now); err != nil {
				return nil, err
			}
		}

		delta, err := recordSchema(ctx, tx, d.id, spec)
		if err != nil {
			return nil, err
		}
		if delta != nil {
			changes = append(changes, delta)
		}
		seenFields := map[string]bool{}
		for _, fs := range spec.Fields {
			seenFields[fs.Name] = true
			if fs.Props == nil {
				fs.Props = map[string]any{}
			}
			f := d.fields[fs.Name]
			if f == nil {
				if _, err := tx.Exec(ctx,
					`INSERT INTO dataset_field (dataset_id, name, description, data_type, location, json_path, required, ordinal, props)
					 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
					d.id, fs.Name, fs.Description, fs.DataType, fs.Location, fs.JSONPath, fs.Required, fs.Ordinal, fs.Props); err != nil {
					return nil, err
				}
				counts["fields_added"]++
				continue
			}
			if !eqStr(f.dataType, fs.DataType) || f.required != fs.Required || f.location != fs.Location || !eqStr(f.jsonPath, fs.JSONPath) {
				changed[f.id] = true
			}
			restored := f.syncState == "missing"
			if restored {
				counts["fields_restored"]++
				changed[f.id] = true
			}
			dirty := !eqStr(f.dataType, fs.DataType) || f.location != fs.Location || !eqStr(f.jsonPath, fs.JSONPath) ||
				f.required != fs.Required || !eqInt(f.ordinal, fs.Ordinal) || canonical(f.props) != canonical(fs.Props)
			desc := f.description
			if fs.Description != nil && !eqStr(f.description, fs.Description) {
				desc, dirty = fs.Description, true
			}
			if dirty {
				counts["fields_updated"]++
			}
			if dirty || restored {
				if _, err := tx.Exec(ctx,
					`UPDATE dataset_field SET data_type = $2, description = $3, location = $4, json_path = $5, required = $6,
					        ordinal = $7, props = $8, sync_state = 'active' WHERE id = $1`,
					f.id, fs.DataType, desc, fs.Location, fs.JSONPath, fs.Required, fs.Ordinal, fs.Props); err != nil {
					return nil, err
				}
			}
		}
		for name, f := range d.fields {
			if !seenFields[name] && f.syncState != "missing" {
				if _, err := tx.Exec(ctx, `UPDATE dataset_field SET sync_state = 'missing' WHERE id = $1`, f.id); err != nil {
					return nil, err
				}
				counts["fields_missing"]++
				changed[f.id] = true
			}
		}
	}
	for key, d := range existing {
		if !seen[key] && d.syncState != "missing" {
			if _, err := tx.Exec(ctx, `UPDATE dataset SET sync_state = 'missing', updated_at = now() WHERE id = $1`, d.id); err != nil {
				return nil, err
			}
			counts["datasets_missing"]++
			for _, fid := range d.fieldIDs {
				changed[fid] = true
			}
		}
	}
	if len(changed) > 0 {
		ids := make([]int64, 0, len(changed))
		for id := range changed {
			ids = append(ids, id)
		}
		for _, table := range []string{"field_binding", "value_mapping"} {
			if _, err := tx.Exec(ctx, "UPDATE "+table+" SET verification_state='stale' WHERE field_id=ANY($1)", ids); err != nil {
				return nil, err
			}
		}
		trows, err := tx.Query(ctx, `SELECT term_id FROM field_binding WHERE field_id = ANY($1)
			UNION SELECT term_id FROM value_mapping WHERE field_id = ANY($1)`, ids)
		if err != nil {
			return nil, err
		}
		termIDs, err := pgx.CollectRows(trows, pgx.RowTo[int64])
		if err != nil {
			return nil, err
		}
		for _, tid := range termIDs {
			if err := enqueueTerm(ctx, tx, tid); err != nil {
				return nil, err
			}
		}
	}
	broken, err := brokenBindings(ctx, tx, src.ID)
	if err != nil {
		return nil, err
	}
	stats := map[string]any{"datasets_total": len(specs), "broken_bindings": broken, "schema_changes": changes}
	for _, k := range []string{"datasets_added", "datasets_updated", "datasets_missing", "datasets_restored",
		"fields_added", "fields_updated", "fields_missing", "fields_restored"} {
		stats[k] = counts[k]
	}
	return stats, nil
}

// brokenBindings 列出指向已消失字段 / 數據集的綁定（字段綁定在前，值映射在後）。
func brokenBindings(ctx context.Context, tx pgx.Tx, sourceID int64) ([]BrokenBinding, error) {
	q := func(table, kind string) string {
		return fmt.Sprintf(`SELECT '%s', b.id, b.term_id, dm.code || '/' || t.code,
			src.code || ':' || concat_ws('.', nullif(d.schema_name, ''), d.table_name), f.name, d.sync_state
			FROM %s b JOIN dataset_field f ON f.id = b.field_id JOIN dataset d ON d.id = f.dataset_id
			JOIN data_source src ON src.id = d.data_source_id JOIN term t ON t.id = b.term_id
			JOIN business_domain dm ON dm.id = t.domain_id
			WHERE d.data_source_id = $1 AND (f.sync_state = 'missing' OR d.sync_state = 'missing')`, kind, table)
	}
	rows, err := tx.Query(ctx, `SELECT * FROM (`+q("field_binding", "field_binding")+` UNION ALL `+
		q("value_mapping", "value_mapping")+`) x ORDER BY 1, 2`, sourceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BrokenBinding{}
	for rows.Next() {
		var b BrokenBinding
		var state string
		if err := rows.Scan(&b.Kind, &b.ID, &b.TermID, &b.Term, &b.Dataset, &b.Field, &state); err != nil {
			return nil, err
		}
		b.Reason = "字段已消失"
		if state == "missing" {
			b.Reason = "數據集已消失"
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// SourceHealth 統計有效 / 消失的數據集與字段，並列出失效綁定。
func (s *Service) SourceHealth(ctx context.Context, tx pgx.Tx, code string) (*DataSourceHealth, error) {
	src, err := s.GetSource(ctx, tx, code)
	if err != nil {
		return nil, err
	}
	h := &DataSourceHealth{DataSource: code}
	if err := tx.QueryRow(ctx, `SELECT
		count(*) FILTER (WHERE sync_state = 'active'), count(*) FILTER (WHERE sync_state = 'missing'),
		(SELECT count(*) FROM dataset_field f JOIN dataset d ON d.id = f.dataset_id
		  WHERE d.data_source_id = $1 AND f.sync_state = 'missing')
		FROM dataset WHERE data_source_id = $1`, src.ID).Scan(&h.DatasetsActive, &h.DatasetsMissing, &h.FieldsMissing); err != nil {
		return nil, err
	}
	h.StaleBindings, h.AffectedTerms, err = sourceDrift(ctx, tx, src.ID)
	if err != nil {
		return nil, err
	}
	h.BrokenBindings, err = brokenBindings(ctx, tx, src.ID)
	return h, err
}

// ListRuns 最近的同步記錄（id 倒序）。
func (s *Service) ListRuns(ctx context.Context, tx pgx.Tx, code string, limit int) ([]*SyncRunOut, error) {
	src, err := s.GetSource(ctx, tx, code)
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT id, status, dry_run, stats, error, triggered_by, started_at, finished_at
		FROM sync_run WHERE data_source_id = $1 ORDER BY id DESC LIMIT $2`, src.ID, limit)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (*SyncRunOut, error) {
		run := &SyncRunOut{DataSource: code}
		err := r.Scan(&run.ID, &run.Status, &run.DryRun, &run.Stats, &run.Error, &run.TriggeredBy, &run.StartedAt, &run.FinishedAt)
		run.StartedAt = run.StartedAt.UTC()
		if run.FinishedAt != nil {
			t := run.FinishedAt.UTC()
			run.FinishedAt = &t
		}
		if run.Stats == nil {
			run.Stats = map[string]any{}
		}
		return run, err
	})
	if out == nil {
		out = []*SyncRunOut{}
	}
	return out, err
}

// DueSources 返回設置了定時同步且已到期的有效數據源編碼。
func DueSources(ctx context.Context, pool *pgxpool.Pool) ([]string, error) {
	rows, err := pool.Query(ctx, `SELECT code FROM data_source
		WHERE status = 'active' AND sync_interval_minutes IS NOT NULL
		  AND (last_sync_at IS NULL OR last_sync_at + make_interval(mins => sync_interval_minutes) <= now())
		ORDER BY id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}
