-- +goose Up
ALTER TABLE pt_settings ADD COLUMN download_limits jsonb NOT NULL DEFAULT '{}';
ALTER TABLE pt_download_requests ADD COLUMN charged_bytes bigint NOT NULL DEFAULT 0;
UPDATE pt_download_requests r SET charged_bytes=greatest(0,i.size_bytes) FROM pt_downloads d JOIN pt_items i ON i.id=d.item_id WHERE d.id=r.download_id;
CREATE INDEX pt_requests_by_user ON pt_download_requests(user_id,created_at DESC);
-- +goose Down
DROP INDEX pt_requests_by_user;
ALTER TABLE pt_download_requests DROP COLUMN charged_bytes;
ALTER TABLE pt_settings DROP COLUMN download_limits;
