-- +goose Up
ALTER TABLE notice_channels DROP CONSTRAINT notice_channels_channel_check;
ALTER TABLE notice_channels ADD CONSTRAINT notice_channels_channel_check
 CHECK(channel IN ('wechat','telegram','wecom','wecom_bot','bark','webhook'));
-- +goose Down
-- Do not discard configured channels during a downgrade.
ALTER TABLE notice_channels DROP CONSTRAINT notice_channels_channel_check;
ALTER TABLE notice_channels ADD CONSTRAINT notice_channels_channel_check CHECK(channel IN ('wechat','telegram'));
