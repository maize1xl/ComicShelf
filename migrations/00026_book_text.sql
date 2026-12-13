-- +goose Up
CREATE TABLE book_text_jobs (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),source_id uuid NOT NULL REFERENCES sources(id) ON DELETE CASCADE,
 media_version bigint NOT NULL,lang text NOT NULL,target text NOT NULL,model_revision bigint NOT NULL,
 total integer NOT NULL CHECK(total>0),done integer NOT NULL DEFAULT 0,
 state text NOT NULL DEFAULT 'queued',note text NOT NULL DEFAULT '',created_at timestamptz NOT NULL DEFAULT now(),
 lease uuid,until_at timestamptz,requested_by uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE
);
CREATE UNIQUE INDEX book_text_active ON book_text_jobs(source_id) WHERE state IN ('queued','running');
CREATE TABLE book_text_pages (
 source_id uuid NOT NULL REFERENCES sources(id) ON DELETE CASCADE,media_version bigint NOT NULL,page integer NOT NULL,
 lang text NOT NULL,target text NOT NULL,body text NOT NULL,PRIMARY KEY(source_id,media_version,page,lang,target)
);
-- +goose Down
DROP TABLE book_text_pages;
DROP TABLE book_text_jobs;
