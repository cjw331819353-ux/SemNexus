package store

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5/pgxpool"
)

// OpenLexiconPool 為引擎回調保留獨立的資料庫連接，即使公開 API 的連接都在等 gRPC 也能載入詞典。
func OpenLexiconPool(ctx context.Context, main *pgxpool.Pool) (*pgxpool.Pool, error) {
	cfg := main.Config()
	cfg.MinConns = 0
	cfg.MaxConns = 2
	return pgxpool.NewWithConfig(ctx, cfg)
}

// LexiconSnapshot 用單一 SQL 快照讀取版本、域及已發布詞條，讓版本號與內容屬於同一次提交視圖。
// 只載入 public 術語：internal 的鍵、度量欄位等不是使用者詞彙，不應在分詞與匹配中出現。
func LexiconSnapshot(ctx context.Context, pool *pgxpool.Pool) (json.RawMessage, error) {
	var snapshot json.RawMessage
	err := pool.QueryRow(ctx, `SELECT jsonb_build_object(
		'version',(SELECT version FROM lexicon_state WHERE id=1),
		'domains',coalesce((SELECT jsonb_object_agg(code,id) FROM business_domain),'{}'),
		'terms',coalesce((SELECT jsonb_agg(x ORDER BY x.id) FROM (
			SELECT t.id,t.code,t.name,t.name_en,t.term_type,t.domain_id,d.code AS domain_code,
				s.path AS subject_path,t.definition
			FROM term t JOIN business_domain d ON d.id=t.domain_id LEFT JOIN subject_area s ON s.id=t.subject_id
			WHERE t.status='published' AND t.visibility='public') x),'[]'),
		'aliases',coalesce((SELECT jsonb_agg(x ORDER BY x.binding_id) FROM (
			SELECT b.term_id,a.text_norm,b.alias_type,b.scope_domain_id,b.weight,b.id AS binding_id,b.locale,b.ambiguous,b.clarification
			FROM alias_binding b JOIN alias a ON a.id=b.alias_id JOIN term t ON t.id=b.term_id
			WHERE b.status='published' AND t.status='published' AND t.visibility='public') x),'[]')
	)`).Scan(&snapshot)
	return snapshot, err
}

// ReleaseLexicon 組裝指定發布的名稱與別名。域 id 只供引擎消歧，所有可匹配文字均來自快照。
func ReleaseLexicon(ctx context.Context, pool *pgxpool.Pool, id int64) (json.RawMessage, error) {
	var snapshot json.RawMessage
	err := pool.QueryRow(ctx, `WITH items AS (
		SELECT * FROM release_term WHERE release_id=$1 AND status='published' AND visibility='public'
	) SELECT jsonb_build_object('version',r.id,
		'domains',coalesce((SELECT jsonb_object_agg(code,id) FROM business_domain),'{}'),
		'terms',coalesce((SELECT jsonb_agg(jsonb_build_object('id',id,'code',snapshot#>>'{term,code}',
			'name',name,'name_en',name_en,'term_type',term_type,'definition',snapshot#>>'{term,definition}',
			'domain_id',domain_id,'domain_code',snapshot#>>'{term,domain}','subject_path',subject_path) ORDER BY id) FROM items),'[]'),
		'aliases',coalesce((SELECT jsonb_agg(a || jsonb_build_object('term_id',i.id,'scope_domain_id',d.id)
			ORDER BY i.id, ord) FROM items i CROSS JOIN LATERAL jsonb_array_elements(i.snapshot->'aliases')
			WITH ORDINALITY x(a,ord) LEFT JOIN business_domain d ON d.code=a->>'scope_domain'),'[]'))
		FROM semantic_release r WHERE r.id=$1`, id).Scan(&snapshot)
	return snapshot, err
}
