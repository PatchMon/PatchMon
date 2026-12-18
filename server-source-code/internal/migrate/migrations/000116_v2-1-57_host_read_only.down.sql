DROP INDEX IF EXISTS idx_hosts_read_only_at;

ALTER TABLE hosts DROP COLUMN IF EXISTS read_only_released_at;
ALTER TABLE hosts DROP COLUMN IF EXISTS read_only_at;
