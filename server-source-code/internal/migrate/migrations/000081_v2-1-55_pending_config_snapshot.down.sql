DROP INDEX IF EXISTS patch_runs_completed_recent;
ALTER TABLE hosts DROP COLUMN IF EXISTS integrations_reapply_at;
ALTER TABLE host_pending_config DROP COLUMN IF EXISTS apply_snapshot;
