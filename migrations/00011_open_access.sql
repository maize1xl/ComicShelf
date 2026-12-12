-- +goose Up
CREATE TABLE integration_settings (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 api_enabled boolean NOT NULL DEFAULT false,
 mcp_enabled boolean NOT NULL DEFAULT false,
 write_enabled boolean NOT NULL DEFAULT false,
 revision bigint NOT NULL DEFAULT 1
);
INSERT INTO integration_settings DEFAULT VALUES;
CREATE TABLE api_tokens (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 name text NOT NULL CHECK(length(trim(name)) BETWEEN 1 AND 80),
 digest bytea NOT NULL UNIQUE,
 prefix text NOT NULL,
 scopes text[] NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),
 expires_at timestamptz NOT NULL,
 revoked_at timestamptz,
 last_used_at timestamptz
);
CREATE INDEX api_tokens_owner ON api_tokens(user_id,created_at DESC);
CREATE TABLE api_token_roots (
 token_id uuid NOT NULL REFERENCES api_tokens(id) ON DELETE CASCADE,
 root_id uuid NOT NULL REFERENCES library_roots(id) ON DELETE CASCADE,
 PRIMARY KEY(token_id,root_id)
);
-- +goose Down
DROP TABLE api_token_roots,api_tokens,integration_settings;
