DROP INDEX IF EXISTS patch_runs_batch_status;
ALTER TABLE patch_runs DROP COLUMN IF EXISTS batch_id;
DROP TABLE IF EXISTS patch_batches;
