-- +goose Up
ALTER TABLE scan_schedules
 ADD COLUMN hide_missing boolean NOT NULL DEFAULT true,
 ADD COLUMN auto_cleanup boolean NOT NULL DEFAULT false,
 ADD COLUMN retention_days integer NOT NULL DEFAULT 0 CHECK (retention_days IN (0,7,30,90));
ALTER TABLE scan_tasks ADD COLUMN cleanup_missing boolean NOT NULL DEFAULT false;
ALTER TABLE sources ADD COLUMN missing_since timestamptz, ADD COLUMN cleaned_at timestamptz;
UPDATE sources SET missing_since=now() WHERE missing;
CREATE INDEX sources_missing_age ON sources(root_id,missing_since) WHERE missing AND cleaned_at IS NULL;
CREATE VIEW shelf_sources AS
 SELECT s.* FROM sources s LEFT JOIN scan_schedules cfg ON cfg.root_id=s.root_id
 WHERE NOT s.missing OR (s.cleaned_at IS NULL AND cfg.hide_missing=false);

-- +goose Down
DROP VIEW shelf_sources;
DROP INDEX sources_missing_age;
ALTER TABLE sources DROP COLUMN missing_since, DROP COLUMN cleaned_at;
ALTER TABLE scan_tasks DROP COLUMN cleanup_missing;
ALTER TABLE scan_schedules DROP COLUMN hide_missing, DROP COLUMN auto_cleanup, DROP COLUMN retention_days;
