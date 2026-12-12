-- +goose Up
ALTER TABLE system_background ADD COLUMN opacity integer NOT NULL DEFAULT 35 CHECK (opacity BETWEEN 0 AND 100);

-- +goose Down
ALTER TABLE system_background DROP COLUMN opacity;
