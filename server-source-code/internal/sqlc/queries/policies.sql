-- name: GetDefaultPolicy :one
SELECT id, name FROM policies WHERE is_default;

-- Keep the ORDER BY in step with VulnScanningEnabledForHosts.
-- name: GetAssignedPolicyForHost :one
SELECT p.id, p.name, pa.target_type,
       COALESCE(g.id, '')::TEXT AS group_id,
       COALESCE(g.name, '')::TEXT AS group_name
FROM policy_assignments pa
JOIN policies p ON p.id = pa.policy_id
LEFT JOIN host_group_memberships m
       ON pa.target_type = 'group' AND m.host_group_id = pa.target_id AND m.host_id = @host_id
LEFT JOIN host_groups g ON g.id = m.host_group_id
WHERE NOT p.is_default
  AND ((pa.target_type = 'host' AND pa.target_id = @host_id) OR m.host_id IS NOT NULL)
ORDER BY (pa.target_type = 'host') DESC, p.priority, p.created_at, p.id, g.created_at, g.id
LIMIT 1;

-- name: GetPolicySettings :one
SELECT p.id, p.name, p.is_default,
       s.trigger, s.delay_minutes, s.recurrence, s.weekdays, s.monthday, s.window_start, s.window_minutes,
       s.timezone, s.scope, s.approval, s.patch_delay_type, s.fixed_time_utc,
       r.reboot_policy, r.wait_minutes AS reboot_wait_minutes,
       o.autoremove, o.purge, o.clean_cache, o.confold, o.apt_lock_wait_seconds,
       i.docker_enabled, i.compliance_mode, i.openscap_enabled, i.docker_bench_enabled, i.vuln_scanning_enabled
FROM policies p
LEFT JOIN policy_schedule s ON s.policy_id = p.id
LEFT JOIN policy_reboot r ON r.policy_id = p.id
LEFT JOIN policy_run_options o ON o.policy_id = p.id
LEFT JOIN policy_integrations i ON i.policy_id = p.id
WHERE p.id = @id;

-- name: GetHostPolicyOverride :one
SELECT * FROM host_policy_overrides WHERE host_id = @host_id;

-- name: GetHostAgentPermissions :one
SELECT agent_permissions FROM hosts WHERE id = @id;

-- name: VulnScanningEnabledForHosts :many
WITH ids AS (SELECT DISTINCT unnest(@host_ids::TEXT[]) AS host_id),
default_vuln AS (
    SELECT i.vuln_scanning_enabled
    FROM policies p JOIN policy_integrations i ON i.policy_id = p.id
    WHERE p.is_default
)
SELECT h.id AS host_id,
       (NOT COALESCE(h.agent_permissions -> 'allow_vuln_inventory' = 'false'::JSONB, false)
        AND COALESCE(o.vuln_scanning_enabled, wi.vuln_scanning_enabled, (SELECT vuln_scanning_enabled FROM default_vuln), false))::BOOLEAN AS enabled
FROM ids
JOIN hosts h ON h.id = ids.host_id
LEFT JOIN host_policy_overrides o ON o.host_id = h.id
LEFT JOIN LATERAL (
    SELECT pa.policy_id
    FROM policy_assignments pa
    JOIN policies p ON p.id = pa.policy_id
    WHERE NOT p.is_default
      AND ((pa.target_type = 'host' AND pa.target_id = h.id)
           OR (pa.target_type = 'group' AND EXISTS (
                SELECT 1 FROM host_group_memberships m WHERE m.host_id = h.id AND m.host_group_id = pa.target_id)))
    ORDER BY (pa.target_type = 'host') DESC, p.priority, p.created_at, p.id
    LIMIT 1
) w ON true
LEFT JOIN policy_integrations wi ON wi.policy_id = w.policy_id;

-- name: ListUnacknowledgedPolicyUpgradeNotes :many
SELECT * FROM policy_upgrade_notes WHERE acknowledged_at IS NULL ORDER BY created_at, host_id;

-- name: CountUnacknowledgedPolicyUpgradeNotes :one
SELECT count(*) FROM policy_upgrade_notes WHERE acknowledged_at IS NULL;

-- name: AcknowledgePolicyUpgradeNotes :execrows
UPDATE policy_upgrade_notes SET acknowledged_at = CURRENT_TIMESTAMP
WHERE acknowledged_at IS NULL AND id = ANY(@ids::TEXT[]);
