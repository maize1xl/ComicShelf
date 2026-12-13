-- +goose Up
CREATE TABLE pt_sites (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 name text NOT NULL CHECK(length(trim(name)) BETWEEN 1 AND 100),
 origin text NOT NULL DEFAULT '',
 enabled boolean NOT NULL DEFAULT false,
 search_kind text NOT NULL DEFAULT 'none' CHECK(search_kind IN ('none','torznab')),
 search_url text NOT NULL DEFAULT '',
 root_id uuid REFERENCES library_roots(id) ON DELETE SET NULL,
 remote_path text NOT NULL DEFAULT '',
 cookie_cipher text NOT NULL DEFAULT '',
 cookie_sync_enabled boolean NOT NULL DEFAULT false,
 last_checked_at timestamptz,
 last_error text NOT NULL DEFAULT '',
 revision bigint NOT NULL DEFAULT 1,
 created_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE pt_feeds ADD COLUMN site_id uuid REFERENCES pt_sites(id) ON DELETE RESTRICT;
ALTER TABLE pt_feeds ADD COLUMN rules jsonb NOT NULL DEFAULT '{}';
ALTER TABLE pt_feeds ADD COLUMN rules_user uuid REFERENCES users(id) ON DELETE SET NULL;
-- Preserve all old feeds. Their standalone behavior remains until explicitly linked.
CREATE INDEX pt_feeds_site ON pt_feeds(site_id);
ALTER TABLE pt_items ALTER COLUMN feed_id DROP NOT NULL;
ALTER TABLE pt_items ADD COLUMN site_id uuid REFERENCES pt_sites(id) ON DELETE RESTRICT;
ALTER TABLE pt_items ADD CONSTRAINT pt_items_origin_check CHECK ((feed_id IS NOT NULL) <> (site_id IS NOT NULL));
CREATE UNIQUE INDEX pt_items_live_key ON pt_items(site_id,external_key) WHERE site_id IS NOT NULL;
ALTER TABLE pt_downloads ADD COLUMN download_speed bigint NOT NULL DEFAULT 0;
ALTER TABLE pt_downloads ADD COLUMN upload_speed bigint NOT NULL DEFAULT 0;
ALTER TABLE pt_downloads ADD COLUMN eta bigint NOT NULL DEFAULT 0;
ALTER TABLE pt_downloads ADD COLUMN category text NOT NULL DEFAULT '';
ALTER TABLE pt_downloads ADD COLUMN tags text NOT NULL DEFAULT '';
ALTER TABLE pt_downloads ADD COLUMN content_relative text NOT NULL DEFAULT '';
ALTER TABLE pt_downloads ADD COLUMN import_state text NOT NULL DEFAULT 'pending' CHECK(import_state IN ('pending','scanning','indexed','failed','unmapped'));
ALTER TABLE pt_downloads ADD COLUMN result_series_id uuid REFERENCES shelf_series(id) ON DELETE SET NULL;
UPDATE pt_downloads SET import_state='scanning' WHERE state='imported';
CREATE TABLE pt_download_requests (
 download_id uuid NOT NULL REFERENCES pt_downloads(id) ON DELETE CASCADE,
 user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(download_id,user_id)
);
INSERT INTO pt_download_requests(download_id,user_id) SELECT id,requested_by FROM pt_downloads WHERE requested_by IS NOT NULL;
CREATE TABLE series_metadata (
 series_id uuid PRIMARY KEY REFERENCES shelf_series(id) ON DELETE CASCADE,
 genres text[] NOT NULL DEFAULT '{}',
 styles text[] NOT NULL DEFAULT '{}',
 work_type text NOT NULL DEFAULT 'unknown',
 rating text NOT NULL DEFAULT 'unknown' CHECK(rating IN ('unknown','general','adult')),
 manual_confirmed boolean NOT NULL DEFAULT false,
 revision bigint NOT NULL DEFAULT 1,
 updated_at timestamptz NOT NULL DEFAULT now(),
 updated_by uuid REFERENCES users(id) ON DELETE SET NULL
);
CREATE TABLE edition_metadata (
 edition_id uuid PRIMARY KEY REFERENCES shelf_editions(id) ON DELETE CASCADE,
 language text NOT NULL DEFAULT 'unknown' CHECK(language IN ('unknown','zh-Hans','zh-Hant','ja','multi','other')),
 provenance text NOT NULL DEFAULT '',
 manual_confirmed boolean NOT NULL DEFAULT false,
 revision bigint NOT NULL DEFAULT 1,
 updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE classification_rules (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 name text NOT NULL,
 keywords text[] NOT NULL DEFAULT '{}',
 exclude_words text[] NOT NULL DEFAULT '{}',
 dimension text NOT NULL CHECK(dimension IN ('genre','style','work_type','rating')),
 label text NOT NULL,
 priority integer NOT NULL DEFAULT 0,
 enabled boolean NOT NULL DEFAULT true,
 revision bigint NOT NULL DEFAULT 1,
 created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE metadata_suggestions (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 series_id uuid NOT NULL REFERENCES shelf_series(id) ON DELETE CASCADE,
 source text NOT NULL CHECK(source IN ('rule','ai')),
 value jsonb NOT NULL,
 evidence jsonb NOT NULL DEFAULT '[]',
 state text NOT NULL DEFAULT 'pending' CHECK(state IN ('pending','accepted','rejected','auto_adult')),
 checked_at timestamptz NOT NULL DEFAULT now(),
 reviewed_at timestamptz,
 reviewed_by uuid REFERENCES users(id) ON DELETE SET NULL
);
CREATE INDEX metadata_suggestions_pending ON metadata_suggestions(series_id,state);
CREATE TABLE user_notices (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 user_id uuid REFERENCES users(id) ON DELETE CASCADE,
 kind text NOT NULL,
 title text NOT NULL,
 message text NOT NULL DEFAULT '',
 target_id uuid,
 event_key text NOT NULL UNIQUE,
 created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE user_notice_reads (
 notice_id uuid NOT NULL REFERENCES user_notices(id) ON DELETE CASCADE,
 user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 read_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(notice_id,user_id)
);
CREATE TABLE pt_cookie_config (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 enabled boolean NOT NULL DEFAULT false,
 endpoint text NOT NULL DEFAULT '',
 credentials text NOT NULL DEFAULT '',
 interval_minutes integer NOT NULL DEFAULT 60 CHECK(interval_minutes BETWEEN 15 AND 10080),
 next_run timestamptz NOT NULL DEFAULT now(),
 last_run timestamptz,
 last_error text NOT NULL DEFAULT '',
 revision bigint NOT NULL DEFAULT 1
);
INSERT INTO pt_cookie_config DEFAULT VALUES;
CREATE TABLE ai_retries (
 series_id uuid PRIMARY KEY REFERENCES shelf_series(id) ON DELETE CASCADE,
 retry_at timestamptz NOT NULL
);
CREATE TABLE ai_settings (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 enabled boolean NOT NULL DEFAULT false,
 auto_check boolean NOT NULL DEFAULT false,
 auto_adult boolean NOT NULL DEFAULT false,
 enabled_since timestamptz,
 endpoint text NOT NULL DEFAULT '',
 model text NOT NULL DEFAULT '',
 search_url text NOT NULL DEFAULT '',
 sealed_key text NOT NULL DEFAULT '',
 revision bigint NOT NULL DEFAULT 1,
 last_error text NOT NULL DEFAULT '',
 next_run timestamptz NOT NULL DEFAULT now()
);
INSERT INTO ai_settings DEFAULT VALUES;
CREATE INDEX ai_review_queue ON metadata_suggestions(checked_at DESC) WHERE source='ai';
-- +goose Down
DROP TABLE ai_retries,ai_settings,pt_cookie_config;
DROP TABLE user_notice_reads,user_notices,metadata_suggestions,classification_rules,edition_metadata,series_metadata;
DROP TABLE pt_download_requests;
ALTER TABLE pt_downloads DROP COLUMN download_speed,DROP COLUMN upload_speed,DROP COLUMN eta,DROP COLUMN category,DROP COLUMN tags,DROP COLUMN content_relative,DROP COLUMN import_state,DROP COLUMN result_series_id;
DELETE FROM pt_downloads WHERE item_id IN (SELECT id FROM pt_items WHERE site_id IS NOT NULL);
DELETE FROM pt_items WHERE site_id IS NOT NULL;
ALTER TABLE pt_items DROP CONSTRAINT pt_items_origin_check;
ALTER TABLE pt_items DROP COLUMN site_id;
ALTER TABLE pt_items ALTER COLUMN feed_id SET NOT NULL;
ALTER TABLE pt_feeds DROP COLUMN site_id,DROP COLUMN rules,DROP COLUMN rules_user;
DROP TABLE pt_sites;
