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
