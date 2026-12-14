-- +goose Up
CREATE TABLE nas_settings (singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 scan jsonb NOT NULL DEFAULT '{"mode":"quick","workers":1,"rate":50,"batch":32,"mib":1024,"autoHash":true,"yield":true,"notify":true,"recover":true,"attempts":3,"wait":30}',
 readers jsonb NOT NULL DEFAULT '{"komga":true,"atom":true,"json":true,"download":true,"origin":""}',
 retention integer NOT NULL DEFAULT 14 CHECK(retention BETWEEN 1 AND 90));
INSERT INTO nas_settings DEFAULT VALUES;
ALTER TABLE scan_tasks ADD COLUMN paused boolean NOT NULL DEFAULT false, ADD COLUMN available_at timestamptz NOT NULL DEFAULT now();
ALTER TABLE users ADD COLUMN reader_access boolean NOT NULL DEFAULT true;
CREATE TABLE reader_devices (id uuid PRIMARY KEY DEFAULT gen_random_uuid(), user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE, protocol text NOT NULL, client text NOT NULL, last_seen timestamptz NOT NULL DEFAULT now(), blocked boolean NOT NULL DEFAULT false, generation bigint NOT NULL DEFAULT 0, UNIQUE(user_id,protocol,client));
CREATE TABLE app_events (id bigserial PRIMARY KEY, occurred timestamptz NOT NULL DEFAULT now(), category text NOT NULL, level text NOT NULL, message text NOT NULL, actor uuid, device uuid, task text NOT NULL DEFAULT '', details jsonb NOT NULL DEFAULT '{}');
CREATE INDEX app_events_time ON app_events(occurred);
CREATE INDEX app_events_kind ON app_events(category,id DESC);
ALTER TABLE sources ADD COLUMN hash_after timestamptz NOT NULL DEFAULT '-infinity';
CREATE INDEX pending_digest ON sources(root_id,id) WHERE digest='' AND NOT missing AND issue='';
-- +goose Down
DROP INDEX pending_digest;
ALTER TABLE sources DROP COLUMN hash_after;
DROP TABLE app_events,reader_devices,nas_settings;
ALTER TABLE users DROP COLUMN reader_access;
ALTER TABLE scan_tasks DROP COLUMN paused,DROP COLUMN available_at;
