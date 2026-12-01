-- 以 M5.2 已存的對象版本組成唯讀視圖，舊發布也能用相同路徑檢索。
CREATE VIEW release_term AS
SELECT i.release_id, i.term_id AS id, i.version, t.domain_id, v.snapshot,
       v.snapshot->'term'->>'subject' AS subject_path, v.snapshot->'term'->>'term_type' AS term_type,
       v.snapshot->'term'->>'status' AS status, v.snapshot->'term'->>'name' AS name,
       v.snapshot->'term'->>'name_en' AS name_en
FROM release_item i JOIN term_version v USING (term_id, version) JOIN term t ON t.id=i.term_id;

-- 舊發布沒有記錄實體關係，NULL 表示這部分歷史不可得。新發布即使沒有關係也會寫入 []。
ALTER TABLE semantic_release ADD COLUMN entity_relations JSONB;

-- 首次需要混合召回時從快照建索引。每個發布的文件只在同一事務內完整寫入一次。
CREATE TABLE release_search_doc (
    id BIGSERIAL PRIMARY KEY,
    release_id BIGINT NOT NULL,
    term_id BIGINT NOT NULL,
    doc_kind TEXT NOT NULL,
    content TEXT NOT NULL,
    tsv TSVECTOR NOT NULL,
    embedding VECTOR({{EMBEDDING_DIM}}) NOT NULL,
    FOREIGN KEY (release_id, term_id) REFERENCES release_item(release_id, term_id) ON DELETE CASCADE
);
CREATE INDEX ix_release_search_doc_release ON release_search_doc(release_id, term_id);
