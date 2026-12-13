-- +goose Up
ALTER TABLE asset_cdn ADD COLUMN page_enabled boolean NOT NULL DEFAULT false,
 ADD COLUMN page_key uuid NOT NULL DEFAULT gen_random_uuid();

-- +goose Down
ALTER TABLE asset_cdn DROP COLUMN page_enabled, DROP COLUMN page_key;
