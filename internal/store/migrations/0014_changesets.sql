-- M6.7。每個術語最多參與一個待決批次；歷史成員關係繼續保存。
CREATE TABLE change_set(id bigserial PRIMARY KEY,code varchar(64) UNIQUE NOT NULL,summary text NOT NULL,state varchar(16) NOT NULL DEFAULT 'open',manifest_hash char(64),created_by varchar(128) NOT NULL,submitted_at timestamptz,decided_at timestamptz);
CREATE TABLE change_set_item(change_set_id bigint REFERENCES change_set(id) ON DELETE CASCADE,term_id bigint REFERENCES term(id),change_kind varchar(16) NOT NULL,expected_hash char(64),pending boolean NOT NULL DEFAULT true,PRIMARY KEY(change_set_id,term_id));
CREATE UNIQUE INDEX uq_pending_change_member ON change_set_item(term_id) WHERE pending;
CREATE TABLE review_record(id bigserial PRIMARY KEY,subject_kind varchar(16) NOT NULL,subject_id bigint NOT NULL,action varchar(16) NOT NULL,comment text,content_hash char(64),reviewer varchar(128) NOT NULL,created_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX ix_subject_reviews ON review_record(subject_kind,subject_id,id DESC);
ALTER TABLE business_domain ADD COLUMN active_release_id bigint REFERENCES semantic_release(id);
