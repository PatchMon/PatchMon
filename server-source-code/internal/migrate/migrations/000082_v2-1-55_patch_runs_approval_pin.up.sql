ALTER TABLE patch_runs ADD COLUMN IF NOT EXISTS approval_required_by_policy BOOLEAN;
ALTER TABLE patch_runs ADD COLUMN IF NOT EXISTS requested_by_user_id_snapshot TEXT;
ALTER TABLE patch_runs ADD COLUMN IF NOT EXISTS requested_by_username_snapshot TEXT;
