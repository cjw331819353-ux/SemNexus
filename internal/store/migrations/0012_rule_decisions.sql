-- M6.5。舊規則依種類取得可解釋的執行方式。
ALTER TABLE rule_def ADD COLUMN execution_mode varchar(24), ADD COLUMN parameters jsonb,
 ADD COLUMN decision jsonb, ADD COLUMN target_attr_id bigint REFERENCES term(id), ADD COLUMN explanation text;
UPDATE rule_def SET execution_mode=CASE rule_kind WHEN 'filter' THEN 'compile_to_filter' ELSE 'quality_check' END;
