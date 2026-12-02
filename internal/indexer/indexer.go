// Package indexer 將已提交的術語事件轉成搜尋索引，重試沿用已發布的詞典版本。
package indexer

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/cjw331819353-ux/SemNexus/internal/engine"
	"github.com/cjw331819353-ux/SemNexus/internal/retrieval"
	"github.com/cjw331819353-ux/SemNexus/internal/store"
)

// Worker 共用平台連接池與 gRPC 客戶端，一個批次成功後才確認 outbox。
type Worker struct {
	Pool      *pgxpool.Pool
	Engine    *engine.Client
	Dimension int
}

const batchSize = 500

// EnqueueAll 在一個語句內將所有術語加入隊列，包含需移除舊文件的下架術語。
func (w Worker) EnqueueAll(ctx context.Context) (int64, error) {
	tag, err := w.Pool.Exec(ctx, `INSERT INTO outbox(entity,entity_id,event) SELECT 'term',id,'reindex' FROM term`)
	return tag.RowsAffected(), err
}

// publishVersion 為一批尚未發布的事件分配同一個詞典版本，先提交再讓引擎回調拉取。
// 引擎停機時已編號的事件會留在隊列，重試不會為同一批事件反覆增加版本。
func (w Worker) publishVersion(ctx context.Context) error {
	return store.InTx(ctx, w.Pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id FROM outbox WHERE processed_at IS NULL AND lexicon_version IS NULL
			ORDER BY id LIMIT $1 FOR UPDATE SKIP LOCKED`, batchSize)
		if err != nil {
			return err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
		if err != nil || len(ids) == 0 {
			return err
		}
		var version int64
		if err := tx.QueryRow(ctx, `UPDATE lexicon_state SET version=version+1,updated_at=now() WHERE id=1 RETURNING version`).Scan(&version); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "UPDATE outbox SET lexicon_version=$1 WHERE id=ANY($2)", version, ids)
		return err
	})
}

// Process 建立詞典版本後鎖定確切的事件。按固定順序鎖術語，允許多個 worker 並行處理不同術語。
// 任一 RPC 或 SQL 失敗時整個批次回滾，已存在的搜尋文件和待處理事件都可以重用。
func (w Worker) Process(ctx context.Context) (int, error) {
	if err := w.publishVersion(ctx); err != nil {
		return 0, err
	}
	var count int
	err := store.InTx(ctx, w.Pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id,entity,entity_id FROM outbox
			WHERE processed_at IS NULL AND lexicon_version IS NOT NULL ORDER BY id LIMIT $1 FOR UPDATE SKIP LOCKED`, batchSize)
		if err != nil {
			return err
		}
		type event struct {
			ID       int64
			Entity   string
			EntityID int64
		}
		events, err := pgx.CollectRows(rows, pgx.RowToStructByPos[event])
		if err != nil || len(events) == 0 {
			return err
		}
		ids := make([]int64, 0, len(events))
		var terms []int64
		for _, event := range events {
			ids = append(ids, event.ID)
			if event.Entity == "term" {
				terms = append(terms, event.EntityID)
			}
		}
		slices.Sort(terms)
		terms = slices.Compact(terms)
		for _, id := range terms {
			// 負的術語 id 是索引器專用的 advisory lock，讀寫業務表不需等待模型服務。
			if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", -id); err != nil {
				return err
			}
		}
		var version int64
		if err := tx.QueryRow(ctx, "SELECT version FROM lexicon_state WHERE id=1").Scan(&version); err != nil {
			return err
		}
		for _, id := range terms {
			if err := w.rebuild(ctx, tx, id, version); err != nil {
				return fmt.Errorf("索引術語 %d: %w", id, err)
			}
		}
		_, err = tx.Exec(ctx, "UPDATE outbox SET processed_at=now(),attempts=attempts+1,last_error=NULL WHERE id=ANY($1)", ids)
		count = len(ids)
		return err
	})
	if err != nil {
		return 0, err
	}
	return count, nil
}

