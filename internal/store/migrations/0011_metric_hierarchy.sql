-- M6.4。機器可讀公式與度量口徑跟隨術語快照。
ALTER TABLE metric_def ADD COLUMN time_attr_id BIGINT REFERENCES term(id), ADD COLUMN null_policy VARCHAR(16),
 ADD COLUMN zero_division VARCHAR(8), ADD COLUMN comparison JSONB, ADD COLUMN formula_ast JSONB, ADD COLUMN ratio BOOLEAN NOT NULL DEFAULT false;
CREATE TABLE metric_non_additive_dim(metric_term_id BIGINT REFERENCES term(id) ON DELETE CASCADE,attr_term_id BIGINT REFERENCES term(id),PRIMARY KEY(metric_term_id,attr_term_id));
CREATE TABLE hierarchy_def(term_id BIGINT PRIMARY KEY REFERENCES term(id) ON DELETE CASCADE,levels JSONB NOT NULL,strict BOOLEAN NOT NULL DEFAULT true);
