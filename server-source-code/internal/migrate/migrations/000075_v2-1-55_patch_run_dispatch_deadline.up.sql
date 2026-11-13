ALTER TABLE patch_runs ADD COLUMN IF NOT EXISTS dispatch_deadline TIMESTAMP(3);
