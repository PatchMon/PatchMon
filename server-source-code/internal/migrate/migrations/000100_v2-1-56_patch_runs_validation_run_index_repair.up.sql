DO $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM pg_index
        WHERE indexrelid = to_regclass('patch_runs_validation_run_id') AND NOT indisvalid
    ) THEN
        DROP INDEX patch_runs_validation_run_id;
        CREATE INDEX patch_runs_validation_run_id
            ON patch_runs (validation_run_id, created_at DESC, id DESC) WHERE validation_run_id IS NOT NULL;
    END IF;
END $$;
