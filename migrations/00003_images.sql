-- +goose Up
ALTER TABLE system_settings
 ADD COLUMN cover_width integer NOT NULL DEFAULT 360 CHECK (cover_width BETWEEN 120 AND 960),
 ADD COLUMN cover_quality integer NOT NULL DEFAULT 85 CHECK (cover_quality BETWEEN 40 AND 100),
 ADD COLUMN page_width integer NOT NULL DEFAULT 2400 CHECK (page_width BETWEEN 640 AND 4096),
 ADD COLUMN page_quality integer NOT NULL DEFAULT 90 CHECK (page_quality BETWEEN 40 AND 100),
 ADD COLUMN workers integer NOT NULL DEFAULT 2 CHECK (workers BETWEEN 1 AND 4),
 ADD COLUMN memory_mb integer NOT NULL DEFAULT 128 CHECK (memory_mb BETWEEN 0 AND 1024),
 ADD COLUMN disk_gb integer NOT NULL DEFAULT 5 CHECK (disk_gb BETWEEN 0 AND 100),
 ADD COLUMN auto_clean boolean NOT NULL DEFAULT true;
-- +goose Down
ALTER TABLE system_settings DROP COLUMN auto_clean, DROP COLUMN disk_gb, DROP COLUMN memory_mb, DROP COLUMN workers, DROP COLUMN page_quality, DROP COLUMN page_width, DROP COLUMN cover_quality, DROP COLUMN cover_width;
