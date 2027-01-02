CREATE INDEX CONCURRENTLY IF NOT EXISTS patch_runs_retried_as_run_id ON patch_runs (retried_as_run_id) WHERE retried_as_run_id IS NOT NULL;
