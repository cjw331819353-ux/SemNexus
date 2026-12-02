package retrieval

import (
	"context"
	"strings"

	"github.com/cjw331819353-ux/SemNexus/internal/engine"
	"github.com/jackc/pgx/v5"
)

// IndexRelease 從凍結的名稱、別名和口徑批量生成全文與向量文件，也適用於升級前的發布。
// 行鎖只在首次建立時取得。保存點確保引擎中途停機後，降級搜尋不會提交半套索引。
func IndexRelease(ctx context.Context, tx pgx.Tx, client *engine.Client, release int64) error {
	ready := func(t pgx.Tx) (bool, error) {
		var found bool
		err := t.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM release_search_doc WHERE release_id=$1)", release).Scan(&found)
		return found, err
	}
	if found, err := ready(tx); found || err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, tx, func(sp pgx.Tx) error {
		if _, err := sp.Exec(ctx, "SELECT id FROM semantic_release WHERE id=$1 FOR UPDATE", release); err != nil {
			return err
		}
		if found, err := ready(sp); found || err != nil {
			return err
		}
		rows, err := sp.Query(ctx, `SELECT t.id,d.kind,d.text FROM release_term t CROSS JOIN LATERAL (
			SELECT 'term_name' AS kind, concat_ws(' ',t.name,t.name_en) AS text
			UNION ALL SELECT 'alias',a->>'text' FROM jsonb_array_elements(t.snapshot->'aliases') a
			UNION ALL SELECT 'definition',concat_ws(' ',t.name,t.snapshot->'term'->>'definition',t.snapshot->'term'->>'formula')
			WHERE concat(t.snapshot->'term'->>'definition',t.snapshot->'term'->>'formula')<>''
		) d WHERE t.release_id=$1 AND t.status='published' AND t.visibility='public' ORDER BY t.id,d.kind,d.text`, release)
		if err != nil {
			return err
		}
		type doc struct {
			id         int64
			kind, text string
		}
		docs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (doc, error) {
			var d doc
			err := r.Scan(&d.id, &d.kind, &d.text)
			return d, err
		})
		if err != nil {
			return err
		}
		for start := 0; start < len(docs); start += 64 {
			group := docs[start:min(start+64, len(docs))]
			texts := make([]string, len(group))
			for i, d := range group {
				texts[i] = d.text
			}
			items, err := client.Analyze(ctx, texts, 0, false)
			if err != nil {
				return err
			}
			for i, a := range items {
				texts[i] = a.Normalized
			}
			vectors, err := client.Embed(ctx, texts)
			if err != nil {
				return err
			}
			batch := &pgx.Batch{}
			for i, d := range group {
				batch.Queue(`INSERT INTO release_search_doc(release_id,term_id,doc_kind,content,tsv,embedding)
					VALUES($1,$2,$3,$4,to_tsvector('simple',$5),$6::vector)`, release, d.id, d.kind, d.text,
					strings.Join(items[i].Tokens, " "), VectorText(vectors.Vectors[i].Values, -1))
			}
			if err := sp.SendBatch(ctx, batch).Close(); err != nil {
				return err
			}
		}
		return nil
	})
}
