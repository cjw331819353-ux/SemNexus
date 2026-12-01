-- M6.8。角色在模型內唯一，維度操作及可搭配指標隨版本發布。
CREATE TABLE model_def(term_id bigint PRIMARY KEY REFERENCES term(id) ON DELETE CASCADE,model_kind varchar(16),fact_entity_id bigint REFERENCES term(id));
CREATE TABLE model_role(model_term_id bigint REFERENCES model_def(term_id) ON DELETE CASCADE,role_code varchar(64),role_kind varchar(16) NOT NULL,entity_term_id bigint NOT NULL REFERENCES term(id),via text[],dedup_keys bigint[],PRIMARY KEY(model_term_id,role_code));
CREATE TABLE model_metric(model_term_id bigint REFERENCES model_def(term_id) ON DELETE CASCADE,metric_term_id bigint REFERENCES term(id),PRIMARY KEY(model_term_id,metric_term_id));
CREATE TABLE model_dimension(model_term_id bigint REFERENCES model_def(term_id) ON DELETE CASCADE,role_code varchar(64),attr_term_id bigint REFERENCES term(id),operations varchar(8)[] NOT NULL,metric_ids bigint[],PRIMARY KEY(model_term_id,role_code,attr_term_id),FOREIGN KEY(model_term_id,role_code) REFERENCES model_role(model_term_id,role_code));
