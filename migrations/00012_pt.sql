-- +goose Up
ALTER TABLE scan_tasks DROP CONSTRAINT scan_tasks_trigger_check;
ALTER TABLE scan_tasks ADD CONSTRAINT scan_tasks_trigger_check CHECK(trigger IN ('manual','schedule','retry','pt'));
CREATE TABLE pt_settings (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 enabled boolean NOT NULL DEFAULT false,
 downloader_url text NOT NULL DEFAULT '',
 username text NOT NULL DEFAULT '',
 password text NOT NULL DEFAULT '',
 save_path text NOT NULL DEFAULT '',
 revision bigint NOT NULL DEFAULT 1
);
INSERT INTO pt_settings(singleton) VALUES(true);
CREATE TABLE pt_feeds (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 name text NOT NULL,
 kind text NOT NULL CHECK(kind IN ('rss','torznab')),
 url text NOT NULL,
 keyword text NOT NULL DEFAULT '',
 enabled boolean NOT NULL DEFAULT false,
 interval_minutes integer NOT NULL DEFAULT 60 CHECK(interval_minutes BETWEEN 15 AND 10080),
 root_id uuid REFERENCES library_roots(id) ON DELETE SET NULL,
 remote_path text NOT NULL DEFAULT '',
 next_run_at timestamptz NOT NULL DEFAULT now(),
 last_run_at timestamptz,
 last_error text NOT NULL DEFAULT '',
 revision bigint NOT NULL DEFAULT 1,
 created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE pt_items (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 feed_id uuid NOT NULL REFERENCES pt_feeds(id) ON DELETE CASCADE,
 external_key text NOT NULL,
 title text NOT NULL,
 download_url text NOT NULL,
 size_bytes bigint NOT NULL DEFAULT 0,
 published text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),
 UNIQUE(feed_id,external_key)
);
CREATE TABLE pt_downloads (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 item_id uuid NOT NULL UNIQUE REFERENCES pt_items(id),
 root_id uuid REFERENCES library_roots(id) ON DELETE SET NULL,
 remote_path text NOT NULL DEFAULT '',
 downloader_url text NOT NULL,
 download_url text NOT NULL,
 save_path text NOT NULL,
 state text NOT NULL DEFAULT 'pending' CHECK(state IN ('pending','submitted','uncertain','completed','imported','ignored')),
 torrent_hash text NOT NULL DEFAULT '',
 progress double precision NOT NULL DEFAULT 0,
 note text NOT NULL DEFAULT '',
 scan_task_id uuid REFERENCES scan_tasks(id) ON DELETE SET NULL,
 requested_by uuid REFERENCES users(id) ON DELETE SET NULL,
 created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX pt_items_recent ON pt_items(created_at DESC,id);
CREATE INDEX pt_downloads_active ON pt_downloads(state,updated_at);
-- +goose Down
DROP TABLE pt_downloads;
DROP TABLE pt_items;
DROP TABLE pt_feeds;
DROP TABLE pt_settings;
