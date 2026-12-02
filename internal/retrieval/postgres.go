package retrieval

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/jackc/pgx/v5"
	"golang.org/x/text/unicode/norm"
)

// Filter 適用於所有召回通道。DatasetID 為零時跨數據集查詢。
type Filter struct {
	DomainIDs  []int64
	Subject    string
	Types      []string
	DatasetID  int64
	ReleaseID  int64
	DatasetRef string // 發布快照中的完整數據集引用
}

// HasBindingSQL 判斷術語在指定數據集是否仍有有效綁定，同時排除已消失的字段和數據集。
const HasBindingSQL = `t.id IN (
	SELECT b.term_id FROM field_binding b JOIN dataset_field f ON f.id=b.field_id
	JOIN dataset d ON d.id=f.dataset_id WHERE d.id=@dataset AND f.sync_state='active' AND d.sync_state='active'
	UNION ALL
	SELECT b.term_id FROM value_mapping b JOIN dataset_field f ON f.id=b.field_id
	JOIN dataset d ON d.id=f.dataset_id WHERE d.id=@dataset AND f.sync_state='active' AND d.sync_state='active')`

// predicates 以當前術語狀態、可見性和主題路徑過濾，即使索引仍在等待刷新，
// 也不會返回已廢棄或剛降為 internal 的術語。
func predicates(f Filter) (string, pgx.NamedArgs) {
	where := []string{"t.status='published'", "t.visibility='public'"}
	args := pgx.NamedArgs{}
	if f.ReleaseID != 0 {
		where = append(where, "t.release_id=@release")
		args["release"] = f.ReleaseID
	}
	if len(f.DomainIDs) > 0 {
		where = append(where, "t.domain_id=ANY(@domains)")
		args["domains"] = f.DomainIDs
	}
	if f.Subject != "" {
		path := "s.path"
		if f.ReleaseID != 0 {
			path = "t.subject_path"
		}
		where = append(where, "("+path+"=@subject OR starts_with("+path+",@subject || '.'))")
		args["subject"] = f.Subject
	}
	if len(f.Types) > 0 {
		where = append(where, "t.term_type=ANY(@types)")
		args["types"] = f.Types
	}
	if f.DatasetRef != "" {
		where = append(where, `EXISTS (SELECT 1 FROM jsonb_array_elements((t.snapshot->'field_bindings') ||
			(t.snapshot->'value_mappings')) b WHERE b->>'dataset_ref'=@datasetref)`)
		args["datasetref"] = f.DatasetRef
	} else if f.DatasetID != 0 {
		where = append(where, HasBindingSQL)
		args["dataset"] = f.DatasetID
	}
	return strings.Join(where, " AND "), args
}

// tsQuery 僅保留字母、數字與底線，以 OR 組合去重後的 lexeme，標點無法變成 tsquery 運算子。
func tsQuery(tokens []string) string {
	unique := make(map[string]bool)
	var words []string
	for _, word := range tokens {
		if word != "" && !unique[word] && strings.IndexFunc(word, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) && r != '_' }) < 0 {
			unique[word] = true
			words = append(words, word)
		}
	}
	slices.Sort(words)
	return strings.Join(words, " | ")
}

// LocalQuery 在引擎停機時摺疊全形和大小寫。保留完整詞串與漢字雙字片段，讓已建好的全文索引仍可命中。
func LocalQuery(raw string) (string, []string) {
	q := strings.ToLower(strings.TrimSpace(norm.NFKC.String(raw)))
	words := strings.FieldsFunc(q, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) && r != '_' })
	tokens := slices.Clone(words)
	for _, word := range words {
		var previous rune
		for _, r := range word {
			if unicode.Is(unicode.Han, previous) && unicode.Is(unicode.Han, r) {
				tokens = append(tokens, string([]rune{previous, r}))
			}
			previous = r
		}
	}
	return q, tokens
}

// VectorText 將 gRPC 浮點向量寫成 pgvector 的輸入格式。查詢使用六位小數以對齊 Python 基線。
func VectorText(values []float32, precision int) string {
	buf := []byte{'['}
	for i, v := range values {
		if i > 0 {
			buf = append(buf, ',')
		}
		buf = strconv.AppendFloat(buf, float64(v), 'f', precision, 32)
	}
	return string(append(buf, ']'))
}

// termSource 和 indexedTerms 令每條召回通道、篩選與資格檢查都使用同一發布。
func termSource(f Filter) string {
	if f.ReleaseID != 0 {
		return " FROM release_term t "
	}
	return " FROM term t LEFT JOIN subject_area s ON s.id=t.subject_id "
}

// indexedTerms 選取本次查詢的文件及其術語，版本文件由 IndexRelease 完整建立。
func indexedTerms(f Filter) string {
	if f.ReleaseID != 0 {
		return " FROM release_search_doc sd JOIN release_term t ON t.release_id=sd.release_id AND t.id=sd.term_id "
	}
	return " FROM search_doc sd JOIN term t ON t.id=sd.term_id AND sd.status='published' LEFT JOIN subject_area s ON s.id=t.subject_id"
}

