package app

import (
	"bytes"
	"context"
	"encoding/json"
	"time"

	"github.com/cjw331819353-ux/SemNexus/internal/connectors"
	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/jackc/pgx/v5"
)

// Evidence 保存有範圍與觀察時間的驗證結果，每次執行都追加獨立紀錄。
type Evidence struct {
	ID        int64          `json:"id"`
	Type      string         `json:"evidence_type"`
	Kind      string         `json:"subject_kind"`
	Subject   int64          `json:"subject_id"`
	Version   *int           `json:"subject_version"`
	State     string         `json:"state"`
	Scope     map[string]any `json:"scope"`
	Result    map[string]any `json:"result"`
	Hash      string         `json:"content_hash"`
	Actor     string         `json:"produced_by"`
	At        time.Time      `json:"produced_at"`
	ExpiresAt *time.Time     `json:"expires_at"`
}

// UnmarshalJSON 保留歷史證據中期望值、實測值與群組數字的精度，讓重讀與初次執行一致。
func (e *Evidence) UnmarshalJSON(raw []byte) error {
	type storedEvidence Evidence
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	return d.Decode((*storedEvidence)(e))
}

// recordEvidence 在同一事務中寫入結果與範圍的摘要，供查詢與最新狀態共同引用。
func recordEvidence(ctx context.Context, tx pgx.Tx, p domain.Principal, e *Evidence) error {
	h, err := domain.CanonicalHash(map[string]any{"type": e.Type, "subject_kind": e.Kind, "subject": e.Subject, "scope": e.Scope, "result": e.Result, "state": e.State})
	if err != nil {
		return err
	}
	e.Hash = h
	e.Actor = p.Name
	return tx.QueryRow(ctx, `INSERT INTO semantic_evidence(evidence_type,subject_kind,subject_id,subject_version,state,scope,result,content_hash,produced_by,expires_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING id,produced_at`, e.Type, e.Kind, e.Subject, e.Version, e.State, e.Scope, e.Result, e.Hash, e.Actor, e.ExpiresAt).Scan(&e.ID, &e.At)
}

// EvidenceHistory 依對象索引讀取不可變的證據，顯示最近一次觀察在前。
func (s *Service) EvidenceHistory(ctx context.Context, tx pgx.Tx, kind string, id int64) ([]*Evidence, error) {
	if !domain.RequestPrincipal(ctx).Has("reviewer") && (kind == "field_binding" || kind == "value_mapping") {
		var restricted bool
		err := tx.QueryRow(ctx, `WITH subject(id) AS(SELECT term_id FROM field_binding WHERE id=$2 AND $1::text='field_binding' UNION SELECT $2 WHERE $1::text='value_mapping') SELECT EXISTS(SELECT FROM attribute_def a WHERE a.sensitivity='restricted' AND (a.term_id IN(SELECT id FROM subject) OR a.term_id IN(SELECT to_term_id FROM term_relation WHERE from_term_id IN(SELECT id FROM subject) AND rel_type='value_of')))`, kind, id).Scan(&restricted)
		if err != nil {
			return nil, err
		}
		if restricted {
			return nil, domain.Forbidden("受限屬性的取值證據需要 reviewer 權限")
		}
	}
	actor := domain.RequestPrincipal(ctx)
	rows, err := tx.Query(ctx, "SELECT to_jsonb(e) FROM semantic_evidence e WHERE subject_kind=$1 AND subject_id=$2 AND (evidence_type NOT IN('metric_query','metric_baseline_check') OR produced_by=$3 OR $4) ORDER BY id DESC", kind, id, actor.Name, actor.Has("reviewer"))
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[*Evidence])
	if out == nil {
		out = []*Evidence{}
	}
	return out, err
}

