-- M6.3。證據只追加，關係保存最近的驗證結果。
CREATE TABLE semantic_evidence (
 id BIGSERIAL PRIMARY KEY, evidence_type VARCHAR(32) NOT NULL, subject_kind VARCHAR(24) NOT NULL,
 subject_id BIGINT NOT NULL, subject_version INT, state VARCHAR(16) NOT NULL,
 scope JSONB NOT NULL, result JSONB NOT NULL, content_hash CHAR(64) NOT NULL,
 produced_by VARCHAR(128) NOT NULL, produced_at TIMESTAMPTZ NOT NULL DEFAULT now(), expires_at TIMESTAMPTZ
);
CREATE INDEX ix_evidence_subject ON semantic_evidence(subject_kind,subject_id,id DESC);
ALTER TABLE entity_relation ADD COLUMN from_role VARCHAR(64), ADD COLUMN to_role VARCHAR(64),
 ADD COLUMN label VARCHAR(128), ADD COLUMN inverse_label VARCHAR(128), ADD COLUMN optional BOOLEAN NOT NULL DEFAULT true,
 ADD COLUMN verification_state VARCHAR(16) NOT NULL DEFAULT 'unverified', ADD COLUMN verified_at TIMESTAMPTZ,
 ADD COLUMN evidence_id BIGINT REFERENCES semantic_evidence(id);
ALTER TABLE metric_dimension ADD COLUMN via TEXT[];
CREATE VIEW semantic_edge AS
 SELECT term_id AS from_id, depends_on AS to_id, kind AS edge_type,'dependency' AS edge_class FROM term_dependency
 UNION ALL SELECT from_term_id,to_term_id,rel_type,'semantic' FROM term_relation
 UNION ALL SELECT from_entity_id,to_entity_id,name,'entity' FROM entity_relation;
