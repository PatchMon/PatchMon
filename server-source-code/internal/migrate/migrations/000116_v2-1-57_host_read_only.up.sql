ALTER TABLE hosts ADD COLUMN IF NOT EXISTS read_only_at TIMESTAMP(3);
ALTER TABLE hosts ADD COLUMN IF NOT EXISTS read_only_released_at TIMESTAMP(3);

CREATE INDEX IF NOT EXISTS idx_hosts_read_only_at ON hosts (read_only_at) WHERE read_only_at IS NOT NULL;
