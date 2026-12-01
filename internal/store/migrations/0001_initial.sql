-- 0001：初始表：業務域、主題域、術語、別名、綁定、搜尋文件、outbox 等
-- 由原 Alembic 遷移（service/migrations/versions）以 offline 模式導出；{{EMBEDDING_DIM}} 在執行時替換為 SEMNEXUS_EMBEDDING_DIM。

CREATE EXTENSION IF NOT EXISTS vector;

CREATE EXTENSION IF NOT EXISTS pg_trgm;

CREATE TABLE business_domain (
      id          BIGSERIAL PRIMARY KEY,
      code        VARCHAR(64)  NOT NULL UNIQUE,
      name        VARCHAR(128) NOT NULL,
      description TEXT,
      owner       VARCHAR(128),
      status      VARCHAR(16)  NOT NULL DEFAULT 'active',
      created_at TIMESTAMPTZ NOT NULL DEFAULT now(), updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
    );

    CREATE TABLE subject_area (
      id          BIGSERIAL PRIMARY KEY,
      domain_id   BIGINT NOT NULL REFERENCES business_domain(id),
      parent_id   BIGINT REFERENCES subject_area(id),
      code        VARCHAR(64)  NOT NULL,
      name        VARCHAR(128) NOT NULL,
      path        VARCHAR(512) NOT NULL,
      description TEXT,
      sort_order  INT NOT NULL DEFAULT 0,
      status      VARCHAR(16) NOT NULL DEFAULT 'active',
      created_at TIMESTAMPTZ NOT NULL DEFAULT now(), updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
      UNIQUE (domain_id, code)
    );
    CREATE INDEX ix_subject_area_path ON subject_area (path text_pattern_ops);

    CREATE TABLE term (
      id          BIGSERIAL PRIMARY KEY,
      domain_id   BIGINT NOT NULL REFERENCES business_domain(id),
      subject_id  BIGINT REFERENCES subject_area(id),
      code        VARCHAR(128) NOT NULL,
      name        VARCHAR(256) NOT NULL,
      name_en     VARCHAR(256),
      term_type   VARCHAR(32)  NOT NULL,
      definition  TEXT,
      formula     TEXT,
      owner       VARCHAR(128),
      status      VARCHAR(16) NOT NULL DEFAULT 'draft',
      version     INT NOT NULL DEFAULT 1,
      replaced_by BIGINT REFERENCES term(id),
      extra       JSONB NOT NULL DEFAULT '{}',
      created_by  VARCHAR(128),
      updated_by  VARCHAR(128),
      created_at TIMESTAMPTZ NOT NULL DEFAULT now(), updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
      UNIQUE (domain_id, code)
    );
    CREATE INDEX ix_term_status ON term (status);
    CREATE INDEX ix_term_name_trgm ON term USING GIN (name gin_trgm_ops);

    CREATE TABLE alias (
      id        BIGSERIAL PRIMARY KEY,
      text      VARCHAR(256) NOT NULL,
      text_norm VARCHAR(256) NOT NULL UNIQUE,
      pinyin    VARCHAR(512)
    );
    CREATE INDEX ix_alias_pinyin ON alias (pinyin);

    CREATE TABLE alias_binding (
      id               BIGSERIAL PRIMARY KEY,
      alias_id         BIGINT NOT NULL REFERENCES alias(id),
      term_id          BIGINT NOT NULL REFERENCES term(id) ON DELETE CASCADE,
      alias_type       VARCHAR(32) NOT NULL,
      scope_domain_id  BIGINT REFERENCES business_domain(id),
      scope_subject_id BIGINT REFERENCES subject_area(id),
      weight           REAL NOT NULL DEFAULT 1.0,
      source           VARCHAR(32) NOT NULL DEFAULT 'manual',
      status           VARCHAR(16) NOT NULL DEFAULT 'draft',
      created_at TIMESTAMPTZ NOT NULL DEFAULT now(), updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
      UNIQUE NULLS NOT DISTINCT (alias_id, term_id, scope_domain_id, scope_subject_id)
    );
    CREATE INDEX ix_alias_binding_term ON alias_binding (term_id);

    CREATE TABLE dataset (
      id          BIGSERIAL PRIMARY KEY,
      source      VARCHAR(64),
      schema_name VARCHAR(128),
      table_name  VARCHAR(256) NOT NULL,
      description TEXT,
      domain_id   BIGINT REFERENCES business_domain(id),
      created_at TIMESTAMPTZ NOT NULL DEFAULT now(), updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
      UNIQUE NULLS NOT DISTINCT (schema_name, table_name)
    );

    CREATE TABLE dataset_field (
      id          BIGSERIAL PRIMARY KEY,
      dataset_id  BIGINT NOT NULL REFERENCES dataset(id) ON DELETE CASCADE,
      name        VARCHAR(256) NOT NULL,
      data_type   VARCHAR(64),
      description TEXT,
      UNIQUE (dataset_id, name)
    );

    CREATE TABLE field_binding (
      id          BIGSERIAL PRIMARY KEY,
      term_id     BIGINT NOT NULL REFERENCES term(id) ON DELETE CASCADE,
      field_id    BIGINT NOT NULL REFERENCES dataset_field(id) ON DELETE CASCADE,
      role        VARCHAR(16) NOT NULL,
      expression  TEXT,
      filter_expr TEXT,
      is_primary  BOOLEAN NOT NULL DEFAULT false,
      created_at TIMESTAMPTZ NOT NULL DEFAULT now(), updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
    );
    CREATE INDEX ix_field_binding_term ON field_binding (term_id);

    CREATE TABLE value_mapping (
      id           BIGSERIAL PRIMARY KEY,
      term_id      BIGINT NOT NULL REFERENCES term(id) ON DELETE CASCADE,
      field_id     BIGINT NOT NULL REFERENCES dataset_field(id) ON DELETE CASCADE,
      operator     VARCHAR(16) NOT NULL DEFAULT 'eq',
      match_values JSONB NOT NULL,
      display      VARCHAR(256),
      created_at TIMESTAMPTZ NOT NULL DEFAULT now(), updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
    );
    CREATE INDEX ix_value_mapping_term ON value_mapping (term_id);

    CREATE TABLE term_relation (
      from_term_id BIGINT NOT NULL REFERENCES term(id) ON DELETE CASCADE,
      to_term_id   BIGINT NOT NULL REFERENCES term(id) ON DELETE CASCADE,
      rel_type     VARCHAR(16) NOT NULL,
      PRIMARY KEY (from_term_id, to_term_id, rel_type)
    );

    CREATE TABLE search_doc (
      id              BIGSERIAL PRIMARY KEY,
      term_id         BIGINT NOT NULL REFERENCES term(id) ON DELETE CASCADE,
      doc_kind        VARCHAR(16) NOT NULL,
      ref_id          BIGINT,
      domain_id       BIGINT NOT NULL,
      scope_domain_id BIGINT,
      subject_path    VARCHAR(512),
      term_type       VARCHAR(32) NOT NULL,
      content         TEXT NOT NULL,
      tsv             TSVECTOR,
      embedding       VECTOR({{EMBEDDING_DIM}}),
      embedding_model VARCHAR(64),
      status          VARCHAR(16) NOT NULL
    );
    CREATE INDEX ix_search_doc_term ON search_doc (term_id);
    CREATE INDEX ix_search_doc_tsv ON search_doc USING GIN (tsv);
    CREATE INDEX ix_search_doc_trgm ON search_doc USING GIN (content gin_trgm_ops);
    CREATE INDEX ix_search_doc_emb ON search_doc
      USING hnsw (embedding vector_cosine_ops) WITH (m = 16, ef_construction = 200);

    CREATE TABLE alias_suggestion (
      id              BIGSERIAL PRIMARY KEY,
      alias_text      VARCHAR(256) NOT NULL,
      term_id         BIGINT NOT NULL REFERENCES term(id) ON DELETE CASCADE,
      scope_domain_id BIGINT REFERENCES business_domain(id),
      alias_type      VARCHAR(32) NOT NULL DEFAULT 'slang',
      reason          TEXT,
      source          VARCHAR(32) NOT NULL DEFAULT 'api',
      status          VARCHAR(16) NOT NULL DEFAULT 'pending',
      created_by      VARCHAR(128),
      reviewed_by     VARCHAR(128),
      created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
      reviewed_at     TIMESTAMPTZ
    );
    CREATE INDEX ix_alias_suggestion_status ON alias_suggestion (status);

    CREATE TABLE query_log (
      id         UUID PRIMARY KEY,
      kind       VARCHAR(16) NOT NULL,
      query      TEXT NOT NULL,
      request    JSONB NOT NULL,
      response   JSONB NOT NULL,
      took_ms    INT NOT NULL,
      principal  VARCHAR(128),
      created_at TIMESTAMPTZ NOT NULL DEFAULT now()
    );
    CREATE INDEX ix_query_log_created ON query_log (created_at);

    CREATE TABLE feedback (
      id              BIGSERIAL PRIMARY KEY,
      query_id        UUID NOT NULL REFERENCES query_log(id),
      entity_index    INT,
      accepted        BOOLEAN NOT NULL,
      correct_term_id BIGINT REFERENCES term(id),
      comment         TEXT,
      principal       VARCHAR(128),
      created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
    );

    CREATE TABLE outbox (
      id           BIGSERIAL PRIMARY KEY,
      entity       VARCHAR(32) NOT NULL,
      entity_id    BIGINT NOT NULL,
      event        VARCHAR(32) NOT NULL,
      attempts     INT NOT NULL DEFAULT 0,
      last_error   TEXT,
      created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
      processed_at TIMESTAMPTZ
    );
    CREATE INDEX ix_outbox_pending ON outbox (id) WHERE processed_at IS NULL;

    CREATE TABLE lexicon_state (
      id         INT PRIMARY KEY,
      version    BIGINT NOT NULL,
      updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
    );
    INSERT INTO lexicon_state (id, version) VALUES (1, 0);

    CREATE TABLE audit_log (
      id         BIGSERIAL PRIMARY KEY,
      actor      VARCHAR(128),
      action     VARCHAR(64) NOT NULL,
      entity     VARCHAR(32) NOT NULL,
      entity_id  BIGINT,
      payload    JSONB,
      created_at TIMESTAMPTZ NOT NULL DEFAULT now()
    );;
