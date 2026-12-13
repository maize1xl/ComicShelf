-- +goose Up
ALTER TABLE shelf_series ADD COLUMN content_updated_at timestamptz;
-- +goose Down
ALTER TABLE shelf_series DROP COLUMN content_updated_at;
