ALTER TABLE patch_runs DROP COLUMN IF EXISTS requested_by_username_snapshot;
ALTER TABLE patch_runs DROP COLUMN IF EXISTS requested_by_user_id_snapshot;
ALTER TABLE patch_runs DROP COLUMN IF EXISTS approval_required_by_policy;
