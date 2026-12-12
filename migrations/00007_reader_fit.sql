-- +goose Up
ALTER TABLE reading_progress ALTER COLUMN fit SET DEFAULT 'width';
-- +goose Down
ALTER TABLE reading_progress ALTER COLUMN fit SET DEFAULT 'contain';
