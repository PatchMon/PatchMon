ALTER TABLE host_pending_config ADD COLUMN IF NOT EXISTS apply_requested_at TIMESTAMPTZ;
