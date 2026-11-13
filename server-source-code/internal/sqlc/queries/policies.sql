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
SELECT id, name, is_default, settings FROM policies WHERE id = @id;

-- name: GetHostPolicyOverride :one
SELECT * FROM host_policy_overrides WHERE host_id = @host_id;

-- name: GetHostAgentPermissions :one
SELECT agent_permissions FROM hosts WHERE id = @id;

-- A value that is not a JSON boolean (including null) counts as absent; the tables' CHECK keeps others out.
-- name: VulnScanningEnabledForHosts :many
WITH ids AS (SELECT DISTINCT unnest(@host_ids::TEXT[]) AS host_id),
default_vuln AS (
    SELECT CASE jsonb_typeof(settings -> 'integrations' -> 'vuln_scanning_enabled') WHEN 'boolean' THEN (settings -> 'integrations' -> 'vuln_scanning_enabled')::BOOLEAN END AS enabled
    FROM policies WHERE is_default
)
SELECT h.id AS host_id,
       (NOT COALESCE(h.agent_permissions -> 'allow_vuln_inventory' = 'false'::JSONB, false)
        AND COALESCE(CASE jsonb_typeof(o.settings -> 'integrations' -> 'vuln_scanning_enabled') WHEN 'boolean' THEN (o.settings -> 'integrations' -> 'vuln_scanning_enabled')::BOOLEAN END,
                     CASE jsonb_typeof(w.settings -> 'integrations' -> 'vuln_scanning_enabled') WHEN 'boolean' THEN (w.settings -> 'integrations' -> 'vuln_scanning_enabled')::BOOLEAN END,
                     (SELECT enabled FROM default_vuln),
                     false))::BOOLEAN AS enabled
FROM ids
JOIN hosts h ON h.id = ids.host_id
LEFT JOIN host_policy_overrides o ON o.host_id = h.id
LEFT JOIN LATERAL (
    SELECT p.settings
    FROM policy_assignments pa
    JOIN policies p ON p.id = pa.policy_id
    WHERE NOT p.is_default
      AND ((pa.target_type = 'host' AND pa.target_id = h.id)
           OR (pa.target_type = 'group' AND EXISTS (
                SELECT 1 FROM host_group_memberships m WHERE m.host_id = h.id AND m.host_group_id = pa.target_id)))
    ORDER BY (pa.target_type = 'host') DESC, p.priority, p.created_at, p.id
    LIMIT 1
) w ON true;

-- name: ListUnacknowledgedPolicyUpgradeNotes :many
SELECT * FROM policy_upgrade_notes WHERE acknowledged_at IS NULL ORDER BY created_at, host_id;

-- name: CountUnacknowledgedPolicyUpgradeNotes :one
SELECT count(*) FROM policy_upgrade_notes WHERE acknowledged_at IS NULL;

-- name: AcknowledgePolicyUpgradeNotes :execrows
UPDATE policy_upgrade_notes SET acknowledged_at = CURRENT_TIMESTAMP
WHERE acknowledged_at IS NULL AND id = ANY(@ids::TEXT[]);

-- name: ListPolicies :many
SELECT p.id, p.name, p.description, p.priority, p.is_default, p.settings, p.created_at, p.updated_at,
       (SELECT count(*) FROM policy_assignments pa WHERE pa.policy_id = p.id)::INTEGER AS assignment_count
FROM policies p
ORDER BY p.is_default, p.priority, p.created_at, p.id;

-- name: GetPolicy :one
SELECT * FROM policies WHERE id = @id;

-- name: GetPolicyForUpdate :one
SELECT * FROM policies WHERE id = @id FOR UPDATE;

-- name: NextPolicyPriority :one
SELECT (COALESCE(MAX(priority), 0) + 10)::INTEGER FROM policies WHERE NOT is_default;

-- name: InsertPolicy :exec
INSERT INTO policies (id, name, description, priority, is_default, settings)
VALUES (@id, @name, @description, @priority, false, @settings);

-- name: UpdatePolicy :exec
UPDATE policies SET name = @name, description = @description, priority = @priority, settings = @settings,
       updated_at = CURRENT_TIMESTAMP
WHERE id = @id;

-- name: SetPolicyPriority :execrows
UPDATE policies SET priority = @priority, updated_at = CURRENT_TIMESTAMP WHERE id = @id AND NOT is_default;

-- name: DeletePolicy :execrows
DELETE FROM policies WHERE id = @id AND NOT is_default;

-- name: ListPolicyAssignments :many
SELECT pa.id, pa.policy_id, pa.target_type, pa.target_id, pa.created_at,
       COALESCE(g.name, h.friendly_name, '')::TEXT AS target_name
FROM policy_assignments pa
LEFT JOIN host_groups g ON pa.target_type = 'group' AND g.id = pa.target_id
LEFT JOIN hosts h ON pa.target_type = 'host' AND h.id = pa.target_id
WHERE pa.policy_id = @policy_id
ORDER BY pa.target_type, target_name, pa.target_id;

-- name: InsertPolicyAssignment :one
INSERT INTO policy_assignments (policy_id, target_type, target_id)
VALUES (@policy_id, @target_type, @target_id)
ON CONFLICT (target_type, target_id, policy_id) DO UPDATE SET target_id = EXCLUDED.target_id
RETURNING id, (xmax = 0)::BOOLEAN AS created;

