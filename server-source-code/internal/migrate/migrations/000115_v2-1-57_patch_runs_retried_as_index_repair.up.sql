DO $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM pg_index
        WHERE indexrelid = to_regclass('patch_runs_retried_as_run_id') AND NOT indisvalid
    ) THEN
        DROP INDEX patch_runs_retried_as_run_id;
        CREATE INDEX patch_runs_retried_as_run_id
            ON patch_runs (retried_as_run_id) WHERE retried_as_run_id IS NOT NULL;
    END IF;
END $$;
