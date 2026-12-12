-- +goose Up
CREATE TABLE user_avatars (
    user_id uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    image_data bytea NOT NULL CHECK (octet_length(image_data) BETWEEN 1 AND 524288),
    revision text NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE user_avatars;
