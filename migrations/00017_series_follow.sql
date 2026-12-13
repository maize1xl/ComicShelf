-- +goose Up
CREATE TABLE series_follows (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 series_id uuid NOT NULL REFERENCES shelf_series(id) ON DELETE CASCADE,
 edition_id uuid NOT NULL REFERENCES shelf_editions(id) ON DELETE CASCADE,
 enabled boolean NOT NULL DEFAULT true,
 since timestamptz NOT NULL DEFAULT now(),
 UNIQUE(user_id,series_id)
);
CREATE TABLE follow_matches (
 follow_id uuid NOT NULL REFERENCES series_follows(id) ON DELETE CASCADE,
 item_id uuid NOT NULL REFERENCES pt_items(id) ON DELETE CASCADE,
 title text NOT NULL,
 kind text NOT NULL,
 number text NOT NULL,
 language text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(follow_id,item_id)
);
CREATE INDEX follow_matches_recent ON follow_matches(follow_id,created_at DESC);
-- +goose Down
DROP TABLE follow_matches;
DROP TABLE series_follows;
