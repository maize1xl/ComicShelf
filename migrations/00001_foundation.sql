-- +goose Up
CREATE TABLE users (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 username text NOT NULL UNIQUE,
 password_hash text NOT NULL,
 is_admin boolean NOT NULL DEFAULT false,
 created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE system_settings (
 singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
 owner_id uuid REFERENCES users(id),
 site_name text NOT NULL DEFAULT 'ComicShelf' CHECK (length(trim(site_name)) BETWEEN 1 AND 60),
 theme text NOT NULL DEFAULT 'system' CHECK (theme IN ('system','light','dark')),
 show_status boolean NOT NULL DEFAULT true,
 revision bigint NOT NULL DEFAULT 1
);
INSERT INTO system_settings DEFAULT VALUES;
CREATE TABLE user_sessions (
 digest bytea PRIMARY KEY,
 user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 expires_at timestamptz NOT NULL
);
CREATE INDEX session_expiry ON user_sessions(expires_at);
CREATE TABLE settings_history (
 revision bigint PRIMARY KEY,
 actor uuid NOT NULL REFERENCES users(id),
 snapshot jsonb NOT NULL,
 changed_at timestamptz NOT NULL DEFAULT now()
);
-- +goose Down
DROP TABLE settings_history, user_sessions, system_settings, users;
