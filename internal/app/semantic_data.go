package app

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/cjw331819353-ux/SemNexus/internal/retrieval"
	"github.com/cjw331819353-ux/SemNexus/internal/store"
)

// searchScope 分開保存使用者指定域和含公共域的召回範圍，只有後者包含自動加入的公共域。
type searchScope struct {
	retrieval.Filter
	Requested   []int64
	BoostDomain int64
	Version     int64
}

// scope 驗證域與數據集引用，並取得此次語義請求共用的已提交詞典版本。
func (s *Service) scope(ctx context.Context, tx pgx.Tx, codes []string, dataset, release string) (searchScope, error) {
	var f searchScope
	var err error
	if release != "" {
		if release == "current" && len(codes) == 1 {
			release = codes[0] + "@current"
		}
		f.ReleaseID, err = s.releaseID(ctx, tx, release)
		f.Version = -f.ReleaseID // 獨立的向量快取空間
	} else {
		err = tx.QueryRow(ctx, "SELECT version FROM lexicon_state WHERE id=1").Scan(&f.Version)
	}
	if err != nil {
		return f, err
	}
	for _, code := range codes {
		d, err := s.GetDomain(ctx, tx, code)
		if err != nil {
			return f, err
		}
		if !slices.Contains(f.Requested, d.ID) {
			f.Requested = append(f.Requested, d.ID)
		}
	}
	f.DomainIDs = slices.Clone(f.Requested)
	if len(codes) > 0 {
		var common int64
		err := tx.QueryRow(ctx, "SELECT id FROM business_domain WHERE code=$1", s.Config.Search.CommonDomain).Scan(&common)
		if err != nil && !store.IsNoRows(err) {
			return f, err
		}
		if err == nil && !slices.Contains(f.Requested, common) {
			f.DomainIDs = append(f.DomainIDs, common)
			f.BoostDomain = common
		}
	}
	if dataset != "" {
		if f.ReleaseID != 0 {
			f.DatasetRef, err = releaseDataset(ctx, tx, f.ReleaseID, dataset)
		} else {
			f.DatasetID, err = datasetID(ctx, tx, dataset)
		}
	}
	return f, err
}

// datasetID 按數字 id、來源限定名、schema.table 或表名解析；有歧義時列出可用的完整引用。
func datasetID(ctx context.Context, tx pgx.Tx, ref string) (int64, error) {
	if id, err := strconv.ParseInt(ref, 10, 64); err == nil && id >= 0 && ref[0] != '+' {
		err = tx.QueryRow(ctx, "SELECT id FROM dataset WHERE id=$1", id).Scan(&id)
		if store.IsNoRows(err) {
			return 0, domain.NotFound("數據集不存在：%s", ref)
		}
		return id, err
	}
	src, name, hasSource := strings.Cut(ref, ":")
	if !hasSource {
		name, src = ref, ""
	}
	var sourceID int64
	if src != "" {
		err := tx.QueryRow(ctx, "SELECT id FROM data_source WHERE code=$1", src).Scan(&sourceID)
		if store.IsNoRows(err) {
			return 0, domain.NotFound("數據源不存在：%s", src)
		}
		if err != nil {
			return 0, err
		}
	}
	schema, table := "", name
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		schema, table = name[:i], name[i+1:]
	}
	// 第一順位為 schema.table，若表名本身有點號，僅在第一順位無候選時採用。
	rows, err := tx.Query(ctx, `SELECT d.id,concat_ws(':',src.code,concat_ws('.',nullif(d.schema_name,''),d.table_name)),
		d.table_name=$2 AND ($3='' OR d.schema_name=$3) AS preferred
		FROM dataset d LEFT JOIN data_source src ON src.id=d.data_source_id
		WHERE ($1::bigint=0 OR d.data_source_id=$1) AND
		((d.table_name=$2 AND ($3='' OR d.schema_name=$3)) OR ($3<>'' AND d.table_name=$4))
		ORDER BY preferred DESC,2`, sourceID, table, schema, name)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var id int64
	var refs []string
	preferred := false
	for rows.Next() {
		var candidateID int64
		var label string
		var first bool
		if err := rows.Scan(&candidateID, &label, &first); err != nil {
			return 0, err
		}
		if preferred && !first {
			continue
		}
		id, preferred = candidateID, first
		refs = append(refs, label)
	}
	if err = rows.Err(); err != nil {
		return 0, err
	}
	if len(refs) == 0 {
		return 0, domain.NotFound("數據集不存在：%s", ref)
	}
	if len(refs) > 1 {
		return 0, domain.Conflict("數據集引用不唯一：%s，請使用 source:schema.table（候選：%s）", ref, strings.Join(refs, "、"))
	}
	return id, nil
}

// brief 為查詢公開的術語摘要。搜尋略去空字段，歸一化的完整模型則保留 null。
type brief struct {
	Validity   *string `json:"validity,omitempty"`
	Spec       any     `json:"spec,omitempty"`
	ID         *int64  `json:"id"`
	Code       string  `json:"code"`
	Name       string  `json:"name"`
	Type       string  `json:"type"`
	Domain     *string `json:"domain"`
	Subject    *string `json:"subject"`
	Definition *string `json:"definition"`
}

// searchFields 略去搜尋響應內的空欄位，歸一化則直接輸出完整的 brief。
func (b brief) searchFields() map[string]any {
	out := map[string]any{"id": b.ID, "code": b.Code, "name": b.Name, "type": b.Type, "domain": b.Domain}
	if b.Validity != nil {
		out["validity"] = *b.Validity
	}
	if b.Spec != nil {
		out["spec"] = b.Spec
	}
	if b.Subject != nil {
		out["subject"] = b.Subject
	}
	if b.Definition != nil {
		out["definition"] = b.Definition
	}
	return out
}

