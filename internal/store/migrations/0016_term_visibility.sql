-- 簡化建模 S1：術語分為使用者詞彙（public）與計算管線（internal）。
-- internal 術語照常參與元模型、版本、發布與查詢編譯，只是不進入檢索與詞典。
ALTER TABLE term
  ADD COLUMN visibility VARCHAR(16) NOT NULL DEFAULT 'public' CHECK (visibility IN ('public','internal')),
  ADD COLUMN origin VARCHAR(16) NOT NULL DEFAULT 'manual' CHECK (origin IN ('manual','generated')),
  ADD COLUMN generated_by BIGINT REFERENCES term(id) ON DELETE SET NULL;
CREATE INDEX ix_term_visibility ON term(domain_id, visibility, term_type);

-- 變更集成員記錄生成它的主項，審核頁據此把 internal 對象收合在主項下。
ALTER TABLE change_set_item ADD COLUMN parent_term_id BIGINT REFERENCES term(id);

-- 既有數據：鍵、度量、描述類屬性若沒有已發布別名，只是計算管線，降為 internal。
-- 種類為 dimension / time 的屬性是使用者會說出口的分組角度，保留 public；維度、指標等其他類型不受影響。
UPDATE term t SET visibility='internal'
 WHERE t.term_type='attribute'
   AND NOT EXISTS (SELECT 1 FROM attribute_def a WHERE a.term_id=t.id AND a.kind IN ('dimension','time'))
   AND NOT EXISTS (SELECT 1 FROM alias_binding b WHERE b.term_id=t.id AND b.status='published');

-- 讓索引 worker 移除這些術語已有的搜尋文件，並推進詞典版本使引擎重新載入。
INSERT INTO outbox(entity, entity_id, event)
SELECT 'term', id, 'reindex' FROM term WHERE visibility='internal';

-- 舊快照沒有 visibility，按與上方相同的規則推導，使歷史發布的檢索範圍與當前一致。
CREATE OR REPLACE VIEW release_term AS
SELECT i.release_id, i.term_id AS id, i.version, t.domain_id, v.snapshot,
       v.snapshot->'term'->>'subject' AS subject_path, v.snapshot->'term'->>'term_type' AS term_type,
       v.snapshot->'term'->>'status' AS status, v.snapshot->'term'->>'name' AS name,
       v.snapshot->'term'->>'name_en' AS name_en,
       coalesce(v.snapshot->'term'->>'visibility',
         CASE WHEN v.snapshot->'term'->>'term_type'='attribute'
                   AND coalesce(v.snapshot#>>'{term,spec,kind}','') NOT IN ('dimension','time')
                   AND jsonb_array_length(coalesce(v.snapshot->'aliases','[]'::jsonb))=0
              THEN 'internal' ELSE 'public' END) AS visibility
FROM release_item i JOIN term_version v USING (term_id, version) JOIN term t ON t.id=i.term_id;

-- 已建好的發布索引移除 internal 術語的文件；其餘文件保留，不必重建。
DELETE FROM release_search_doc d USING release_term t
 WHERE t.release_id=d.release_id AND t.id=d.term_id AND t.visibility='internal';
