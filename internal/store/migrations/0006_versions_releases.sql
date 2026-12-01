-- 0006：元模型的版本與發布（M5.2，docs/11-semantic-metamodel.md 第 6 節）。
-- 已發布術語的修改先存為待審修訂（term_revision），審批後才生效並升版本；每次審批寫一份自包含快照（term_version）；
-- 業務域可以把當前全部已發布術語的版本凍結為一次語義模型發布（semantic_release + release_item）。

-- 已發布術語的待審修訂：每個術語最多一份；patch 是累積的局部修改（字段 + spec）
CREATE TABLE term_revision (
  term_id      BIGINT PRIMARY KEY REFERENCES term(id) ON DELETE CASCADE,
  patch        JSONB NOT NULL,
  change_note  TEXT,
  status       VARCHAR(16) NOT NULL DEFAULT 'draft',   -- draft | in_review
  base_version INT NOT NULL,
  created_by   VARCHAR(128),
  updated_by   VARCHAR(128),
  created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- 對象版本快照：術語 + spec + 已發布別名 + 綁定 + 出向語義關係，自包含
CREATE TABLE term_version (
  term_id     BIGINT NOT NULL REFERENCES term(id) ON DELETE CASCADE,
  version     INT NOT NULL,
  snapshot    JSONB NOT NULL,
  change_note TEXT,
  approved_by VARCHAR(128),
  approved_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (term_id, version)
);

-- 語義模型發布
CREATE TABLE semantic_release (
  id         BIGSERIAL PRIMARY KEY,
  domain_id  BIGINT NOT NULL REFERENCES business_domain(id) ON DELETE CASCADE,
  tag        VARCHAR(64) NOT NULL,
  notes      TEXT,
  status     VARCHAR(16) NOT NULL DEFAULT 'active',     -- active | retired
  created_by VARCHAR(128),
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE (domain_id, tag)
);

-- 發布包含的對象版本；跨域依賴按閉包一併凍結
CREATE TABLE release_item (
  release_id BIGINT NOT NULL REFERENCES semantic_release(id) ON DELETE CASCADE,
  term_id    BIGINT NOT NULL,
  version    INT NOT NULL,
  PRIMARY KEY (release_id, term_id),
  FOREIGN KEY (term_id, version) REFERENCES term_version (term_id, version) ON DELETE CASCADE
);
CREATE INDEX ix_release_item_term ON release_item (term_id);