// briefs 一次批量讀取仍已發布的候選，避免從舊詞典快照返回已下架的術語。
func (m *modelReader) briefs(ids []int64) (map[int64]brief, error) {
	out := map[int64]brief{}
	if len(ids) == 0 {
		return out, nil
	}
	specs, err := m.specSummaries(ids)
	if err != nil {
		return nil, err
	}
	query := `SELECT t.id,t.code,t.name,t.term_type,d.code,s.path,t.definition,CASE WHEN current_date<t.valid_from THEN '自 '||to_char(t.valid_from,'YYYY-MM-DD')||' 起生效' WHEN current_date>t.valid_to THEN '已於 '||to_char(t.valid_to,'YYYY-MM-DD')||' 到期' END
		FROM term t JOIN business_domain d ON d.id=t.domain_id LEFT JOIN subject_area s ON s.id=t.subject_id
		WHERE t.id=ANY($1) AND t.status='published'`
	args := []any{ids}
	if m.release != 0 {
		query = `SELECT id,snapshot#>>'{term,code}',name,term_type,snapshot#>>'{term,domain}',subject_path,snapshot#>>'{term,definition}',CASE WHEN current_date<(snapshot#>>'{term,valid_from}')::date THEN '自 '||(snapshot#>>'{term,valid_from}')||' 起生效' WHEN current_date>(snapshot#>>'{term,valid_to}')::date THEN '已於 '||(snapshot#>>'{term,valid_to}')||' 到期' END
			FROM release_term WHERE id=ANY($1) AND release_id=$2 AND status='published'`
		args = append(args, m.release)
	}
	rows, err := m.tx.Query(m.ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var b brief
		if err := rows.Scan(&b.ID, &b.Code, &b.Name, &b.Type, &b.Domain, &b.Subject, &b.Definition, &b.Validity); err != nil {
			return nil, err
		}
		b.Spec = specs[*b.ID]
		out[*b.ID] = b
	}
	return out, rows.Err()
}

// bindingJSON 保留資料庫中的 JSON 數值精度，包含舊手工數據集和 API 目標的全部公開字段。
type bindingJSON map[string]json.RawMessage
type bindingSet struct {
	Fields []bindingJSON
	Values []bindingJSON
}

// bindings 僅展開有效數據集和有效字段，主綁定優先。搜尋略去頂層 null，歸一化保留完整模型。
func bindings(ctx context.Context, tx pgx.Tx, ids []int64, dataset int64, keepNull bool) (map[int64]bindingSet, error) {
	out := make(map[int64]bindingSet, len(ids))
	for _, id := range ids {
		out[id] = bindingSet{[]bindingJSON{}, []bindingJSON{}}
	}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := tx.Query(ctx, `WITH b AS (
		SELECT term_id,field_id,id,true AS is_field,is_primary,priority,jsonb_build_object('role',role,
			'expression',expression,'filter',filter_expr,'is_primary',is_primary,'priority',priority,'verification_state',verification_state,'verified_at',verified_at,'evidence_id',evidence_id) AS extra
			FROM field_binding WHERE term_id=ANY($1)
		UNION ALL SELECT term_id,field_id,id,false,false,0,jsonb_build_object('operator',operator,
			'values',match_values,'display',display,'verification_state',verification_state,'verified_at',verified_at,'evidence_id',evidence_id) FROM value_mapping WHERE term_id=ANY($1)
	)
	SELECT b.term_id,b.is_field,b.extra || jsonb_build_object('id',b.id,'term_id',b.term_id,
		'dataset',q.name,'dataset_ref',concat_ws(':',src.code,q.name),'data_source',src.code,
		'dataset_kind',d.kind,'field',f.name,'location',f.location,'json_path',f.json_path,'data_type',f.data_type,
		'api',CASE WHEN d.kind='api' THEN jsonb_strip_nulls(jsonb_build_object('method',nullif(d.props->>'method',''),
			'path',nullif(d.props->>'path',''),'base_url',nullif(d.props->>'base_url',''),'auth',d.props->'auth',
			'auth_mode',d.props->'auth_mode',
			'request_content_type',d.props->'request_content_type','response_types',d.props->'response_types')) END)
	FROM b JOIN dataset_field f ON f.id=b.field_id JOIN dataset d ON d.id=f.dataset_id
	LEFT JOIN data_source src ON src.id=d.data_source_id
	CROSS JOIN LATERAL (SELECT concat_ws('.',nullif(d.schema_name,''),d.table_name) AS name) q
	WHERE d.sync_state='active' AND f.sync_state='active' AND ($2::bigint=0 OR d.id=$2)
	ORDER BY b.priority DESC,b.is_primary DESC,b.id`, ids, dataset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var field bool
		var data bindingJSON
		if err := rows.Scan(&id, &field, &data); err != nil {
			return nil, err
		}
		if !keepNull {
			for key, raw := range data {
				if string(raw) == "null" {
					delete(data, key)
				}
			}
		}
		b := out[id]
		if field {
			b.Fields = append(b.Fields, data)
		} else {
			b.Values = append(b.Values, data)
		}
		out[id] = b
	}
	return out, rows.Err()
}

// logQuery 將公開的請求與反饋所需的精簡結果記在同一個事務中。
func logQuery(ctx context.Context, tx pgx.Tx, actor domain.Principal, kind, query string, req, result any, start time.Time) (map[string]any, error) {
	id := uuid.New()
	took := time.Since(start).Milliseconds()
	_, err := tx.Exec(ctx, `INSERT INTO query_log(id,kind,query,request,response,took_ms,principal) VALUES ($1,$2,$3,$4,$5,$6,$7)`,
		id, kind, query, req, result, took, actor.Name)
	return map[string]any{"query_id": id, "took_ms": took}, err
}
