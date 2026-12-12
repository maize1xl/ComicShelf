-- +goose Up
ALTER TABLE users ADD COLUMN role text NOT NULL DEFAULT 'reader' CHECK(role IN ('admin','librarian','reader'));
ALTER TABLE users ADD COLUMN enabled boolean NOT NULL DEFAULT true;
ALTER TABLE users ADD COLUMN display_name text NOT NULL DEFAULT '' CHECK(length(display_name)<=80);
ALTER TABLE users ADD COLUMN revision bigint NOT NULL DEFAULT 1;
UPDATE users SET role='admin' WHERE is_admin;
CREATE TABLE user_library_access(user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,root_id uuid NOT NULL REFERENCES library_roots(id) ON DELETE CASCADE,PRIMARY KEY(user_id,root_id));
ALTER TABLE user_sessions ADD COLUMN id uuid NOT NULL DEFAULT gen_random_uuid() UNIQUE;
ALTER TABLE user_sessions ADD COLUMN created_at timestamptz NOT NULL DEFAULT now();
ALTER TABLE user_sessions ADD COLUMN user_agent text NOT NULL DEFAULT '';
ALTER TABLE user_sessions ADD COLUMN auth_method text NOT NULL DEFAULT 'local';
CREATE TABLE security_events(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,actor uuid REFERENCES users(id),action text NOT NULL,target text NOT NULL DEFAULT '',created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE oidc_settings(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),enabled boolean NOT NULL DEFAULT false,auto_login boolean NOT NULL DEFAULT false,auto_create boolean NOT NULL DEFAULT false,issuer text NOT NULL DEFAULT '',client_id text NOT NULL DEFAULT '',client_secret text NOT NULL DEFAULT '',redirect_uri text NOT NULL DEFAULT '',revision bigint NOT NULL DEFAULT 1);
INSERT INTO oidc_settings DEFAULT VALUES;
CREATE TABLE user_identities(id uuid PRIMARY KEY DEFAULT gen_random_uuid(),user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,issuer text NOT NULL,subject text NOT NULL,created_at timestamptz NOT NULL DEFAULT now(),UNIQUE(issuer,subject),UNIQUE(user_id,issuer));
CREATE TABLE oidc_transactions(state_hash bytea PRIMARY KEY,browser_hash bytea NOT NULL,nonce text NOT NULL,verifier text NOT NULL,return_path text NOT NULL,bind_user uuid REFERENCES users(id) ON DELETE CASCADE,bind_session bytea,config_revision bigint NOT NULL,expires_at timestamptz NOT NULL DEFAULT now()+interval '5 minutes');
CREATE INDEX oidc_transactions_expiry ON oidc_transactions(expires_at);
-- +goose Down
DROP TABLE oidc_transactions,user_identities,oidc_settings,security_events,user_library_access;
ALTER TABLE user_sessions DROP COLUMN id,DROP COLUMN created_at,DROP COLUMN user_agent,DROP COLUMN auth_method;
ALTER TABLE users DROP COLUMN role,DROP COLUMN enabled,DROP COLUMN display_name,DROP COLUMN revision;
