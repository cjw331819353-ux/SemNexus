-- 0004：管理端帳號、會話、邀請與 OIDC 流程
-- 由原 Alembic 遷移以 offline 模式導出。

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
        );

CREATE TABLE console_sessions (
            token_hash bytea PRIMARY KEY,
            account_id uuid NOT NULL REFERENCES console_accounts ON DELETE CASCADE,
            expires_at timestamptz NOT NULL
        );

CREATE INDEX console_sessions_account ON console_sessions (account_id);

CREATE INDEX console_sessions_expiry ON console_sessions (expires_at);

CREATE TABLE console_invitations (
            token_hash bytea PRIMARY KEY,
            account_id uuid UNIQUE NOT NULL REFERENCES console_accounts ON DELETE CASCADE,
            expires_at timestamptz NOT NULL
        );

CREATE TABLE console_oidc_flows (
            state_hash bytea PRIMARY KEY,
            browser_hash bytea NOT NULL,
            nonce text NOT NULL,
            verifier text NOT NULL,
            return_path text NOT NULL,
            expires_at timestamptz NOT NULL
        );

CREATE INDEX console_oidc_expiry ON console_oidc_flows (expires_at);
