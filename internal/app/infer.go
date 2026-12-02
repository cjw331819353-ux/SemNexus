package app

import (
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/cjw331819353-ux/SemNexus/internal/connectors"
	"github.com/cjw331819353-ux/SemNexus/internal/domain"
)

// 簡化建模 S2（docs/14 §4）：從同步到的物理元數據推導主鍵、時間錨點、實體形態與關係候選。
// 這一層只讀：不建立術語、不寫證據。抽樣結果直接隨推導回傳，採用建議時（S3）再經
// VerifyRelation 寫入正式證據，避免 GET 請求產生副作用。

// orphanThreshold 是關係建議可標為「建議採用」的最高孤立鍵比例。
const orphanThreshold = 0.05

// inferDataset 是推導所需的數據集物理輪廓。
type inferDataset struct {
	ID         int64
	Ref        string
	Source     string // 數據源編碼
	SourceKind string // sql | openapi
	Dialect    string // mysql | starrocks | oracle | openapi；無法判定時為空，按 MySQL 規則處理
	Schema     string
	Table      string
	Columns    []domain.ColumnMeta
	stamp      string                   // Changes when the connection configuration or the last synchronization changes.
	secrets    []string                 // Used only to redact connector errors before returning inference notes.
	connector  *connectors.SQLConnector // 只在同一 SQL 數據源需要抽樣時建立
}

// ColumnInference 是單個欄位的類型推導結果。
type ColumnInference struct {
	domain.ColumnMeta
	DataType   string `json:"data_type"`
	Confidence string `json:"confidence"`
	KeyLike    bool   `json:"key_like"`
}

// InferQuestion 是推導無法自行決定、需要使用者回答的問題。
type InferQuestion struct {
	Field   string         `json:"field"`
	Prompt  string         `json:"prompt"`
	Options []InferOption  `json:"options"`
	Extra   map[string]any `json:"extra,omitempty"`
}

// InferOption 是問題的一個可選答案。
type InferOption struct {
	Value  string `json:"value"`
	Label  string `json:"label"`
	Reason string `json:"reason,omitempty"`
}

// DatasetInference 是 GET /modeling/datasets/{ref}/inference 的回傳。
type DatasetInference struct {
	Dataset   string             `json:"dataset"`
	DatasetID int64              `json:"dataset_id"`
	Source    string             `json:"source"`
	Dialect   string             `json:"dialect"`
	Columns   []ColumnInference  `json:"columns"`
	Keys      []domain.Candidate `json:"keys"`
	TimeAttrs []domain.Candidate `json:"time_attrs"`
	Shape     domain.EntityShape `json:"shape"`
	Questions []InferQuestion    `json:"questions"`
	Profiled  bool               `json:"profiled"`
	Notes     []string           `json:"notes"`
}

// loadInferDataset 讀取數據集、所屬數據源與有效欄位。ref 接受數據集 id 或 source:schema.table。
// 實作邏輯：先沿用 GetDataset 的引用解析，再補讀 schema / 表名與數據源類型；
// SQL 數據源透過連接器取得方言名稱（不連線），失敗時方言留空並按 MySQL 規則推導類型。
func (s *Service) loadInferDataset(ctx context.Context, tx pgx.Tx, ref string) (*inferDataset, error) {
	ds, err := s.GetDataset(ctx, tx, ref, false)
	if err != nil {
		return nil, err
	}
	out := &inferDataset{ID: ds.ID, Ref: ds.Ref}
	err = tx.QueryRow(ctx, `SELECT coalesce(src.code,''),coalesce(src.kind,''),coalesce(d.schema_name,''),d.table_name
		FROM dataset d LEFT JOIN data_source src ON src.id=d.data_source_id WHERE d.id=$1`, ds.ID).
		Scan(&out.Source, &out.SourceKind, &out.Schema, &out.Table)
	if err != nil {
		return nil, err
	}
	for _, f := range ds.Fields {
		if f.Location != "column" && f.Location != "response" && f.Location != "body" {
			continue // API 的 query / path / header 參數不是數據欄位
		}
		c := domain.ColumnMeta{Name: f.Name, Nullable: !f.Required}
		if f.DataType != nil {
			c.Physical = *f.DataType
		}
		if f.Description != nil {
			c.Comment = *f.Description
		}
		c.PrimaryKey, _ = f.Props["primary_key"].(bool)
		out.Columns = append(out.Columns, c)
	}
	switch out.SourceKind {
	case "openapi":
		out.Dialect = "openapi"
	case "sql":
		if src, err := s.GetSource(ctx, tx, out.Source); err == nil {
			if built, err := connectors.Build(src.Kind, src.configRaw, src.CredentialRef); err == nil {
				if c, ok := built.Connector.(*connectors.SQLConnector); ok {
					out.stamp = fmt.Sprintf("%x/%v", sha256.Sum256(src.configRaw), src.LastSyncAt) + "/" + optional(src.CredentialRef)
					out.secrets = built.Secrets
					out.connector = c
					out.Dialect = c.MetricDialect()
				}
			}
		}
	}
	return out, nil
}

