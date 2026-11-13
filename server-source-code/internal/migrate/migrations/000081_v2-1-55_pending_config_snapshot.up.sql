ALTER TABLE host_pending_config ADD COLUMN IF NOT EXISTS apply_snapshot JSONB;
ALTER TABLE hosts ADD COLUMN IF NOT EXISTS integrations_reapply_at TIMESTAMPTZ;
