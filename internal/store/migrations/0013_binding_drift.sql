-- M6.6。dataset.kind 已保存 table / view / api，沿用原欄，補充粒度與目前觀測的結構摘要。
CREATE TABLE dataset_schema(dataset_id bigint REFERENCES dataset(id) ON DELETE CASCADE,schema_hash char(64) NOT NULL,snapshot jsonb NOT NULL,observed_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(dataset_id,schema_hash));
ALTER TABLE dataset ADD COLUMN grain text, ADD COLUMN schema_hash char(64);
ALTER TABLE field_binding ADD COLUMN priority integer NOT NULL DEFAULT 0, ADD COLUMN verification_state varchar(16) NOT NULL DEFAULT 'field_mapped', ADD COLUMN verified_at timestamptz, ADD COLUMN evidence_id bigint REFERENCES semantic_evidence(id);
ALTER TABLE value_mapping ADD COLUMN verification_state varchar(16) NOT NULL DEFAULT 'field_mapped', ADD COLUMN verified_at timestamptz, ADD COLUMN evidence_id bigint REFERENCES semantic_evidence(id);
