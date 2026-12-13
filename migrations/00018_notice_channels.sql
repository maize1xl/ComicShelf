-- +goose Up
CREATE TABLE notice_channels (
 user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 channel text NOT NULL CHECK(channel IN ('wechat','telegram')),
 secret text NOT NULL,
 enabled boolean NOT NULL DEFAULT false,
 events text[] NOT NULL,
 revision uuid NOT NULL DEFAULT gen_random_uuid(),
 tested_at timestamptz,
 last_at timestamptz,
 last_status text NOT NULL DEFAULT '',
 PRIMARY KEY(user_id,channel)
);
CREATE TABLE notice_outbox (
 notice_id uuid NOT NULL REFERENCES user_notices(id) ON DELETE CASCADE,
 user_id uuid NOT NULL,
 channel text NOT NULL,
 revision uuid NOT NULL,
 attempts integer NOT NULL DEFAULT 0,
 due timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(notice_id,channel),
 FOREIGN KEY(user_id,channel) REFERENCES notice_channels(user_id,channel) ON DELETE CASCADE
);
CREATE INDEX notice_outbox_due ON notice_outbox(due);
-- +goose StatementBegin
CREATE FUNCTION queue_personal_notice() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO notice_outbox(notice_id,user_id,channel,revision)
 SELECT NEW.id,c.user_id,c.channel,c.revision FROM notice_channels c
 WHERE c.user_id=NEW.user_id AND c.enabled AND NEW.kind=ANY(c.events);
 RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER enqueue_notice AFTER INSERT ON user_notices FOR EACH ROW EXECUTE FUNCTION queue_personal_notice();
-- +goose Down
DROP TRIGGER enqueue_notice ON user_notices;
DROP FUNCTION queue_personal_notice();
DROP TABLE notice_outbox;
DROP TABLE notice_channels;
