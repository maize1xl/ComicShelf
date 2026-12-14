-- +goose Up
-- Only the current scan token may publish rows. An interrupted scan can supply fingerprints to its successor.
CREATE TABLE scan_checkpoints (
 root_id uuid NOT NULL REFERENCES library_roots(id) ON DELETE CASCADE,
 scan_token uuid NOT NULL,
 p text NOT NULL, f text NOT NULL, n integer NOT NULL, entries jsonb NOT NULL,
 issue text NOT NULL, stamp text NOT NULL, digest text NOT NULL, embedded jsonb NOT NULL,
 encoding_hint text NOT NULL, reused boolean NOT NULL,
 PRIMARY KEY(root_id, p)
);

-- +goose Down
DROP TABLE scan_checkpoints;
