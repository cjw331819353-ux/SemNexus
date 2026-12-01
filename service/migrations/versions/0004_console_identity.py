"""管理端帳號、一次性啟用連結、登入工作階段與 OIDC 授權請求。"""

from alembic import op

revision = "0004"
down_revision = "0003"
branch_labels = None
depends_on = None


def upgrade() -> None:
    """建立獨立的身分資料表。既有 API 用戶端繼續使用原有憑據。"""
    op.execute("""
        CREATE TABLE console_accounts (
            id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
            username text UNIQUE,
            display_name text NOT NULL,
            issuer text,
            subject text,
            role text NOT NULL CHECK (role IN ('reader','writer','reviewer','admin')),
            enabled boolean NOT NULL DEFAULT true,
            password_hash text,
            failures integer NOT NULL DEFAULT 0,
            locked_until timestamptz,
            UNIQUE (issuer, subject),
            CHECK ((username IS NOT NULL AND issuer IS NULL AND subject IS NULL)
                OR (username IS NULL AND issuer IS NOT NULL AND subject IS NOT NULL AND password_hash IS NULL))
        )
    """)
    op.execute("""
        CREATE TABLE console_sessions (
            token_hash bytea PRIMARY KEY,
            account_id uuid NOT NULL REFERENCES console_accounts ON DELETE CASCADE,
            expires_at timestamptz NOT NULL
        )
    """)
    op.execute("CREATE INDEX console_sessions_account ON console_sessions (account_id)")
    op.execute("CREATE INDEX console_sessions_expiry ON console_sessions (expires_at)")
    op.execute("""
        CREATE TABLE console_invitations (
            token_hash bytea PRIMARY KEY,
            account_id uuid UNIQUE NOT NULL REFERENCES console_accounts ON DELETE CASCADE,
            expires_at timestamptz NOT NULL
        )
    """)
    op.execute("""
        CREATE TABLE console_oidc_flows (
            state_hash bytea PRIMARY KEY,
            browser_hash bytea NOT NULL,
            nonce text NOT NULL,
            verifier text NOT NULL,
            return_path text NOT NULL,
            expires_at timestamptz NOT NULL
        )
    """)
    op.execute("CREATE INDEX console_oidc_expiry ON console_oidc_flows (expires_at)")


def downgrade() -> None:
    """依外鍵順序移除身分資料表，業務資料與索引獨立保留。"""
    for table in ("console_oidc_flows", "console_invitations", "console_sessions", "console_accounts"):
        op.execute(f"DROP TABLE {table}")
