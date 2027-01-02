CREATE INDEX CONCURRENTLY IF NOT EXISTS patch_runs_dispatch_deadline ON patch_runs (dispatch_deadline) WHERE dispatch_deadline IS NOT NULL AND NOT dry_run;
