ALTER TABLE patch_runs ADD COLUMN IF NOT EXISTS agent_end_pending BOOLEAN NOT NULL DEFAULT false;
CREATE INDEX IF NOT EXISTS patch_runs_agent_end_pending ON patch_runs (host_id) WHERE agent_end_pending;
