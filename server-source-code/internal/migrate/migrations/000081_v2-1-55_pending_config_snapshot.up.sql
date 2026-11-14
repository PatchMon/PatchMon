ALTER TABLE host_pending_config ADD COLUMN IF NOT EXISTS apply_snapshot JSONB;
ALTER TABLE hosts ADD COLUMN IF NOT EXISTS integrations_reapply_at TIMESTAMPTZ;
CREATE INDEX IF NOT EXISTS patch_runs_completed_recent ON patch_runs (completed_at, host_id) WHERE status = 'completed' AND NOT dry_run;