// profileRef 把數據集與欄位轉成連接器的抽樣引用。
func (d *inferDataset) profileRef(cols ...string) connectors.DatasetRef {
	return connectors.DatasetRef{Schema: d.Schema, Table: d.Table, Columns: cols}
}

// InferDataset 推導一個數據集作為業務對象主表時的欄位類型、主鍵、時間候選與實體形態。
// 實作邏輯：
//  1. 每個欄位按方言映射邏輯類型；
//  2. 有主鍵約束直接採用；沒有時取命名候選，profile=true 且為 SQL 數據源時以自連接抽樣
//     （每個樣本鍵在全表最多匹配一行且無空值）確認唯一性，第一個通過者升為高信心；
//  3. 仍無高信心主鍵時產生 key 問題，選項為候選或全部欄位，這是建立業務對象唯一必問的項目；
//  4. 時間候選只列出，不在此提問：同一對象的不同指標可能用不同時間錨點，留到建立指標時再問。
func (s *Service) InferDataset(ctx context.Context, tx pgx.Tx, ref string, profile bool) (*DatasetInference, error) {
	ds, err := s.loadInferDataset(ctx, tx, ref)
	if err != nil {
		return nil, err
	}
	out := &DatasetInference{Dataset: ds.Ref, DatasetID: ds.ID, Source: ds.Source, Dialect: ds.Dialect,
		Columns: []ColumnInference{}, Questions: []InferQuestion{}, Notes: []string{}}
	for _, c := range ds.Columns {
		g := domain.LogicalTypeFor(ds.Dialect, c.Physical)
		out.Columns = append(out.Columns, ColumnInference{ColumnMeta: c, DataType: g.DataType, Confidence: g.Confidence, KeyLike: domain.IsKeyLikeName(c.Name)})
	}
	keys := domain.KeyCandidates(ds.Table, ds.Columns)
	if len(keys) > 0 && keys[0].Source != domain.SourceMetadata && profile {
		if ds.connector == nil {
			out.Notes = append(out.Notes, "數據源不支援抽樣，主鍵候選未經唯一性確認")
		} else {
			out.Profiled = true
			keys = s.confirmUnique(ctx, ds, keys, out)
		}
	}
	out.Keys = keys
	if len(keys) == 0 || keys[0].Confidence != domain.ConfidenceHigh {
		q := InferQuestion{Field: "key", Prompt: "「" + ds.Table + "」以哪個欄位識別一筆記錄？"}
		pool := keys
		if len(pool) == 0 {
			for _, c := range ds.Columns {
				pool = append(pool, domain.Candidate{Columns: []string{c.Name}})
			}
		}
		for _, k := range pool {
			q.Options = append(q.Options, InferOption{Value: k.Columns[0], Label: k.Columns[0], Reason: k.Reason})
		}
		out.Questions = append(out.Questions, q)
	}
	var keyCols []string
	if len(keys) > 0 {
		keyCols = keys[0].Columns
	}
	out.TimeAttrs = domain.TimeCandidates(ds.Dialect, ds.Columns)
	if out.TimeAttrs == nil {
		out.TimeAttrs = []domain.Candidate{}
	}
	out.Shape = domain.GuessEntityShape(ds.Dialect, ds.Table, ds.Columns, keyCols)
	return out, nil
}

