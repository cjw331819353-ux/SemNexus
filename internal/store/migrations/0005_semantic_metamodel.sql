-- 0005：統一語義元模型（M5.1）。術語仍是唯一的語義對象，按類型掛詳情表（見 docs/11-semantic-metamodel.md）。
-- 只新增表和列，不改寫現有數據；沒有詳情行的術語視為「未建模」，行為與之前一致。

-- 實體：粒度說明與主數據集
CREATE TABLE entity_def (
  term_id            BIGINT PRIMARY KEY REFERENCES term(id) ON DELETE CASCADE,
  grain              TEXT,
  primary_dataset_id BIGINT REFERENCES dataset(id) ON DELETE SET NULL
);

-- 屬性（attribute / dimension 術語）：所屬實體、種類、數據類型
CREATE TABLE attribute_def (
  term_id        BIGINT PRIMARY KEY REFERENCES term(id) ON DELETE CASCADE,
  entity_term_id BIGINT REFERENCES term(id) ON DELETE SET NULL,
  kind           VARCHAR(16) NOT NULL,
  data_type      VARCHAR(16),
  is_key         BOOLEAN NOT NULL DEFAULT false,
  unit           VARCHAR(32),
  time_grains    VARCHAR(16)[] NOT NULL DEFAULT '{}'
);
CREATE INDEX ix_attribute_def_entity ON attribute_def (entity_term_id);

-- 實體之間的結構關係：基數 + 關聯鍵（屬性 term_id 對）
CREATE TABLE entity_relation (
  id             BIGSERIAL PRIMARY KEY,
  from_entity_id BIGINT NOT NULL REFERENCES term(id) ON DELETE CASCADE,
  to_entity_id   BIGINT NOT NULL REFERENCES term(id) ON DELETE CASCADE,
  name           VARCHAR(64) NOT NULL,
  cardinality    VARCHAR(16) NOT NULL,
  join_keys      JSONB NOT NULL DEFAULT '[]',
  description    TEXT,
  created_by     VARCHAR(128),
  created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE (from_entity_id, to_entity_id, name)
);
CREATE INDEX ix_entity_relation_to ON entity_relation (to_entity_id);

-- 指標：原子（度量 + 聚合）/ 派生（原子 + 時間週期 + 修飾規則）/ 複合（指標公式）
CREATE TABLE metric_def (
  term_id            BIGINT PRIMARY KEY REFERENCES term(id) ON DELETE CASCADE,
  metric_kind        VARCHAR(16) NOT NULL,
  measure_attr_id    BIGINT REFERENCES term(id) ON DELETE SET NULL,
  aggregation        VARCHAR(16),
  base_metric_id     BIGINT REFERENCES term(id) ON DELETE SET NULL,
  time_period_id     BIGINT REFERENCES term(id) ON DELETE SET NULL,
  formula_expr       TEXT,
  additivity         VARCHAR(16),
  default_time_grain VARCHAR(16),
  unit               VARCHAR(32),
  format             VARCHAR(32),
  direction          VARCHAR(16)
);
CREATE TABLE metric_modifier (
  metric_term_id BIGINT NOT NULL REFERENCES term(id) ON DELETE CASCADE,
  rule_term_id   BIGINT NOT NULL REFERENCES term(id) ON DELETE CASCADE,
  ordinal        INT NOT NULL DEFAULT 0,
  PRIMARY KEY (metric_term_id, rule_term_id)
);
CREATE TABLE metric_dimension (
  metric_term_id BIGINT NOT NULL REFERENCES term(id) ON DELETE CASCADE,
  attr_term_id   BIGINT NOT NULL REFERENCES term(id) ON DELETE CASCADE,
  ordinal        INT NOT NULL DEFAULT 0,
  PRIMARY KEY (metric_term_id, attr_term_id)
);

-- 業務規則：結構化條件樹（葉子以屬性 term_id 引用）
CREATE TABLE rule_def (
  term_id        BIGINT PRIMARY KEY REFERENCES term(id) ON DELETE CASCADE,
  rule_kind      VARCHAR(16) NOT NULL,
  entity_term_id BIGINT REFERENCES term(id) ON DELETE SET NULL,
  condition      JSONB,
  severity       VARCHAR(16)
);

-- 依賴圖：由 spec 與語義關係推導，保存時重建；用於循環檢測、提交 / 審批校驗與後續影響分析
CREATE TABLE term_dependency (
  term_id    BIGINT NOT NULL REFERENCES term(id) ON DELETE CASCADE,
  depends_on BIGINT NOT NULL REFERENCES term(id) ON DELETE CASCADE,
  kind       VARCHAR(24) NOT NULL,
  PRIMARY KEY (term_id, depends_on, kind)
);
CREATE INDEX ix_term_dependency_target ON term_dependency (depends_on);

-- 通用語義關係對外開放：補 id、屬性與審計字段
ALTER TABLE term_relation ADD COLUMN id BIGSERIAL;
ALTER TABLE term_relation ADD CONSTRAINT uq_term_relation_id UNIQUE (id);
ALTER TABLE term_relation ADD COLUMN props JSONB NOT NULL DEFAULT '{}';
ALTER TABLE term_relation ADD COLUMN created_by VARCHAR(128);
ALTER TABLE term_relation ADD COLUMN created_at TIMESTAMPTZ NOT NULL DEFAULT now();
CREATE INDEX ix_term_relation_to ON term_relation (to_term_id);
