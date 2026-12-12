-- +goose Up
CREATE TABLE scan_tasks (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 root_id uuid NOT NULL REFERENCES library_roots(id),
 trigger text NOT NULL CHECK(trigger IN ('manual','schedule','retry')),
 requested_by uuid REFERENCES users(id) ON DELETE SET NULL,
 state text NOT NULL DEFAULT 'queued' CHECK(state IN ('queued','running','succeeded','failed','cancelled')),
 attempt integer NOT NULL DEFAULT 0,
 lease_token uuid, lease_until timestamptz,
 cancel_requested boolean NOT NULL DEFAULT false,
 created_at timestamptz NOT NULL DEFAULT now(), started_at timestamptz, finished_at timestamptz,
 note text NOT NULL DEFAULT '', result jsonb NOT NULL DEFAULT '{}'
);
CREATE UNIQUE INDEX scan_tasks_active_root ON scan_tasks(root_id) WHERE state IN ('queued','running');
CREATE INDEX scan_tasks_queue ON scan_tasks(created_at) WHERE state='queued';
CREATE INDEX scan_tasks_history ON scan_tasks(root_id,created_at DESC);
CREATE TABLE scan_schedules (
 root_id uuid PRIMARY KEY REFERENCES library_roots(id),
 enabled boolean NOT NULL DEFAULT false,
 interval_minutes integer NOT NULL DEFAULT 1440 CHECK(interval_minutes BETWEEN 15 AND 10080),
 next_run_at timestamptz, last_enqueued_at timestamptz,
 revision bigint NOT NULL DEFAULT 0,
 updated_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO scan_schedules(root_id) SELECT id FROM library_roots;
-- Pre-upgrade in-memory jobs have no durable lease; preserve all old indexes.
UPDATE library_roots SET status='failed',scan_id=NULL,scan_note='升级后原扫描已中断，请在任务中心重新扫描' WHERE status='running';
-- +goose Down
DROP TABLE scan_schedules,scan_tasks;