// MetricBaseline 將人工基準綁定到明確的指標版本，保留每次登記的作者與內容摘要。
func (s *Service) MetricBaseline(ctx context.Context, tx pgx.Tx, p domain.Principal, ref string, scope map[string]any, expected, tolerance json.Number) (*Evidence, error) {
	id, err := s.ResolveTermRef(ctx, tx, ref, "metric")
	if err != nil {
		return nil, err
	}
	t, err := s.GetTerm(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if release, ok := scope["release"].(string); ok && release != "" {
		rid, err := s.termReleaseID(ctx, tx, release, ref)
		if err != nil {
			return nil, err
		}
		t, err = s.newModelReader(ctx, tx, rid).term(id)
		if err != nil {
			return nil, err
		}
		var pinned string
		if err = tx.QueryRow(ctx, "SELECT d.code||'@'||r.tag FROM semantic_release r JOIN business_domain d ON d.id=r.domain_id WHERE r.id=$1", rid).Scan(&pinned); err != nil {
			return nil, err
		}
		scope["release"] = pinned
	}
	e := &Evidence{Type: "metric_baseline", Kind: "metric", Subject: id, Version: &t.Version, State: "recorded", Scope: scope, Result: map[string]any{"expected": expected, "tolerance": tolerance}}
	return e, recordEvidence(ctx, tx, p, e)
}

// profileTarget 是目錄內的權威物理欄位及其所屬數據源。
type profileTarget struct {
	Dataset                            int64
	Source, Kind, Schema, Table, Field string
}

// joinProfileTarget 優先選實體主表與主綁定；無欄位、同順位候選或自訂運算式不參與原始列統計。
func joinProfileTarget(ctx context.Context, tx pgx.Tx, entity, attr int64) (*profileTarget, error) {
	rows, err := tx.Query(ctx, `SELECT d.id,coalesce(src.code,''),coalesce(src.kind,''),coalesce(d.schema_name,''),d.table_name,f.name,b.is_primary,b.priority
 FROM field_binding b JOIN dataset_field f ON f.id=b.field_id JOIN dataset d ON d.id=f.dataset_id LEFT JOIN data_source src ON src.id=d.data_source_id LEFT JOIN entity_def e ON e.term_id=$1
 WHERE b.term_id=$2 AND (e.primary_dataset_id IS NULL OR d.id=e.primary_dataset_id) AND d.sync_state='active' AND f.sync_state='active' AND b.expression IS NULL AND b.filter_expr IS NULL
 ORDER BY b.priority DESC,b.is_primary DESC,d.id,f.id LIMIT 2`, entity, attr)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var top *profileTarget
	var primary bool
	var rank int
	for rows.Next() {
		v := &profileTarget{}
		var isPrimary bool
		var priority int
		if err := rows.Scan(&v.Dataset, &v.Source, &v.Kind, &v.Schema, &v.Table, &v.Field, &isPrimary, &priority); err != nil {
			return nil, err
		}
		if top == nil {
			top = v
			primary = isPrimary
			rank = priority
		} else if rank == priority && primary == isPrimary && (v.Dataset != top.Dataset || v.Field != top.Field) {
			return nil, nil
		}
	}
	return top, rows.Err()
}

// relationResult 解析同一 SQL 數據源上的成對實體鍵。沒有足夠樣本或有效綁定時記錄實際限制。
func (s *Service) relationResult(ctx context.Context, tx pgx.Tx, row *entityRelRow, e *Evidence) (string, error) {
	var from, to connectors.DatasetRef
	var source string
	for _, key := range row.JoinKeys {
		a, err := joinProfileTarget(ctx, tx, row.From, key["from"])
		if err != nil {
			return "", err
		}
		b, err := joinProfileTarget(ctx, tx, row.To, key["to"])
		if err != nil {
			return "", err
		}
		if a == nil || b == nil {
			e.Result["reason"] = "關聯鍵缺少唯一有效的物理綁定"
			return "unverified", nil
		}
		if a.Kind != "sql" || b.Kind != "sql" || a.Source != b.Source {
			e.State = "unsupported"
			e.Result["reason"] = "僅支援同一 SQL 數據源的兩端"
			return "unverified", nil
		}
		if source == "" {
			source = a.Source
			from.Schema = a.Schema
			from.Table = a.Table
			to.Schema = b.Schema
			to.Table = b.Table
		}
		if source != a.Source || from.Schema != a.Schema || from.Table != a.Table || to.Schema != b.Schema || to.Table != b.Table {
			e.Result["reason"] = "複合鍵跨資料集"
			return "unverified", nil
		}
		from.Columns = append(from.Columns, a.Field)
		to.Columns = append(to.Columns, b.Field)
	}
	if source == "" {
		e.Result["reason"] = "尚未指定關聯鍵"
		return "unverified", nil
	}
	src, err := s.GetSource(ctx, tx, source)
	if err != nil {
		return "", err
	}
	built, err := connectors.Build(src.Kind, src.configRaw, src.CredentialRef)
	if err != nil {
		e.Result["reason"] = "無法開啟數據源"
		return "field_mapped", nil
	}
	sqlc := built.Connector.(*connectors.SQLConnector)
	f, r, err := sqlc.ProfileRelation(ctx, from, to)
	if err != nil {
		e.Result["reason"] = connectors.Redact(err.Error(), built.Secrets...)
		return "field_mapped", nil
	}
	e.Result["from"] = f
	e.Result["to"] = r
	e.Scope["source"] = source
	if (row.Cardinality == "many_to_one" || row.Cardinality == "one_to_one") && f.MaxMatches > 1 || (row.Cardinality == "one_to_many" || row.Cardinality == "one_to_one") && r.MaxMatches > 1 {
		e.State = "failed"
		return "rejected", nil
	}
	if f.MaxMatches == 0 || r.MaxMatches == 0 {
		e.Result["reason"] = "未觀察到可匹配的鍵"
		return "field_mapped", nil
	}
	e.State = "passed"
	return "data_verified", nil
}

// VerifyRelation 以關係行鎖讓取樣、證據與最新驗證狀態屬於同一份關係定義。
func (s *Service) VerifyRelation(ctx context.Context, tx pgx.Tx, p domain.Principal, id int64) (*Evidence, error) {
	if _, err := tx.Exec(ctx, "SELECT id FROM entity_relation WHERE id=$1 FOR UPDATE", id); err != nil {
		return nil, err
	}
	row, err := getEntityRelation(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	e := &Evidence{Type: "relation_cardinality", Kind: "entity_relation", Subject: id, State: "inconclusive", Scope: map[string]any{"sample_limit": connectors.ProfileLimit, "cardinality": row.Cardinality, "join_keys": row.JoinKeys}, Result: map[string]any{}}
	state, err := s.relationResult(ctx, tx, row, e)
	if err != nil {
		return nil, err
	}
	if err = recordEvidence(ctx, tx, p, e); err != nil {
		return nil, err
	}
	// 查證沒有足夠樣本時，既有反例仍然成立。
	if row.VerificationState == "rejected" && e.State != "passed" {
		state = "rejected"
	}
	_, err = tx.Exec(ctx, "UPDATE entity_relation SET verification_state=$2,verified_at=$3,evidence_id=$4 WHERE id=$1", id, state, e.At, e.ID)
	return e, err
}
