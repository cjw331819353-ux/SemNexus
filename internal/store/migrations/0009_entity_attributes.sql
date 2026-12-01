-- M6.2。時間角色與備用鍵引用術語，已發布版本保留當時的完整投影。
ALTER TABLE entity_def ADD COLUMN entity_kind VARCHAR(16), ADD COLUMN abstract BOOLEAN NOT NULL DEFAULT false,
  ADD COLUMN temporal_mode VARCHAR(16), ADD COLUMN event_time_attr_id BIGINT REFERENCES term(id),
  ADD COLUMN snapshot_time_attr_id BIGINT REFERENCES term(id), ADD COLUMN valid_from_attr_id BIGINT REFERENCES term(id),
  ADD COLUMN valid_to_attr_id BIGINT REFERENCES term(id), ADD COLUMN display_attr_id BIGINT REFERENCES term(id),
  ADD COLUMN timezone VARCHAR(64);
CREATE TABLE entity_key (
  entity_term_id BIGINT REFERENCES term(id) ON DELETE CASCADE, key_name VARCHAR(64) NOT NULL,
  attr_ids BIGINT[] NOT NULL, PRIMARY KEY(entity_term_id,key_name)
);
ALTER TABLE attribute_def ADD COLUMN nullable BOOLEAN, ADD COLUMN multi_valued BOOLEAN NOT NULL DEFAULT false,
  ADD COLUMN sensitivity VARCHAR(16), ADD COLUMN semantic_role VARCHAR(32), ADD COLUMN capabilities VARCHAR(8)[],
  ADD COLUMN precision INT, ADD COLUMN scale INT, ADD COLUMN display_format VARCHAR(64),
  ADD COLUMN value_domain JSONB, ADD COLUMN expression TEXT;