// confirmUnique 逐一抽樣命名候選，返回按結果重排的候選：唯一者升為 profile / 高信心並排到最前，
// 不唯一或含空值者降為低信心，抽樣失敗者保持原狀並記錄說明。第一個確認唯一後即停止抽樣。
func (s *Service) confirmUnique(ctx context.Context, ds *inferDataset, keys []domain.Candidate, out *DatasetInference) []domain.Candidate {
	for i := range keys {
		f, _, err := s.sampleKeys(ctx, ds, ds, keys[i].Columns, keys[i].Columns, false)
		if err != nil {
			out.Notes = append(out.Notes, "抽樣 "+keys[i].Columns[0]+" 失敗："+connectors.Redact(err.Error(), ds.secrets...))
			continue
		}
		if f.Rows > 0 && f.Nulls == 0 && f.MaxMatches <= 1 {
			keys[i].Source, keys[i].Confidence, keys[i].Score = domain.SourceProfile, domain.ConfidenceHigh, 1
			keys[i].Reason += "；抽樣確認唯一且無空值"
			c := keys[i]
			return append([]domain.Candidate{c}, slices.Delete(slices.Clone(keys), i, i+1)...)
		}
		keys[i].Confidence = domain.ConfidenceLow
		keys[i].Reason += "；抽樣發現重複或空值"
	}
	return keys
}

// RelationSuggestion 是一條關係建議及其抽樣結果。
type RelationSuggestion struct {
	From        TermRefOut     `json:"from"`
	FromColumn  string         `json:"from_column"`
	To          TermRefOut     `json:"to"`
	ToColumn    string         `json:"to_column"`
	Name        string         `json:"name"`
	Score       float64        `json:"score"`
	Reasons     []string       `json:"reasons"`
	Status      string         `json:"status"`                // recommended | needs_review | unverified
	Cardinality string         `json:"cardinality,omitempty"` // 實測基數；未抽樣時省略
	Profile     map[string]any `json:"profile,omitempty"`
	Existing    *int64         `json:"existing_relation,omitempty"`
}

// RelationSuggestions 是 GET /modeling/entities/{ref}/relation-suggestions 的回傳。
type RelationSuggestions struct {
	Entity      TermRefOut           `json:"entity"`
	Suggestions []RelationSuggestion `json:"suggestions"`
	Profiled    bool                 `json:"profiled"`
	Notes       []string             `json:"notes"`
}

// entityProfile 讀取業務對象的主表輪廓與物理主鍵欄位。
// 主鍵欄位取自 is_key 屬性在主表上的字段綁定；沒有綁定時返回空主鍵，此時該對象不能作為關係目標。
func (s *Service) entityProfile(ctx context.Context, tx pgx.Tx, id int64) (*domain.EntityMeta, *inferDataset, error) {
	def, err := loadEntityDef(ctx, tx, id)
	if err != nil || def == nil || def.PrimaryDataset == nil {
		return nil, nil, err
	}
	ds, err := s.loadInferDataset(ctx, tx, strconv.FormatInt(*def.PrimaryDataset, 10))
	if err != nil {
		return nil, nil, err
	}
	m := &domain.EntityMeta{ID: id, Dataset: ds.ID, Source: ds.Source, Table: ds.Table, Columns: ds.Columns}
	if err = tx.QueryRow(ctx, `SELECT code,name,coalesce((SELECT array_agg(a.text ORDER BY b.id) FROM alias_binding b JOIN alias a ON a.id=b.alias_id
		WHERE b.term_id=t.id AND b.status IN ('published','draft')),'{}') FROM term t WHERE id=$1`, id).Scan(&m.Code, &m.Name, &m.Aliases); err != nil {
		return nil, nil, err
	}
	rows, err := tx.Query(ctx, `SELECT f.name FROM attribute_def a JOIN field_binding b ON b.term_id=a.term_id
		JOIN dataset_field f ON f.id=b.field_id JOIN term t ON t.id=a.term_id
		WHERE a.entity_term_id=$1 AND a.is_key AND f.dataset_id=$2 AND f.sync_state='active' AND t.status<>'deprecated'
		ORDER BY a.term_id,b.is_primary DESC,b.id`, id, ds.ID)
	if err != nil {
		return nil, nil, err
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, nil, err
	}
	m.Key = slices.Compact(names)
	return m, ds, nil
}

// SuggestRelations 為業務對象列出雙向的關係建議：本對象欄位指向其他對象主鍵，以及其他對象欄位指向本對象主鍵。
// 實作邏輯：
//  1. 候選來自 domain.RelationCandidates 的命名規則，目標限於有主表且主鍵已綁定的未廢棄對象；
//  2. 已存在相同兩端與關聯欄位的實體關係時標出 existing_relation，不重複建議採用；
//  3. profile=true 且兩端在同一 SQL 數據源時，以 ProfileRelation 抽樣：正向每鍵最多匹配一行、
//     孤立鍵比例不超過 5% 且確有匹配時為 recommended，並按反向最大匹配數判定 many_to_one 或 one_to_one；
//     其餘有抽樣結果者為 needs_review；無法抽樣者（OpenAPI、跨數據源、未綁定）為 unverified。
//
// 本函數永不建立關係：基數錯誤會造成重複聚合，採用必須由使用者確認（S3）。
func (s *Service) SuggestRelations(ctx context.Context, tx pgx.Tx, ref string, profile bool) (*RelationSuggestions, error) {
	return s.suggestRelations(ctx, tx, ref, profile, false)
}

