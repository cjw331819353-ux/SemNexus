-- M6.1。既有術語與凍結版本保留原內容，歷史摘要在使用時由原快照補算。
ALTER TABLE term ADD COLUMN steward VARCHAR(128), ADD COLUMN tags TEXT[] NOT NULL DEFAULT '{}',
  ADD COLUMN scope JSONB, ADD COLUMN valid_from DATE, ADD COLUMN valid_to DATE, ADD COLUMN external_iri TEXT,
  ADD CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_from <= valid_to);
ALTER TABLE term_version ADD COLUMN content_hash CHAR(64);
ALTER TABLE semantic_release ADD COLUMN content_hash CHAR(64);
-- equivalent_in_scope 超過原關係編碼的 16 字元容量。
ALTER TABLE term_relation ALTER COLUMN rel_type TYPE VARCHAR(32);
CREATE TABLE concept_def (
  term_id BIGINT PRIMARY KEY REFERENCES term(id) ON DELETE CASCADE,
  concept_kind VARCHAR(16), inclusion JSONB, exclusion JSONB,
  positive_examples TEXT[] NOT NULL DEFAULT '{}', negative_examples TEXT[] NOT NULL DEFAULT '{}',
  definition_source TEXT
);
ALTER TABLE alias_binding ADD COLUMN locale VARCHAR(16) NOT NULL DEFAULT 'zh',
  ADD COLUMN ambiguous BOOLEAN NOT NULL DEFAULT false, ADD COLUMN clarification TEXT;
