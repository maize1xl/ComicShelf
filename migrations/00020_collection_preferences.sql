-- +goose Up
CREATE TABLE collection_preferences (
 user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 series_id uuid NOT NULL REFERENCES shelf_series(id) ON DELETE CASCADE,
 PRIMARY KEY(user_id,series_id)
);
-- +goose Down
DROP TABLE collection_preferences;
