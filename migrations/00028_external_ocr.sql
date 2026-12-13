-- +goose Up
CREATE TABLE external_ocr (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 enabled boolean NOT NULL DEFAULT false,
 allow_adult boolean NOT NULL DEFAULT false,
 endpoint text NOT NULL DEFAULT '',
 revision bigint NOT NULL DEFAULT 1
);
INSERT INTO external_ocr DEFAULT VALUES;
ALTER TABLE book_text_jobs ADD COLUMN ocr_revision bigint NOT NULL DEFAULT 0;

-- +goose Down
UPDATE book_text_jobs SET state='cancelled',lease=NULL WHERE lang='external_alnum' AND state IN ('queued','running');
ALTER TABLE book_text_jobs DROP COLUMN ocr_revision;
DROP TABLE external_ocr;
