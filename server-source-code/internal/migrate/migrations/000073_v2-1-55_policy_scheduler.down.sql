DROP INDEX IF EXISTS patch_runs_one_per_policy_fire;
DROP TABLE IF EXISTS policy_scheduler_leases;
DROP TABLE IF EXISTS policy_host_triggers;
DROP TABLE IF EXISTS policy_fire_hosts;
ALTER TABLE policy_fires DROP COLUMN IF EXISTS batch_id;
