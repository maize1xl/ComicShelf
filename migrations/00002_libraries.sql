-- +goose Up
CREATE TABLE libraries (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 name text NOT NULL UNIQUE CHECK (length(trim(name)) BETWEEN 1 AND 60),
 created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE library_roots (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 library_id uuid NOT NULL REFERENCES libraries(id),
 root_path text NOT NULL UNIQUE,
 status text NOT NULL DEFAULT 'new' CHECK (status IN ('new','running','ready','offline','failed','empty')),
 started_at timestamptz,
 scanned_at timestamptz,
 scan_id uuid
);
CREATE TABLE sources (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 root_id uuid NOT NULL REFERENCES library_roots(id),
 relative_path text NOT NULL,
 format text NOT NULL,
 page_count integer NOT NULL CHECK(page_count >= 0),
 entries jsonb NOT NULL DEFAULT '[]',
 issue text NOT NULL DEFAULT '',
 missing boolean NOT NULL DEFAULT false,
 UNIQUE(root_id,relative_path)
);
-- +goose Down
DROP TABLE sources,library_roots,libraries;
