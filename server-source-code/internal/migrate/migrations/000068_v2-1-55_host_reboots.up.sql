ALTER TABLE role_permissions ADD COLUMN IF NOT EXISTS can_reboot_hosts BOOLEAN NOT NULL DEFAULT false;

UPDATE role_permissions SET can_reboot_hosts = true
WHERE role IN ('superadmin', 'admin', 'host_manager') AND can_manage_patching = true;

ALTER TABLE hosts ADD COLUMN IF NOT EXISTS agent_permissions JSONB;
ALTER TABLE hosts ADD COLUMN IF NOT EXISTS agent_permissions_updated_at TIMESTAMPTZ;

ALTER TABLE patch_runs ADD COLUMN IF NOT EXISTS reboot_policy TEXT NOT NULL DEFAULT 'never';

DO $$
BEGIN
    ALTER TABLE patch_runs ADD CONSTRAINT patch_runs_reboot_policy_check
        CHECK (reboot_policy IN ('never', 'if_required', 'always'));
EXCEPTION WHEN duplicate_object THEN NULL;
END $$;

CREATE TABLE IF NOT EXISTS host_reboots (
    id TEXT PRIMARY KEY,
    host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    status TEXT NOT NULL CHECK (status IN ('queued', 'sent', 'rebooting', 'completed', 'failed', 'refused', 'timed_out', 'cancelled')),
    source TEXT NOT NULL CHECK (source IN ('manual', 'patch_run', 'policy')),
    patch_run_id TEXT REFERENCES patch_runs(id) ON DELETE SET NULL,
    requested_by_user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
    delay_seconds INTEGER NOT NULL DEFAULT 0 CHECK (delay_seconds BETWEEN 0 AND 3600),
    scheduled_at TIMESTAMP(3),
    sent_at TIMESTAMP(3),
    rebooting_at TIMESTAMP(3),
    completed_at TIMESTAMP(3),
    boot_time_before TIMESTAMPTZ,
    boot_time_after TIMESTAMPTZ,
    error_message TEXT,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE UNIQUE INDEX IF NOT EXISTS host_reboots_one_active_per_host
    ON host_reboots (host_id) WHERE status IN ('queued', 'sent', 'rebooting');

CREATE INDEX IF NOT EXISTS host_reboots_host_created
    ON host_reboots (host_id, created_at DESC);

INSERT INTO alert_config (id, alert_type, is_enabled, default_severity, auto_assign_enabled, notification_enabled, category, updated_at)
VALUES
    (gen_random_uuid()::TEXT, 'host_reboot_completed', true, 'informational', false, true, 'patching', NOW()),
    (gen_random_uuid()::TEXT, 'host_reboot_failed', true, 'warning', false, true, 'patching', NOW())
ON CONFLICT (alert_type) DO NOTHING;
