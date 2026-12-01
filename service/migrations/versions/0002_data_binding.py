"""data binding layer: data sources, sync runs, table / API field metadata

Revision ID: 0002
Revises: 0001
Create Date: 2026-12-01
"""

from alembic import op

revision = "0002"
down_revision = "0001"
branch_labels = None
depends_on = None


def upgrade() -> None:
    op.execute("""
    CREATE TABLE data_source (
      id                    BIGSERIAL PRIMARY KEY,
      code                  VARCHAR(64)  NOT NULL UNIQUE,
      name                  VARCHAR(128) NOT NULL,
      kind                  VARCHAR(16)  NOT NULL,          -- sql | openapi
      description           TEXT,
      domain_id             BIGINT REFERENCES business_domain(id),
      config                JSONB NOT NULL DEFAULT '{}',    -- 非敏感配置
      credential_ref        VARCHAR(256),                   -- 憑據引用，如 env:VAR（不存明文）
      sync_interval_minutes INT,
      status                VARCHAR(16) NOT NULL DEFAULT 'active',
      last_sync_at          TIMESTAMPTZ,
      last_sync_status      VARCHAR(16),
      created_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
      updated_at            TIMESTAMPTZ NOT NULL DEFAULT now()
    );

    CREATE TABLE sync_run (
      id             BIGSERIAL PRIMARY KEY,
      data_source_id BIGINT NOT NULL REFERENCES data_source(id) ON DELETE CASCADE,
      status         VARCHAR(16) NOT NULL,                  -- running | success | failed
      dry_run        BOOLEAN NOT NULL DEFAULT false,
      stats          JSONB NOT NULL DEFAULT '{}',
      error          TEXT,
      triggered_by   VARCHAR(128),
      started_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
      finished_at    TIMESTAMPTZ
    );
    CREATE INDEX ix_sync_run_source ON sync_run (data_source_id, started_at DESC);

    ALTER TABLE dataset
      ADD COLUMN data_source_id BIGINT REFERENCES data_source(id),
      ADD COLUMN kind           VARCHAR(16) NOT NULL DEFAULT 'table',   -- table | view | api
      ADD COLUMN props          JSONB NOT NULL DEFAULT '{}',          -- api: method / path / base_url
      ADD COLUMN sync_state     VARCHAR(16) NOT NULL DEFAULT 'active',-- active | missing
      ADD COLUMN synced_at      TIMESTAMPTZ;
    ALTER TABLE dataset DROP CONSTRAINT IF EXISTS dataset_schema_name_table_name_key;
    CREATE UNIQUE INDEX ux_dataset_source_name
      ON dataset (data_source_id, schema_name, table_name) NULLS NOT DISTINCT;

    ALTER TABLE dataset_field
      ADD COLUMN location   VARCHAR(16) NOT NULL DEFAULT 'column',  -- column | query | path | header | cookie | body | response
      ADD COLUMN json_path  VARCHAR(512),                           -- API 字段在請求體 / 響應中的路徑
      ADD COLUMN required   BOOLEAN NOT NULL DEFAULT false,
      ADD COLUMN ordinal    INT,
      ADD COLUMN props      JSONB NOT NULL DEFAULT '{}',            -- primary_key / enum / format ...
      ADD COLUMN sync_state VARCHAR(16) NOT NULL DEFAULT 'active',
      ALTER COLUMN data_type TYPE VARCHAR(256);
    """)


def downgrade() -> None:
    op.execute("""
    ALTER TABLE dataset_field
      DROP COLUMN location, DROP COLUMN json_path, DROP COLUMN required,
      DROP COLUMN ordinal, DROP COLUMN props, DROP COLUMN sync_state;
    DROP INDEX IF EXISTS ux_dataset_source_name;
    ALTER TABLE dataset
      DROP COLUMN data_source_id, DROP COLUMN kind, DROP COLUMN props,
      DROP COLUMN sync_state, DROP COLUMN synced_at;
    ALTER TABLE dataset ADD CONSTRAINT dataset_schema_name_table_name_key
      UNIQUE NULLS NOT DISTINCT (schema_name, table_name);
    DROP TABLE IF EXISTS sync_run, data_source;
    """)