-- name: DeletePolicyAssignment :execrows
DELETE FROM policy_assignments WHERE id = @id AND policy_id = @policy_id;

-- name: GetPolicyAssignment :one
SELECT * FROM policy_assignments WHERE id = @id AND policy_id = @policy_id;

-- name: LockHostForPolicy :one
SELECT EXISTS (SELECT 1 FROM hosts WHERE id = @id FOR KEY SHARE)::BOOLEAN;

-- name: LockHostGroupForPolicy :one
SELECT EXISTS (SELECT 1 FROM host_groups WHERE id = @id FOR KEY SHARE)::BOOLEAN;

-- name: HostExists :one
SELECT EXISTS (SELECT 1 FROM hosts WHERE id = @id)::BOOLEAN;

-- name: HostGroupExists :one
SELECT EXISTS (SELECT 1 FROM host_groups WHERE id = @id)::BOOLEAN;

-- name: UpsertHostPolicyOverride :exec
INSERT INTO host_policy_overrides (host_id, settings, legacy_copy, updated_at)
VALUES (@host_id, @settings, false, CURRENT_TIMESTAMP)
ON CONFLICT (host_id) DO UPDATE SET settings = EXCLUDED.settings, legacy_copy = false, updated_at = CURRENT_TIMESTAMP;

-- name: DeleteHostPolicyOverride :execrows
DELETE FROM host_policy_overrides WHERE host_id = @host_id;

-- name: ListAllHostIDs :many
SELECT id FROM hosts;

-- An OR join here falls back to a nested loop over every host; keep the IN (... UNION ALL ...) form.
-- name: ListHostIDsForPolicies :many
SELECT h.id FROM hosts h
WHERE h.id IN (
    SELECT pa.target_id FROM policy_assignments pa
    WHERE pa.target_type = 'host' AND pa.policy_id = ANY(@policy_ids::TEXT[])
    UNION ALL
    SELECT m.host_id FROM policy_assignments pa
    JOIN host_group_memberships m ON m.host_group_id = pa.target_id
    WHERE pa.target_type = 'group' AND pa.policy_id = ANY(@policy_ids::TEXT[])
);

-- name: ListHostIDsInGroup :many
SELECT host_id FROM host_group_memberships WHERE host_group_id = @host_group_id;

-- Keep the winner's ORDER BY in step with GetAssignedPolicyForHost.
-- name: ListPolicyScheduleLayers :many
SELECT h.id AS host_id, h.agent_permissions,
       COALESCE(o.settings, '{}'::jsonb) AS override_settings,
       COALESCE(w.id, '')::TEXT AS policy_id, COALESCE(w.name, '')::TEXT AS policy_name,
       COALESCE(w.settings, '{}'::jsonb) AS policy_settings, COALESCE(w.target_type, '')::TEXT AS target_type
FROM hosts h
LEFT JOIN host_policy_overrides o ON o.host_id = h.id
LEFT JOIN LATERAL (
    SELECT p.id, p.name, p.settings, pa.target_type
    FROM policy_assignments pa
    JOIN policies p ON p.id = pa.policy_id
    WHERE NOT p.is_default
      AND ((pa.target_type = 'host' AND pa.target_id = h.id)
           OR (pa.target_type = 'group' AND EXISTS (
                SELECT 1 FROM host_group_memberships m WHERE m.host_id = h.id AND m.host_group_id = pa.target_id)))
    ORDER BY (pa.target_type = 'host') DESC, p.priority, p.created_at, p.id
    LIMIT 1
) w ON true
WHERE sqlc.narg(only_host)::TEXT IS NULL OR h.id = sqlc.narg(only_host)::TEXT
ORDER BY h.id;

-- name: GetDefaultPolicySettings :one
SELECT id, name, settings FROM policies WHERE is_default;

-- name: ListPolicyIDsWithRings :many
SELECT DISTINCT policy_id FROM rollout_rings;

-- name: InsertPolicyFire :execrows
INSERT INTO policy_fires (policy_id, fire_at) VALUES (@policy_id, @fire_at) ON CONFLICT DO NOTHING;

-- name: TryPolicySchedulerLock :one
SELECT pg_try_advisory_xact_lock(hashtext('policy-scheduler'));

-- name: GetHostUpdateCounts :one
SELECT COUNT(*) FILTER (WHERE needs_update)::INTEGER AS updates,
       COUNT(*) FILTER (WHERE needs_update AND is_security_update)::INTEGER AS security_updates
FROM host_packages WHERE host_id = @host_id;

-- name: HostHasOpenPatchWork :one
SELECT (EXISTS (SELECT 1 FROM patch_runs pr WHERE pr.host_id = @host_id::TEXT
                AND pr.status IN ('queued', 'scheduled', 'pending_validation', 'running', 'pending_approval'))
        OR EXISTS (SELECT 1 FROM host_reboots hr WHERE hr.host_id = @host_id::TEXT AND hr.status IN ('queued', 'sent', 'rebooting')))::BOOLEAN;

-- name: HostHasRecentPolicyRun :one
SELECT EXISTS (
    SELECT 1 FROM patch_runs r JOIN hosts h ON h.id = r.host_id
    WHERE r.host_id = @host_id
      AND r.policy_snapshot ->> 'source' = 'policy'
      AND (r.created_at > h.last_update OR r.created_at > @since)
)::BOOLEAN;
