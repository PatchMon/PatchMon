CREATE INDEX IF NOT EXISTS patch_runs_host_last_completed ON patch_runs (host_id, completed_at DESC) WHERE status = 'completed' AND NOT dry_run;
