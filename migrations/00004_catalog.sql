-- +goose Up
ALTER TABLE library_roots DROP CONSTRAINT library_roots_status_check, ADD CONSTRAINT library_roots_status_check CHECK(status IN ('new','running','ready','offline','failed','empty','cancelled'));
ALTER TABLE sources ADD COLUMN stamp text NOT NULL DEFAULT '', ADD COLUMN digest text NOT NULL DEFAULT '', ADD COLUMN embedded jsonb NOT NULL DEFAULT '{}', ADD COLUMN manual jsonb, ADD COLUMN edit_version bigint NOT NULL DEFAULT 0, ADD COLUMN media_version bigint NOT NULL DEFAULT 1, ADD COLUMN encoding_hint text NOT NULL DEFAULT '';
CREATE INDEX source_digest ON sources(root_id,digest) WHERE digest<>'';
ALTER TABLE library_roots ADD COLUMN scan_note text NOT NULL DEFAULT '', ADD COLUMN scan_ms bigint NOT NULL DEFAULT 0, ADD COLUMN reused integer NOT NULL DEFAULT 0;
CREATE TABLE catalog_changes(id bigserial PRIMARY KEY, source_id uuid NOT NULL REFERENCES sources(id), actor uuid NOT NULL REFERENCES users(id), value jsonb, changed_at timestamptz NOT NULL DEFAULT now());
-- +goose Down
UPDATE library_roots SET status='failed' WHERE status='cancelled';
ALTER TABLE library_roots DROP CONSTRAINT library_roots_status_check, ADD CONSTRAINT library_roots_status_check CHECK(status IN ('new','running','ready','offline','failed','empty'));
DROP TABLE catalog_changes;
ALTER TABLE library_roots DROP COLUMN scan_note,DROP COLUMN scan_ms,DROP COLUMN reused;
DROP INDEX source_digest;
ALTER TABLE sources DROP COLUMN stamp,DROP COLUMN digest,DROP COLUMN embedded,DROP COLUMN manual,DROP COLUMN edit_version,DROP COLUMN media_version,DROP COLUMN encoding_hint;