// Drain 等待所有待處理批次提交，包括由其他 worker 領取的事件，回傳本次實際完成數。
func (w Worker) Drain(ctx context.Context) (int, error) {
	total := 0
	for {
		n, err := w.Process(ctx)
		total += n
		if err != nil {
			return total, err
		}
		if n > 0 {
			continue
		}
		var pending bool
		err = w.Pool.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM outbox WHERE processed_at IS NULL)").Scan(&pending)
		if err != nil || !pending {
			return total, err
		}
		select {
		case <-ctx.Done():
			return total, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}

	}
}

// document 對應一筆名稱、已發布別名或定義文件，別名保留 binding id 與作用域。
type document struct {
	Kind       string
	Ref, Scope *int64
	Content    string
}

// rebuild 在事務中替換單一術語的全部文件；未發布、已刪除或 internal（計算管線）的術語只移除舊索引。
func (w Worker) rebuild(ctx context.Context, tx pgx.Tx, id, version int64) error {
	if _, err := tx.Exec(ctx, "DELETE FROM search_doc WHERE term_id=$1", id); err != nil {
		return err
	}
	var name, nameEn, kind, definition, formula, subjectName string
	var did int64
	var path *string
	err := tx.QueryRow(ctx, `SELECT t.name,coalesce(t.name_en,''),t.term_type,coalesce(t.definition,''),coalesce(t.formula,''),
		t.domain_id,s.path,coalesce(s.name,'') FROM term t LEFT JOIN subject_area s ON s.id=t.subject_id
		WHERE t.id=$1 AND t.status='published' AND t.visibility='public'`, id).Scan(&name, &nameEn, &kind, &definition, &formula, &did, &path, &subjectName)
	if store.IsNoRows(err) {
		return nil
	}
	if err != nil {
		return err
	}
	title := name
	if nameEn != "" {
		title += " " + nameEn
	}
	docs := []document{{Kind: "term_name", Content: title}}
	rows, err := tx.Query(ctx, `SELECT 'alias'::text,b.id,b.scope_domain_id,a.text FROM alias_binding b
		JOIN alias a ON a.id=b.alias_id WHERE b.term_id=$1 AND b.status='published' ORDER BY b.id`, id)
	if err != nil {
		return err
	}
	aliases, err := pgx.CollectRows(rows, pgx.RowToStructByPos[document])
	if err != nil {
		return err
	}
	docs = append(docs, aliases...)
	if definition != "" || formula != "" {
		prefix := name
		if subjectName != "" {
			prefix += "［" + subjectName + "］"
		}
		parts := []string{}
		for _, part := range []string{definition, formula} {
			if part != "" {
				parts = append(parts, part)
			}
		}
		docs = append(docs, document{Kind: "definition", Content: prefix + "：" + strings.Join(parts, "；")})
	}
	texts := make([]string, len(docs))
	for i, d := range docs {
		texts[i] = d.Content
	}
	items, err := w.Engine.Analyze(ctx, texts, version, false)
	if err != nil {
		return err
	}
	for i, a := range items {
		texts[i] = a.Normalized
	}
	vectors, err := w.Engine.Embed(ctx, texts)
	if err != nil {
		return err
	}
	if int(vectors.Dim) != w.Dimension {
		return fmt.Errorf("引擎維度 %d 與 SEMNEXUS_EMBEDDING_DIM=%d 不符", vectors.Dim, w.Dimension)
	}
	batch := &pgx.Batch{}
	for i, d := range docs {
		batch.Queue(`INSERT INTO search_doc(term_id,doc_kind,ref_id,scope_domain_id,domain_id,subject_path,term_type,content,tsv,embedding,embedding_model,status)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,to_tsvector('simple',$9),$10::vector,$11,'published')`,
			id, d.Kind, d.Ref, d.Scope, did, path, kind, d.Content, strings.Join(items[i].Tokens, " "), retrieval.VectorText(vectors.Vectors[i].Values, -1), vectors.Model)
	}
	return tx.SendBatch(ctx, batch).Close()
}
