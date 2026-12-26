ALTER TABLE patch_runs ADD COLUMN IF NOT EXISTS agent_end_pending BOOLEAN NOT NULL DEFAULT false;
CREATE INDEX IF NOT EXISTS patch_runs_agent_end_pending ON patch_runs (host_id) WHERE agent_end_pending;
UPDATE patch_runs SET agent_end_pending = true
WHERE status = 'agent_disconnected' AND COALESCE(started_at, completed_at) > (NOW() AT TIME ZONE 'UTC') - INTERVAL '6 hours';
