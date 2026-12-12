-- +goose Up
ALTER TABLE reading_progress ADD COLUMN state text NOT NULL DEFAULT 'reading' CHECK(state IN ('unread','reading','completed'));
UPDATE reading_progress SET state='completed' WHERE completed;
CREATE TABLE reader_preferences (
 user_id uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
 mode text NOT NULL DEFAULT 'single' CHECK(mode IN ('single','double','continuous')),
 direction text NOT NULL DEFAULT 'rtl' CHECK(direction IN ('rtl','ltr')),
 fit text NOT NULL DEFAULT 'width' CHECK(fit IN ('contain','width','original')),
 zoom integer NOT NULL DEFAULT 100 CHECK(zoom BETWEEN 50 AND 200),
 revision bigint NOT NULL DEFAULT 1
);
CREATE TABLE personal_favorites (
 user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 series_id uuid NOT NULL REFERENCES shelf_series(id),
 created_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY(user_id,series_id)
);
CREATE TABLE personal_lists (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 80),
 revision bigint NOT NULL DEFAULT 1,
 updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX personal_lists_user ON personal_lists(user_id,updated_at DESC);
CREATE TABLE personal_list_items (
 list_id uuid NOT NULL REFERENCES personal_lists(id) ON DELETE CASCADE,
 series_id uuid NOT NULL REFERENCES shelf_series(id),
 position integer NOT NULL CHECK(position>=0), PRIMARY KEY(list_id,series_id)
);
CREATE TABLE personal_bookmarks (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 book_id uuid NOT NULL REFERENCES shelf_books(id),
 source_id uuid NOT NULL REFERENCES sources(id),
 media_version bigint NOT NULL,
 page integer NOT NULL CHECK(page>=1),
 offset_ratio double precision NOT NULL CHECK(offset_ratio BETWEEN 0 AND 1),
 locator text NOT NULL DEFAULT '',
 note text NOT NULL DEFAULT '' CHECK(length(note)<=500),
 created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX personal_bookmarks_user ON personal_bookmarks(user_id,created_at DESC);
CREATE TABLE reading_daily (
 user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 book_id uuid NOT NULL REFERENCES shelf_books(id),
 day date NOT NULL,
 page integer NOT NULL,
 last_read_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(user_id,book_id,day)
);
CREATE INDEX reading_daily_user ON reading_daily(user_id,last_read_at DESC);
-- +goose Down
DROP TABLE reading_daily,personal_bookmarks,personal_list_items,personal_lists,personal_favorites,reader_preferences;
ALTER TABLE reading_progress DROP COLUMN state;
