-- +goose Up
ALTER TABLE shelf_series ADD COLUMN chinese_title text NOT NULL DEFAULT '' CHECK(length(chinese_title)<=300),
 ADD COLUMN translation_note text NOT NULL DEFAULT '' CHECK(length(translation_note)<=300);
CREATE TABLE reading_progress (
 user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 book_id uuid NOT NULL REFERENCES shelf_books(id),
 source_id uuid NOT NULL REFERENCES sources(id),
 media_version bigint NOT NULL,
 page integer NOT NULL CHECK(page >= 1),
 offset_ratio double precision NOT NULL DEFAULT 0 CHECK(offset_ratio BETWEEN 0 AND 1),
 locator text NOT NULL DEFAULT '',
 completed boolean NOT NULL DEFAULT false,
 mode text NOT NULL DEFAULT 'single' CHECK(mode IN ('single','double','continuous')),
 direction text NOT NULL DEFAULT 'rtl' CHECK(direction IN ('rtl','ltr')),
 fit text NOT NULL DEFAULT 'contain' CHECK(fit IN ('contain','width','original')),
 revision bigint NOT NULL DEFAULT 1,
 updated_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(user_id,book_id)
);
CREATE INDEX reading_progress_recent ON reading_progress(user_id,updated_at DESC);
-- +goose Down
DROP TABLE reading_progress;
ALTER TABLE shelf_series DROP COLUMN chinese_title, DROP COLUMN translation_note;
