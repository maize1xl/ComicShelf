-- +goose Up
CREATE TABLE shelf_series (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 root_id uuid NOT NULL REFERENCES library_roots(id),
 match_key text NOT NULL,
 title text NOT NULL CHECK(length(trim(title)) BETWEEN 1 AND 300),
 author text NOT NULL DEFAULT '',
 description text NOT NULL DEFAULT '',
 aliases text[] NOT NULL DEFAULT '{}',
 tags text[] NOT NULL DEFAULT '{}',
 status text NOT NULL DEFAULT '',
 cover_source uuid REFERENCES sources(id),
 cover_data bytea,
 merged_into uuid REFERENCES shelf_series(id),
 revision bigint NOT NULL DEFAULT 0,
 created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now(),
 UNIQUE(root_id,match_key)
);
CREATE TABLE shelf_editions (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 series_id uuid NOT NULL REFERENCES shelf_series(id),
 name text NOT NULL DEFAULT '',
 publisher text NOT NULL DEFAULT '',
 language text NOT NULL DEFAULT '',
 UNIQUE(series_id,name,publisher,language)
);
CREATE TABLE shelf_books (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 edition_id uuid NOT NULL REFERENCES shelf_editions(id),
 match_key text NOT NULL,
 number text NOT NULL DEFAULT '',
 kind text NOT NULL DEFAULT '',
 position double precision NOT NULL DEFAULT 0,
 created_at timestamptz NOT NULL DEFAULT now(),
 UNIQUE(edition_id,match_key)
);
ALTER TABLE sources ADD COLUMN book_id uuid REFERENCES shelf_books(id),
 ADD COLUMN indexed_at timestamptz NOT NULL DEFAULT now();
CREATE INDEX sources_book ON sources(book_id);
CREATE INDEX shelf_series_recent ON shelf_series(updated_at DESC);
-- +goose Down
ALTER TABLE sources DROP COLUMN book_id, DROP COLUMN indexed_at;
DROP TABLE shelf_books,shelf_editions,shelf_series;