// suggestRelations can require a fresh measurement when an operator adopts the proposed edge.
func (s *Service) suggestRelations(ctx context.Context, tx pgx.Tx, ref string, profile, fresh bool) (*RelationSuggestions, error) {
	id, err := s.ResolveTermRef(ctx, tx, ref, "entity")
	if err != nil {
		return nil, err
	}
	self, selfDS, err := s.entityProfile(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if self == nil {
		return nil, domain.Conflict("業務對象尚未指定主表（primary_dataset），無法推導關係")
	}
	rows, err := tx.Query(ctx, `SELECT e.term_id FROM entity_def e JOIN term t ON t.id=e.term_id
		WHERE e.primary_dataset_id IS NOT NULL AND t.status<>'deprecated' AND t.id<>$1 AND t.domain_id=(SELECT domain_id FROM term WHERE id=$1) ORDER BY t.id`, id)
	if err != nil {
		return nil, err
	}
	others, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, err
	}
	metas := map[int64]*domain.EntityMeta{id: self}
	sets := map[int64]*inferDataset{id: selfDS}
	var targets []domain.EntityMeta
	for _, o := range others {
		m, ds, err := s.entityProfile(ctx, tx, o)
		if err != nil {
			return nil, err
		}
		if m == nil {
			continue
		}
		metas[o], sets[o] = m, ds
		targets = append(targets, *m)
	}
	cands := domain.RelationCandidates(selfDS.Dialect, *self, targets)
	for _, t := range targets {
		cands = append(cands, domain.RelationCandidates(sets[t.ID].Dialect, t, []domain.EntityMeta{*self})...)
	}
	out := &RelationSuggestions{Suggestions: []RelationSuggestion{}, Notes: []string{}, Profiled: profile}
	refs := map[int64]TermRefOut{}
	brief := func(id int64) (TermRefOut, error) {
		if v, ok := refs[id]; ok {
			return v, nil
		}
		v, err := termRefByID(ctx, tx, id)
		refs[id] = v
		return v, err
	}
	if out.Entity, err = brief(id); err != nil {
		return nil, err
	}
	if len(self.Key) == 0 {
		out.Notes = append(out.Notes, "本對象的主鍵屬性尚未綁定到主表欄位，其他對象無法建議指向它的關係")
	}
	for _, c := range cands {
		sg := RelationSuggestion{FromColumn: c.FromColumn, ToColumn: c.ToColumn, Name: c.Name, Score: c.Score, Reasons: c.Reasons, Status: "unverified"}
		if sg.From, err = brief(c.FromEntity); err != nil {
			return nil, err
		}
		if sg.To, err = brief(c.ToEntity); err != nil {
			return nil, err
		}
		if sg.Existing, err = existingRelation(ctx, tx, c, metas[c.FromEntity].Dataset, metas[c.ToEntity].Dataset); err != nil {
			return nil, err
		}
		if profile && sg.Existing == nil {
			s.profileSuggestion(ctx, &sg, sets[c.FromEntity], sets[c.ToEntity], fresh)
		}
		out.Suggestions = append(out.Suggestions, sg)
	}
	return out, nil
}

// inferProfileCache retains successful aggregate statistics for five minutes between previews.
// Sync or connection changes invalidate the key. No physical rows or credentials are cached.
type inferProfileCache struct {
	mu      sync.Mutex
	entries map[inferProfileKey]cachedKeyProfile
}
type inferProfileKey struct {
	fromID, toID                  int64
	fromCols, toCols, sourceStamp string
}
type cachedKeyProfile struct {
	forward, reverse connectors.KeyProfile
	expires          time.Time
}

