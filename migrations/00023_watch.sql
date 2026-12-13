-- +goose Up
ALTER TABLE scan_schedules
 ADD COLUMN watch_enabled boolean NOT NULL DEFAULT false,
 ADD COLUMN watch_pending_at timestamptz,
 ADD COLUMN watch_state text NOT NULL DEFAULT 'starting',
 ADD COLUMN watch_checked_at timestamptz;
ALTER TABLE scan_tasks DROP CONSTRAINT scan_tasks_trigger_check;
ALTER TABLE scan_tasks ADD CONSTRAINT scan_tasks_trigger_check CHECK(trigger IN ('manual','schedule','retry','pt','watch'));

-- +goose Down
UPDATE scan_tasks SET trigger='manual' WHERE trigger='watch';
ALTER TABLE scan_tasks DROP CONSTRAINT scan_tasks_trigger_check;
ALTER TABLE scan_tasks ADD CONSTRAINT scan_tasks_trigger_check CHECK(trigger IN ('manual','schedule','retry','pt'));
ALTER TABLE scan_schedules DROP COLUMN watch_enabled, DROP COLUMN watch_pending_at, DROP COLUMN watch_state, DROP COLUMN watch_checked_at;
