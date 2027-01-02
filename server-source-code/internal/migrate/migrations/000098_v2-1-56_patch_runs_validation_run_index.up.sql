CREATE INDEX CONCURRENTLY IF NOT EXISTS patch_runs_validation_run_id ON patch_runs (validation_run_id, created_at DESC, id DESC) WHERE validation_run_id IS NOT NULL;
