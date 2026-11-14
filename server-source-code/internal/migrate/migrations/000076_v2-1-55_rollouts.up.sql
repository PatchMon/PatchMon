ALTER TABLE rollouts ADD COLUMN IF NOT EXISTS trigger TEXT;
ALTER TABLE rollouts ADD COLUMN IF NOT EXISTS fire_at TIMESTAMP(3);
ALTER TABLE rollouts ADD COLUMN IF NOT EXISTS ring_started_at TIMESTAMP(3);
ALTER TABLE rollouts ADD COLUMN IF NOT EXISTS soak_until TIMESTAMP(3);
ALTER TABLE rollouts ADD COLUMN IF NOT EXISTS halted_reason TEXT;
CREATE UNIQUE INDEX IF NOT EXISTS rollouts_one_active_per_policy ON rollouts (policy_id) WHERE status IN ('running', 'soaking', 'halted');

ALTER TABLE rollout_ring_hosts DROP CONSTRAINT IF EXISTS rollout_ring_hosts_patch_run_id_fkey;
ALTER TABLE rollout_ring_hosts ADD COLUMN IF NOT EXISTS claimed_at TIMESTAMP(3);
ALTER TABLE rollout_ring_hosts ADD COLUMN IF NOT EXISTS platform TEXT;
ALTER TABLE rollout_ring_hosts ADD COLUMN IF NOT EXISTS planned JSONB;
ALTER TABLE rollout_ring_hosts ADD COLUMN IF NOT EXISTS detail TEXT;

ALTER TABLE patch_runs ADD COLUMN IF NOT EXISTS package_versions JSONB;
CREATE UNIQUE INDEX IF NOT EXISTS patch_runs_one_per_rollout_host
    ON patch_runs (host_id, (policy_snapshot ->> 'rollout_id'))
    WHERE policy_snapshot ->> 'source' = 'policy' AND policy_snapshot ->> 'rollout_id' IS NOT NULL AND validation_run_id IS NULL
      AND status NOT IN ('failed', 'timed_out', 'cancelled', 'skipped', 'agent_disconnected');

INSERT INTO alert_config (id, alert_type, is_enabled, default_severity, auto_assign_enabled, notification_enabled, cleanup_resolved_only, category, created_at, updated_at)
VALUES (gen_random_uuid()::TEXT, 'rollout_halted', true, 'error', false, true, true, 'patching', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)
ON CONFLICT (alert_type) DO NOTHING;