// docs 掃描檢索結果，維持 SQL 排序並在離開前關閉游標。
func docs(ctx context.Context, tx pgx.Tx, query string, args pgx.NamedArgs) ([]Doc, error) {
	rows, err := tx.Query(ctx, query, args)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Doc, error) {
		var d Doc
		err := r.Scan(&d.TermID, &d.Kind, &d.Text, &d.Score)
		return d, err
	})
}

// BM25 以 PostgreSQL 的 ts_rank_cd 對已分詞的 tsvector 排名，分數相同時按文件 id 排序。
func BM25(ctx context.Context, tx pgx.Tx, f Filter, tokens []string, k int) ([]Doc, error) {
	tsq := tsQuery(tokens)
	if tsq == "" {
		return nil, nil
	}
	where, args := predicates(f)
	args["tsq"], args["k"] = tsq, k
	return docs(ctx, tx, `SELECT t.id,sd.doc_kind,sd.content,ts_rank_cd(sd.tsv,qq)`+indexedTerms(f)+
		` CROSS JOIN to_tsquery('simple',@tsq) qq WHERE sd.tsv @@ qq AND `+where+
		` ORDER BY 4 DESC,sd.id LIMIT @k`, args)
}

// Vector 查詢 pgvector 餘弦近鄰。帶條件的 HNSW 查詢可依配置繼續掃描更多候選。
func Vector(ctx context.Context, tx pgx.Tx, f Filter, values []float32, k int, iterative bool) ([]Doc, error) {
	if iterative {
		if _, err := tx.Exec(ctx, "SET LOCAL hnsw.iterative_scan='relaxed_order'"); err != nil {
			return nil, err
		}
	}
	where, args := predicates(f)
	args["v"], args["k"] = VectorText(values, 6), k
	return docs(ctx, tx, `SELECT t.id,sd.doc_kind,sd.content,1-(sd.embedding <=> @v::vector)`+indexedTerms(f)+
		` WHERE sd.embedding IS NOT NULL AND `+where+` ORDER BY sd.embedding <=> @v::vector LIMIT @k`, args)
}

// Literal 用已發布的名稱、英文名及別名直接匹配，精確優先於子串。
// 此通道可在新術語尚未生成搜尋文件時提供結果，查詢中的百分號和底線皆按字面處理。
func Literal(ctx context.Context, tx pgx.Tx, f Filter, q string, k int) ([]Doc, error) {
	if q == "" {
		return nil, nil
	}
	where, args := predicates(f)
	args["q"], args["k"] = q, k
	aliasSource := `SELECT 'alias',a.text,a.text_norm FROM alias_binding b JOIN alias a ON a.id=b.alias_id
				WHERE b.term_id=t.id AND b.status='published'`
	if f.ReleaseID != 0 {
		aliasSource = `SELECT 'alias',a->>'text',lower(a->>'text') FROM jsonb_array_elements(t.snapshot->'aliases') a`
	}
	return docs(ctx, tx, `SELECT t.id,c.kind,c.surface,
		CASE WHEN n.folded=@q OR c.norm=@q THEN 1.0::float8 ELSE 0.6 END AS score
		`+termSource(f)+` CROSS JOIN LATERAL (
			SELECT 'term_name' AS kind, t.name AS surface, lower(t.name) AS norm
			UNION ALL SELECT 'term_name',t.name_en,lower(t.name_en) WHERE t.name_en IS NOT NULL
			UNION ALL `+aliasSource+`
		) c CROSS JOIN LATERAL (SELECT lower(normalize(c.surface,NFKC)) AS folded) n WHERE `+where+` AND c.norm<>'' AND
		(strpos(n.folded,@q)>0 OR strpos(@q,n.folded)>0 OR strpos(c.norm,@q)>0 OR strpos(@q,c.norm)>0)
		ORDER BY score DESC,t.id,c.kind,c.surface LIMIT @k`, args)
}

// Eligible 以當前發布狀態和有效綁定複核所有候選，包括來自引擎詞典的術語，並取回域以供降權。
func Eligible(ctx context.Context, tx pgx.Tx, f Filter, ids []int64) (map[int64]int64, error) {
	out := map[int64]int64{}
	if len(ids) == 0 {
		return out, nil
	}
	where, args := predicates(f)
	args["ids"] = ids
	rows, err := tx.Query(ctx, "SELECT t.id,t.domain_id"+termSource(f)+" WHERE t.id=ANY(@ids) AND "+where, args)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, domain int64
		if err := rows.Scan(&id, &domain); err != nil {
			return nil, err
		}
		out[id] = domain
	}
	return out, rows.Err()
}
