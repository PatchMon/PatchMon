DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_index WHERE indexrelid = to_regclass('job_history_created_at') AND NOT indisvalid) THEN
        DROP INDEX job_history_created_at;
        CREATE INDEX job_history_created_at ON job_history (created_at);
    END IF;
    IF EXISTS (SELECT 1 FROM pg_index WHERE indexrelid = to_regclass('host_reboots_created_at') AND NOT indisvalid) THEN
        DROP INDEX host_reboots_created_at;
        CREATE INDEX host_reboots_created_at ON host_reboots (created_at);
    END IF;
    IF EXISTS (SELECT 1 FROM pg_index WHERE indexrelid = to_regclass('patch_runs_dispatch_deadline') AND NOT indisvalid) THEN
        DROP INDEX patch_runs_dispatch_deadline;
        CREATE INDEX patch_runs_dispatch_deadline ON patch_runs (dispatch_deadline) WHERE dispatch_deadline IS NOT NULL AND NOT dry_run;
    END IF;
END $$;
