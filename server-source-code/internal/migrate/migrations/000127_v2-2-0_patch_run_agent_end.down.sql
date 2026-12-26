DROP INDEX IF EXISTS patch_runs_agent_end_pending;
ALTER TABLE patch_runs DROP COLUMN IF EXISTS agent_end_pending;
