ALTER TABLE host_reboots ADD COLUMN IF NOT EXISTS cancel_requested_at TIMESTAMPTZ;
