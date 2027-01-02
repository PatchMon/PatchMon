ALTER TABLE patch_runs DROP COLUMN IF EXISTS retried_as_run_id;
ALTER TABLE patch_runs DROP COLUMN IF EXISTS decline_reason;
ALTER TABLE patch_runs DROP COLUMN IF EXISTS declined_at;
ALTER TABLE patch_runs DROP COLUMN IF EXISTS declined_by_user_id;
ALTER TABLE patch_runs DROP COLUMN IF EXISTS failure_evidence;
ALTER TABLE patch_runs DROP COLUMN IF EXISTS failure_cause;
