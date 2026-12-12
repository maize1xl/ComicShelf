-- +goose Up
CREATE TABLE system_background (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    image_data bytea CHECK (image_data IS NULL OR octet_length(image_data) BETWEEN 1 AND 8388608),
    revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0),
    updated_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO system_background(singleton) VALUES(true);

-- +goose Down
DROP TABLE system_background;