// sampleKeys reuses bounded preview statistics and forces a live warehouse observation for adoption.
func (s *Service) sampleKeys(ctx context.Context, from, to *inferDataset, fromCols, toCols []string, fresh bool) (connectors.KeyProfile, connectors.KeyProfile, error) {
	k := inferProfileKey{from.ID, to.ID, strings.Join(fromCols, "\x00"), strings.Join(toCols, "\x00"), from.stamp}
	cache := &s.profiles
	cache.mu.Lock()
	previous, ok := cache.entries[k]
	cache.mu.Unlock()
	if !fresh && ok && time.Now().Before(previous.expires) {
		return previous.forward, previous.reverse, nil
	}
	f, r, err := from.connector.ProfileRelation(ctx, from.profileRef(fromCols...), to.profileRef(toCols...))
	if err != nil {
		return f, r, err
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.entries == nil {
		cache.entries = make(map[inferProfileKey]cachedKeyProfile)
	}
	if len(cache.entries) >= 256 {
		for oldest, item := range cache.entries {
			if time.Now().After(item.expires) {
				delete(cache.entries, oldest)
			}
		}
		if len(cache.entries) >= 256 {
			for oldest := range cache.entries {
				delete(cache.entries, oldest)
				break
			}
		}
	}
	cache.entries[k] = cachedKeyProfile{f, r, time.Now().Add(5 * time.Minute)}
	return f, r, nil
}

// profileSuggestion 對一條建議抽樣並設定狀態與實測基數；不能抽樣時保留 unverified 並說明原因。
func (s *Service) profileSuggestion(ctx context.Context, sg *RelationSuggestion, from, to *inferDataset, fresh bool) {
	if from.connector == nil || to.connector == nil || from.Source != to.Source {
		sg.Profile = map[string]any{"reason": "僅支援同一 SQL 數據源的兩端"}
		return
	}
	f, rev, err := s.sampleKeys(ctx, from, to, []string{sg.FromColumn}, []string{sg.ToColumn}, fresh)
	if err != nil {
		sg.Profile = map[string]any{"reason": connectors.Redact(err.Error(), from.secrets...)}
		return
	}
	sg.Profile = map[string]any{"from": f, "to": rev, "sample_limit": connectors.ProfileLimit}
	switch {
	case f.MaxMatches == 0:
		sg.Status = "needs_review"
		sg.Profile["reason"] = "未觀察到可匹配的鍵"
	case f.MaxMatches > 1:
		sg.Status, sg.Cardinality = "needs_review", "one_to_many"
		if rev.MaxMatches > 1 {
			sg.Cardinality = "many_to_many"
		}
	default:
		sg.Cardinality = "many_to_one"
		if rev.MaxMatches <= 1 {
			sg.Cardinality = "one_to_one"
		}
		sg.Status = "recommended"
		if f.OrphanRate > orphanThreshold {
			sg.Status = "needs_review"
			sg.Profile["reason"] = "孤立鍵比例超過 5%"
		}
	}
}

// existingRelation 查找已存在的同向實體關係：兩端相同，且某個關聯鍵的兩側屬性分別綁定在建議的兩個欄位上。
func existingRelation(ctx context.Context, tx pgx.Tx, c domain.RelationCandidate, fromDS, toDS int64) (*int64, error) {
	var id int64
	err := tx.QueryRow(ctx, `SELECT r.id FROM entity_relation r CROSS JOIN LATERAL jsonb_array_elements(r.join_keys) k
		WHERE r.from_entity_id=$1 AND r.to_entity_id=$2
		  AND EXISTS (SELECT 1 FROM field_binding b JOIN dataset_field f ON f.id=b.field_id
		              WHERE b.term_id=(k->>'from')::bigint AND f.dataset_id=$3 AND f.name=$4)
		  AND EXISTS (SELECT 1 FROM field_binding b JOIN dataset_field f ON f.id=b.field_id
		              WHERE b.term_id=(k->>'to')::bigint AND f.dataset_id=$5 AND f.name=$6)
		ORDER BY r.id LIMIT 1`, c.FromEntity, c.ToEntity, fromDS, c.FromColumn, toDS, c.ToColumn).Scan(&id)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &id, nil
}

// termRefByID 以術語 id 組裝引用摘要（業務域、編碼、名稱、類型與狀態）。
func termRefByID(ctx context.Context, tx pgx.Tx, id int64) (TermRefOut, error) {
	v := TermRefOut{ID: id}
	err := tx.QueryRow(ctx, `SELECT d.code,t.code,t.name,t.term_type,t.status FROM term t JOIN business_domain d ON d.id=t.domain_id
		WHERE t.id=$1`, id).Scan(&v.Domain, &v.Code, &v.Name, &v.TermType, &v.Status)
	return v, err
}
