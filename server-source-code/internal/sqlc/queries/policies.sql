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
SELECT x.id, x.host_id, x.policy_id, x.policy_name, x.legacy_timing_kept, x.kind, x.outcome, x.old_start, x.new_start, x.created_at, x.host_friendly_name
FROM (
    SELECT n.id, n.host_id, n.policy_id, n.policy_name, n.legacy_timing_kept, n.kind, n.outcome, n.old_start, n.new_start, n.created_at, h.friendly_name AS host_friendly_name,
           row_number() OVER (PARTITION BY n.kind ORDER BY n.created_at, n.host_id) AS rn
    FROM policy_upgrade_notes n JOIN hosts h ON h.id = n.host_id
    WHERE n.acknowledged_at IS NULL
      AND (n.kind <> 'legacy_integrations' OR EXISTS (
        SELECT 1 FROM host_policy_overrides o WHERE o.host_id = n.host_id AND o.settings -> 'integrations' <> '{}'::jsonb))
) x
WHERE x.rn <= @per_kind::INTEGER
ORDER BY x.kind, x.created_at, x.host_id;

-- name: CountUnacknowledgedPolicyUpgradeNotesByKind :many
SELECT n.kind, count(*)::INTEGER AS total FROM policy_upgrade_notes n
WHERE n.acknowledged_at IS NULL
  AND (n.kind <> 'legacy_integrations' OR EXISTS (
    SELECT 1 FROM host_policy_overrides o WHERE o.host_id = n.host_id AND o.settings -> 'integrations' <> '{}'::jsonb))
GROUP BY n.kind
ORDER BY n.kind;

-- name: CountUnacknowledgedPolicyUpgradeNotes :one
SELECT count(*) FROM policy_upgrade_notes n
WHERE n.acknowledged_at IS NULL
  AND (n.kind <> 'legacy_integrations' OR EXISTS (
    SELECT 1 FROM host_policy_overrides o WHERE o.host_id = n.host_id AND o.settings -> 'integrations' <> '{}'::jsonb));

-- name: ListPolicyUpgradeNoteGroups :many
SELECT md5(jsonb_build_array(n.outcome, n.old_start, n.new_start, n.policy_id, n.policy_name, n.legacy_timing_kept)::TEXT)::TEXT AS group_key, n.outcome, n.old_start, n.new_start, n.policy_id, n.policy_name, n.legacy_timing_kept,
       count(*)::INTEGER AS hosts, (count(*) OVER ())::INTEGER AS total
FROM policy_upgrade_notes n
WHERE n.acknowledged_at IS NULL AND n.kind = @kind::TEXT
  AND (n.kind <> 'legacy_integrations' OR EXISTS (
    SELECT 1 FROM host_policy_overrides o WHERE o.host_id = n.host_id AND o.settings -> 'integrations' <> '{}'::jsonb))
GROUP BY n.outcome, n.old_start, n.new_start, n.policy_id, n.policy_name, n.legacy_timing_kept
ORDER BY hosts DESC, n.policy_name, group_key
LIMIT @lim::INTEGER OFFSET @off::INTEGER;

-- name: ListPolicyUpgradeNoteHosts :many
SELECT n.id, n.host_id, h.friendly_name, (count(*) OVER ())::INTEGER AS total
FROM policy_upgrade_notes n JOIN hosts h ON h.id = n.host_id
WHERE n.acknowledged_at IS NULL AND n.kind = @kind::TEXT
  AND md5(jsonb_build_array(n.outcome, n.old_start, n.new_start, n.policy_id, n.policy_name, n.legacy_timing_kept)::TEXT) = @group_key::TEXT
  AND (@search::TEXT = '' OR h.friendly_name ILIKE '%' || @search || '%' OR h.hostname ILIKE '%' || @search || '%')
  AND (n.kind <> 'legacy_integrations' OR EXISTS (
    SELECT 1 FROM host_policy_overrides o WHERE o.host_id = n.host_id AND o.settings -> 'integrations' <> '{}'::jsonb))
ORDER BY lower(h.friendly_name), n.host_id
LIMIT @lim::INTEGER OFFSET @off::INTEGER;

-- name: ExportPolicyUpgradeNotes :many
SELECT n.host_id, h.friendly_name, n.policy_name, n.legacy_timing_kept, n.outcome, n.old_start, n.new_start
FROM policy_upgrade_notes n JOIN hosts h ON h.id = n.host_id
WHERE n.acknowledged_at IS NULL AND n.kind = @kind::TEXT AND n.host_id > @after::TEXT
  AND (n.kind <> 'legacy_integrations' OR EXISTS (
    SELECT 1 FROM host_policy_overrides o WHERE o.host_id = n.host_id AND o.settings -> 'integrations' <> '{}'::jsonb))
ORDER BY n.host_id
LIMIT @lim::INTEGER;

-- name: AcknowledgePolicyUpgradeNotesOfKind :execrows
UPDATE policy_upgrade_notes n SET acknowledged_at = CURRENT_TIMESTAMP
WHERE n.acknowledged_at IS NULL AND n.kind = @kind
  AND (n.kind <> 'legacy_integrations' OR EXISTS (
    SELECT 1 FROM host_policy_overrides o WHERE o.host_id = n.host_id AND o.settings -> 'integrations' <> '{}'::jsonb));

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

-- The old settings columns follow the default policy, for older API clients and an older server on the same database.
-- name: UpdatePolicy :exec
WITH follows AS (
    UPDATE settings SET
        default_compliance_mode = CASE @settings::jsonb -> 'integrations' ->> 'compliance_mode' WHEN 'off' THEN 'disabled' WHEN 'scheduled' THEN 'enabled' ELSE 'on-demand' END,
        compliance_scan_interval = COALESCE((@settings::jsonb -> 'integrations' ->> 'compliance_scan_interval_minutes')::INTEGER, 1440)
    WHERE EXISTS (SELECT 1 FROM policies d WHERE d.id = @id AND d.is_default)
)
UPDATE policies SET name = @name, description = @description, priority = @priority, settings = @settings,
       updated_at = CURRENT_TIMESTAMP
WHERE policies.id = @id;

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

-- hosts.host_down_alerts_enabled follows the override, for older API clients and an older server on the same database.
-- name: UpsertHostPolicyOverride :exec
WITH follows AS (
    UPDATE hosts h SET host_down_alerts_enabled = v.enabled, updated_at = NOW()
    FROM (SELECT CASE jsonb_typeof(@settings::jsonb -> 'reporting' -> 'host_down_alerts') WHEN 'boolean'
                 THEN (@settings::jsonb -> 'reporting' -> 'host_down_alerts')::BOOLEAN END AS enabled) v
    WHERE h.id = @host_id AND h.host_down_alerts_enabled IS DISTINCT FROM v.enabled
)
INSERT INTO host_policy_overrides (host_id, settings, legacy_copy, updated_at)
VALUES (@host_id, @settings, false, CURRENT_TIMESTAMP)
ON CONFLICT (host_id) DO UPDATE SET settings = EXCLUDED.settings, legacy_copy = false, updated_at = CURRENT_TIMESTAMP;

-- name: AcknowledgeClearedLegacyIntegrationsNote :exec
UPDATE policy_upgrade_notes n SET acknowledged_at = CURRENT_TIMESTAMP
WHERE n.host_id = @host_id AND n.kind = 'legacy_integrations' AND n.acknowledged_at IS NULL
  AND NOT EXISTS (
    SELECT 1 FROM host_policy_overrides o WHERE o.host_id = n.host_id AND o.settings -> 'integrations' <> '{}'::jsonb);

-- name: DeleteHostPolicyOverride :execrows
WITH follows AS (
    UPDATE hosts h SET host_down_alerts_enabled = NULL, updated_at = NOW()
    WHERE h.id = @host_id AND h.host_down_alerts_enabled IS NOT NULL
)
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
SELECT h.id AS host_id, h.agent_permissions, h.status AS host_status, h.os_type AS host_os_type, h.package_manager AS host_package_manager,
       COALESCE(o.settings, '{}'::jsonb) AS override_settings,
       COALESCE(w.id, '')::TEXT AS policy_id, COALESCE(w.name, '')::TEXT AS policy_name,
       COALESCE(w.settings, '{}'::jsonb) AS policy_settings, COALESCE(w.target_type, '')::TEXT AS target_type,
       (EXISTS (SELECT 1 FROM patch_runs pr WHERE pr.host_id = h.id
                AND pr.status IN ('queued', 'scheduled', 'pending_validation', 'running', 'pending_approval'))
        OR EXISTS (SELECT 1 FROM host_reboots hr WHERE hr.host_id = h.id AND hr.status IN ('queued', 'sent', 'rebooting')))::BOOLEAN AS busy,
       t.fingerprint AS trigger_fingerprint, t.attempts AS trigger_attempts, t.attempted_at AS trigger_attempted_at,
       t.policy_id AS trigger_policy_id
FROM hosts h
LEFT JOIN host_policy_overrides o ON o.host_id = h.id
LEFT JOIN policy_host_triggers t ON t.host_id = h.id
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
WHERE sqlc.narg(host_ids)::TEXT[] IS NULL OR h.id = ANY(sqlc.narg(host_ids)::TEXT[])
ORDER BY h.id;

-- Only what the actions of a host come from. Keep the winner's ORDER BY in step with GetAssignedPolicyForHost.
-- name: ListPolicyActionLayers :many
SELECT h.id AS host_id, (CASE WHEN o.settings ? 'actions' THEN jsonb_build_object('actions', o.settings->'actions') ELSE '{}'::jsonb END)::jsonb AS override_settings,
       COALESCE(w.id, '')::TEXT AS policy_id, COALESCE(w.name, '')::TEXT AS policy_name,
       (CASE WHEN w.settings ? 'actions' THEN jsonb_build_object('actions', w.settings->'actions') ELSE '{}'::jsonb END)::jsonb AS policy_settings, COALESCE(w.target_type, '')::TEXT AS target_type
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
WHERE h.id = ANY(@host_ids::TEXT[])
ORDER BY h.id;

-- Keep the winner's ORDER BY in step with GetAssignedPolicyForHost.
-- name: ListPolicyApprovalLayers :many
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
WHERE h.id = ANY(@host_ids::TEXT[]);

-- Every assignment of a non-default policy, the one that wins on its target first; keep the ORDER BY in step with GetAssignedPolicyForHost.
-- name: ListAssignedSections :many
SELECT pa.target_type, pa.target_id, p.id AS policy_id,
       jsonb_strip_nulls(jsonb_build_object('integrations', p.settings -> 'integrations', 'reporting', p.settings -> 'reporting'))::jsonb AS sections
FROM policy_assignments pa JOIN policies p ON p.id = pa.policy_id
WHERE NOT p.is_default
ORDER BY pa.target_type, pa.target_id, p.priority, p.created_at, p.id;

-- Only hosts whose override or an assigned policy has a reporting section. Keep the winner's ORDER BY in step with GetAssignedPolicyForHost.
-- name: ListPolicyReportingLayers :many
WITH reporting_policies AS (
    SELECT pa.target_type, pa.target_id FROM policy_assignments pa JOIN policies p ON p.id = pa.policy_id
    WHERE NOT p.is_default AND p.settings ? 'reporting'
), cand AS (
    SELECT host_id FROM host_policy_overrides WHERE settings ? 'reporting'
    UNION
    SELECT target_id FROM reporting_policies WHERE target_type = 'host'
    UNION
    SELECT m.host_id FROM reporting_policies r JOIN host_group_memberships m ON m.host_group_id = r.target_id WHERE r.target_type = 'group'
)
SELECT c.host_id::TEXT AS host_id, (COALESCE(o.settings -> 'reporting', '{}'))::jsonb AS override_reporting,
       COALESCE(w.id, '')::TEXT AS policy_id, (COALESCE(w.settings -> 'reporting', '{}'))::jsonb AS policy_reporting
FROM cand c
LEFT JOIN host_policy_overrides o ON o.host_id = c.host_id
LEFT JOIN LATERAL (
    SELECT p.id, p.settings
    FROM policy_assignments pa
    JOIN policies p ON p.id = pa.policy_id
    WHERE NOT p.is_default
      AND ((pa.target_type = 'host' AND pa.target_id = c.host_id)
           OR (pa.target_type = 'group' AND EXISTS (
                SELECT 1 FROM host_group_memberships m WHERE m.host_id = c.host_id AND m.host_group_id = pa.target_id)))
    ORDER BY (pa.target_type = 'host') DESC, p.priority, p.created_at, p.id
    LIMIT 1
) w ON true
WHERE sqlc.narg(host_ids)::TEXT[] IS NULL OR c.host_id = ANY(sqlc.narg(host_ids)::TEXT[]);

-- Keep the winner's ORDER BY in step with GetAssignedPolicyForHost.
-- name: ListOverrideScheduleLayers :many
SELECT o.host_id, h.friendly_name, o.settings AS override_settings,
       COALESCE(w.settings, '{}'::jsonb) AS policy_settings
FROM host_policy_overrides o
JOIN hosts h ON h.id = o.host_id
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
) w ON true
WHERE o.settings -> 'schedule' IS NOT NULL
ORDER BY h.friendly_name, o.host_id;

-- name: GetDefaultPolicySettings :one
SELECT id, name, settings FROM policies WHERE is_default;

-- name: ListPolicyIDsWithRings :many
SELECT DISTINCT policy_id FROM rollout_rings;

-- name: ClaimPolicySchedulerLease :one
INSERT INTO policy_scheduler_leases (name, holder, expires_at)
VALUES (@name, @holder, CURRENT_TIMESTAMP + make_interval(secs => @ttl_seconds::FLOAT8))
ON CONFLICT (name) DO UPDATE SET holder = EXCLUDED.holder, expires_at = EXCLUDED.expires_at
WHERE policy_scheduler_leases.expires_at < CURRENT_TIMESTAMP
RETURNING holder;

-- name: ReleasePolicySchedulerLease :exec
DELETE FROM policy_scheduler_leases WHERE name = @name AND holder = @holder;

-- name: DeleteExpiredLeases :exec
DELETE FROM policy_scheduler_leases WHERE starts_with(name, @prefix::text) AND expires_at < CURRENT_TIMESTAMP;

-- name: ListLeases :many
SELECT name FROM policy_scheduler_leases WHERE starts_with(name, @prefix::text);

-- name: ListHostUpdateFingerprints :many
SELECT host_id,
       COUNT(*)::INTEGER AS updates,
       COUNT(*) FILTER (WHERE is_security_update)::INTEGER AS security_updates,
       md5(string_agg(package_id || '=' || COALESCE(available_version, ''), ',' ORDER BY package_id))::TEXT AS fingerprint,
       md5(COALESCE(string_agg(package_id || '=' || COALESCE(available_version, ''), ',' ORDER BY package_id) FILTER (WHERE is_security_update), ''))::TEXT AS security_fingerprint
FROM host_packages
WHERE needs_update AND host_id = ANY(@host_ids::TEXT[])
GROUP BY host_id;

-- name: EnsurePolicyPatchBatch :exec
INSERT INTO patch_batches (id, max_concurrent, stagger_seconds) VALUES (@id, @max_concurrent, @stagger_seconds)
ON CONFLICT (id) DO UPDATE SET max_concurrent = EXCLUDED.max_concurrent, stagger_seconds = EXCLUDED.stagger_seconds;

-- name: InsertPolicyFire :execrows
INSERT INTO policy_fires (policy_id, fire_at, batch_id) VALUES (@policy_id, @fire_at, @batch_id) ON CONFLICT DO NOTHING;

-- A claim older than stale_seconds (by the DB clock) whose run was never created was left by a sweep that died.
-- name: ListPolicyFireCoveredHosts :many
SELECT c.host_id FROM policy_fire_hosts c
WHERE c.policy_id = @policy_id AND c.fire_at = @fire_at
  AND (c.refusal IS NOT NULL OR c.claimed_at >= LOCALTIMESTAMP - make_interval(secs => @stale_seconds::FLOAT8)
       OR EXISTS (SELECT 1 FROM patch_runs r WHERE r.id = c.patch_run_id));

-- name: PolicyWindowState :one
-- Whether the window of fire_at has fired, and whether the host has had its turn in it. Keep covered in step with ListPolicyFireCoveredHosts.
SELECT EXISTS (SELECT 1 FROM policy_fires f WHERE f.policy_id = @policy_id AND f.fire_at = @fire_at)::BOOLEAN AS fired,
       EXISTS (SELECT 1 FROM policy_fire_hosts c WHERE c.policy_id = @policy_id AND c.fire_at = @fire_at AND c.host_id = @host_id
               AND (c.refusal IS NOT NULL OR c.claimed_at >= LOCALTIMESTAMP - make_interval(secs => @stale_seconds::FLOAT8)
                    OR EXISTS (SELECT 1 FROM patch_runs r WHERE r.id = c.patch_run_id)))::BOOLEAN AS covered;

-- name: ClaimPolicyFireHost :execrows
INSERT INTO policy_fire_hosts AS c (policy_id, fire_at, host_id, patch_run_id, claimed_at)
VALUES (@policy_id, @fire_at, @host_id, @patch_run_id, LOCALTIMESTAMP)
ON CONFLICT (policy_id, fire_at, host_id) DO UPDATE
SET patch_run_id = EXCLUDED.patch_run_id, claimed_at = EXCLUDED.claimed_at, refusal = NULL
WHERE c.refusal IS NULL AND c.claimed_at < LOCALTIMESTAMP - make_interval(secs => @stale_seconds::FLOAT8)
  AND NOT EXISTS (SELECT 1 FROM patch_runs r WHERE r.id = c.patch_run_id);

-- Held FOR UPDATE while the run is inserted; patch_runs_one_per_policy_fire is what finally rules out a second run.
-- name: LockPolicyFireClaim :one
SELECT host_id FROM policy_fire_hosts
WHERE policy_id = @policy_id AND fire_at = @fire_at AND host_id = @host_id AND patch_run_id = @patch_run_id
FOR UPDATE;

-- name: LockPolicyTriggerClaim :one
SELECT host_id FROM policy_host_triggers WHERE host_id = @host_id AND patch_run_id = @patch_run_id FOR UPDATE;

-- name: CountOpenBatchRuns :one
SELECT count(*)::INTEGER FROM patch_runs
WHERE batch_id = @batch_id AND status IN ('queued', 'scheduled', 'pending_validation', 'running', 'pending_approval');

-- name: PolicyFireHasOtherRun :one
SELECT EXISTS (
    SELECT 1 FROM patch_runs
    WHERE host_id = @host_id AND id <> @run_id AND validation_run_id IS NULL AND policy_snapshot ->> 'source' = 'policy'
      AND policy_snapshot ->> 'policy_id' = @policy_id::TEXT AND policy_snapshot ->> 'fire_at' = @fire_at::TEXT
)::BOOLEAN;

-- name: ReleasePolicyFireHost :exec
DELETE FROM policy_fire_hosts
WHERE policy_id = @policy_id AND fire_at = @fire_at AND host_id = @host_id AND patch_run_id = @patch_run_id;

-- name: RefusePolicyFireHost :exec
UPDATE policy_fire_hosts SET refusal = @refusal, patch_run_id = NULL
WHERE policy_id = @policy_id AND fire_at = @fire_at AND host_id = @host_id AND patch_run_id = @patch_run_id;

-- A run a person deletes keeps its host's claim for that window, unlike a run lost by a crash.
-- name: RefusePolicyFireOfRun :exec
UPDATE policy_fire_hosts c SET refusal = @refusal, patch_run_id = NULL
FROM patch_runs r
WHERE r.id = @run_id AND r.policy_snapshot ->> 'source' = 'policy' AND c.host_id = r.host_id
  AND c.policy_id = r.policy_snapshot ->> 'policy_id'
  AND c.fire_at = CASE WHEN r.policy_snapshot ->> 'source' = 'policy' THEN (r.policy_snapshot ->> 'fire_at')::TIMESTAMPTZ AT TIME ZONE 'UTC' END
  AND c.patch_run_id IN (r.id, r.validation_run_id);

-- Compare and swap: the claim only succeeds if the row is still what the sweep read.
-- name: ClaimPolicyHostTrigger :execrows
INSERT INTO policy_host_triggers AS t (host_id, policy_id, fingerprint, attempts, attempted_at, patch_run_id)
VALUES (@host_id, @policy_id, @fingerprint, 1, @now, @patch_run_id)
ON CONFLICT (host_id) DO UPDATE
SET policy_id = EXCLUDED.policy_id,
    attempts = CASE WHEN t.fingerprint = EXCLUDED.fingerprint AND t.policy_id = EXCLUDED.policy_id THEN t.attempts + 1 ELSE 1 END,
    fingerprint = EXCLUDED.fingerprint, attempted_at = EXCLUDED.attempted_at,
    patch_run_id = EXCLUDED.patch_run_id, refusal = NULL
WHERE t.fingerprint IS NOT DISTINCT FROM sqlc.narg(seen_fingerprint)::TEXT
  AND t.attempted_at IS NOT DISTINCT FROM sqlc.narg(seen_attempted_at)::TIMESTAMP;

-- name: RestorePolicyHostTrigger :exec
UPDATE policy_host_triggers
SET policy_id = @policy_id, fingerprint = @fingerprint, attempts = @attempts, attempted_at = @attempted_at, patch_run_id = NULL, refusal = NULL
WHERE host_id = @host_id AND patch_run_id = @claimed_run_id;

-- name: DeletePolicyHostTrigger :exec
DELETE FROM policy_host_triggers WHERE host_id = @host_id AND patch_run_id = @claimed_run_id;

-- name: RefusePolicyHostTrigger :exec
UPDATE policy_host_triggers SET refusal = @refusal, patch_run_id = NULL
WHERE host_id = @host_id AND patch_run_id = @patch_run_id;

-- The policy a host would get from joining only this group; keep the ORDER BY in step with ListPolicyScheduleLayers.
-- name: GetGroupWinningPolicySettings :one
SELECT p.id, p.name, p.settings
FROM policy_assignments pa
JOIN policies p ON p.id = pa.policy_id
WHERE pa.target_type = 'group' AND pa.target_id = @host_group_id AND NOT p.is_default
ORDER BY p.priority, p.created_at, p.id
LIMIT 1;

-- The policy a host in only each group gets; keep the ORDER BY in step with GetAssignedPolicyForHost.
-- name: ListGroupsWinningPolicies :many
SELECT DISTINCT ON (pa.target_id) pa.target_id AS group_id, p.id AS policy_id, p.settings
FROM policy_assignments pa
JOIN policies p ON p.id = pa.policy_id
WHERE pa.target_type = 'group' AND NOT p.is_default
ORDER BY pa.target_id, p.priority, p.created_at, p.id;

-- name: ListHostSecurityUpdateNames :many
SELECT p.name FROM host_packages hp JOIN packages p ON p.id = hp.package_id
WHERE hp.host_id = @host_id AND hp.needs_update AND hp.is_security_update
ORDER BY p.name, p.id;

-- The hosts a non-default policy governs after resolution; keep the winner's ORDER BY in step with GetAssignedPolicyForHost.
-- name: ListPolicyGovernedHosts :many
WITH cand AS (
    SELECT h.id, h.friendly_name FROM hosts h
    WHERE h.id IN (
        SELECT pa.target_id FROM policy_assignments pa WHERE pa.target_type = 'host' AND pa.policy_id = @policy_id::TEXT
        UNION ALL
        SELECT m.host_id FROM policy_assignments pa JOIN host_group_memberships m ON m.host_group_id = pa.target_id
        WHERE pa.target_type = 'group' AND pa.policy_id = @policy_id::TEXT)
), won AS (
    SELECT c.id, c.friendly_name, w.policy_id, w.target_type, w.group_name
    FROM cand c
    LEFT JOIN LATERAL (
        SELECT x.policy_id, x.target_type, x.group_name FROM (
            SELECT p.id AS policy_id, 'host'::TEXT AS target_type, ''::TEXT AS group_name, 0 AS kind,
                   p.priority, p.created_at AS p_created, NULL::TIMESTAMP(3) AS g_created, NULL::TEXT AS g_id
            FROM policy_assignments pa JOIN policies p ON p.id = pa.policy_id
            WHERE pa.target_type = 'host' AND pa.target_id = c.id AND NOT p.is_default
            UNION ALL
            SELECT p.id, 'group', g.name, 1, p.priority, p.created_at, g.created_at, g.id
            FROM host_group_memberships m
            JOIN policy_assignments pa ON pa.target_type = 'group' AND pa.target_id = m.host_group_id
            JOIN policies p ON p.id = pa.policy_id
            JOIN host_groups g ON g.id = m.host_group_id
            WHERE m.host_id = c.id AND NOT p.is_default
        ) x
        ORDER BY x.kind, x.priority, x.p_created, x.policy_id, x.g_created, x.g_id
        LIMIT 1
    ) w ON true
)
SELECT id, friendly_name, COALESCE(target_type, '')::TEXT AS via, COALESCE(group_name, '')::TEXT AS group_name
FROM won WHERE policy_id = @policy_id::TEXT ORDER BY friendly_name, id LIMIT @lim OFFSET @off;

-- name: CountPolicyGovernedHosts :one
WITH cand AS (
    SELECT h.id, h.friendly_name FROM hosts h
    WHERE h.id IN (
        SELECT pa.target_id FROM policy_assignments pa WHERE pa.target_type = 'host' AND pa.policy_id = @policy_id::TEXT
        UNION ALL
        SELECT m.host_id FROM policy_assignments pa JOIN host_group_memberships m ON m.host_group_id = pa.target_id
        WHERE pa.target_type = 'group' AND pa.policy_id = @policy_id::TEXT)
), won AS (
    SELECT c.id, c.friendly_name, w.policy_id, w.target_type, w.group_name
    FROM cand c
    LEFT JOIN LATERAL (
        SELECT x.policy_id, x.target_type, x.group_name FROM (
            SELECT p.id AS policy_id, 'host'::TEXT AS target_type, ''::TEXT AS group_name, 0 AS kind,
                   p.priority, p.created_at AS p_created, NULL::TIMESTAMP(3) AS g_created, NULL::TEXT AS g_id
            FROM policy_assignments pa JOIN policies p ON p.id = pa.policy_id
            WHERE pa.target_type = 'host' AND pa.target_id = c.id AND NOT p.is_default
            UNION ALL
            SELECT p.id, 'group', g.name, 1, p.priority, p.created_at, g.created_at, g.id
            FROM host_group_memberships m
            JOIN policy_assignments pa ON pa.target_type = 'group' AND pa.target_id = m.host_group_id
            JOIN policies p ON p.id = pa.policy_id
            JOIN host_groups g ON g.id = m.host_group_id
            WHERE m.host_id = c.id AND NOT p.is_default
        ) x
        ORDER BY x.kind, x.priority, x.p_created, x.policy_id, x.g_created, x.g_id
        LIMIT 1
    ) w ON true
), governed AS (SELECT id FROM won WHERE policy_id = @policy_id::TEXT)
SELECT count(*)::INTEGER AS hosts,
       count(pc.host_id)::INTEGER AS pending,
       count(pc.apply_requested_at)::INTEGER AS requested
FROM governed LEFT JOIN host_pending_config pc ON pc.host_id = governed.id;

-- The hosts no non-default policy reaches, which the default policy governs.
-- name: ListDefaultPolicyGovernedHosts :many
WITH governed AS (
    SELECT h.id, h.friendly_name FROM hosts h
    WHERE NOT EXISTS (
        SELECT 1 FROM policy_assignments pa JOIN policies p ON p.id = pa.policy_id
        WHERE pa.target_type = 'host' AND pa.target_id = h.id AND NOT p.is_default)
    AND NOT EXISTS (
        SELECT 1 FROM host_group_memberships m
        JOIN policy_assignments pa ON pa.target_type = 'group' AND pa.target_id = m.host_group_id
        JOIN policies p ON p.id = pa.policy_id
        WHERE m.host_id = h.id AND NOT p.is_default)
)
SELECT id, friendly_name FROM governed ORDER BY friendly_name, id LIMIT @lim OFFSET @off;

-- name: CountDefaultPolicyGovernedHosts :one
WITH governed AS (
    SELECT h.id, h.friendly_name FROM hosts h
    WHERE NOT EXISTS (
        SELECT 1 FROM policy_assignments pa JOIN policies p ON p.id = pa.policy_id
        WHERE pa.target_type = 'host' AND pa.target_id = h.id AND NOT p.is_default)
    AND NOT EXISTS (
        SELECT 1 FROM host_group_memberships m
        JOIN policy_assignments pa ON pa.target_type = 'group' AND pa.target_id = m.host_group_id
        JOIN policies p ON p.id = pa.policy_id
        WHERE m.host_id = h.id AND NOT p.is_default)
)
SELECT count(*)::INTEGER AS hosts,
       count(pc.host_id)::INTEGER AS pending,
       count(pc.apply_requested_at)::INTEGER AS requested
FROM governed LEFT JOIN host_pending_config pc ON pc.host_id = governed.id;

-- name: ListHostPolicyOverrides :many
SELECT o.host_id, h.friendly_name, o.updated_at, o.settings
FROM host_policy_overrides o JOIN hosts h ON h.id = o.host_id
ORDER BY h.friendly_name, o.host_id LIMIT @lim OFFSET @off;

-- name: CountHostPolicyOverrides :one
SELECT count(*)::INTEGER FROM host_policy_overrides;

-- Hosts that scan on a schedule and were last told another interval than their policies give them now. Keep the ORDER BY
-- in step with GetAssignedPolicyForHost. Assignments are looked up only when a policy other than the default sets an interval.
-- name: ListScanIntervalsToSend :many
WITH d AS (SELECT (settings -> 'integrations' ->> 'compliance_scan_interval_minutes')::INTEGER AS minutes FROM policies WHERE is_default)
SELECT x.id, x.api_id, x.minutes::INTEGER AS minutes
FROM (
    SELECT h.id, h.api_id, h.compliance_interval_sent,
           COALESCE((o.settings -> 'integrations' ->> 'compliance_scan_interval_minutes')::INTEGER,
                    (w.settings -> 'integrations' ->> 'compliance_scan_interval_minutes')::INTEGER,
                    (SELECT minutes FROM d), @fallback::INTEGER) AS minutes
    FROM hosts h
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
    ) w ON EXISTS (SELECT 1 FROM policies s WHERE NOT s.is_default AND s.settings -> 'integrations' ? 'compliance_scan_interval_minutes')
    WHERE h.compliance_enabled AND NOT h.compliance_on_demand_only
      AND (@held::BOOLEAN OR h.compliance_interval_recheck_at IS NULL OR h.compliance_interval_recheck_at < NOW() - INTERVAL '1 hour')
      AND (sqlc.narg(api_id)::TEXT IS NULL OR h.api_id = sqlc.narg(api_id)::TEXT)
) x
WHERE x.compliance_interval_sent IS DISTINCT FROM x.minutes
ORDER BY x.id;

-- Taken before the messages go out, so that two senders never both tell an agent. A server that stops while it sends
-- leaves the mark, and after a minute the agent is told again. Returns the hosts this sender took.
-- name: TakeScanIntervals :many
UPDATE hosts h SET compliance_interval_sending_at = NOW()
FROM (SELECT unnest(@host_ids::TEXT[]) AS id, unnest(@minutes::INTEGER[]) AS minutes) t
WHERE h.id = t.id AND h.compliance_interval_sent IS DISTINCT FROM t.minutes
  AND (h.compliance_interval_sending_at IS NULL OR h.compliance_interval_sending_at < NOW() - INTERVAL '1 minute')
RETURNING h.id;

-- A host whose agent started or whose connection ended since it was taken is left as not told, and so is one whose agent
-- is about to start with a new config.
-- name: ConfirmScanIntervals :exec
UPDATE hosts h SET compliance_interval_sent = CASE WHEN h.compliance_interval_recheck_at IS NULL OR h.compliance_interval_recheck_at < NOW() - INTERVAL '1 hour' THEN t.minutes END,
    compliance_interval_sent_at = NOW(), compliance_interval_sending_at = NULL,
    compliance_interval_resent = CASE WHEN h.compliance_interval_resent = t.minutes THEN t.minutes END
FROM (SELECT unnest(@host_ids::TEXT[]) AS id, unnest(@minutes::INTEGER[]) AS minutes) t
WHERE h.id = t.id AND h.compliance_interval_sending_at IS NOT NULL;

-- name: ReleaseScanIntervals :exec
UPDATE hosts SET compliance_interval_sending_at = NULL WHERE id = ANY(@host_ids::TEXT[]);

-- A message sent shortly before a connection ended may never have been read. The same interval is sent a second time
-- only once, or an agent that keeps reconnecting would restart its scan timer each time and never scan.
-- name: ForgetUnreadScanInterval :exec
UPDATE hosts SET compliance_interval_resent = compliance_interval_sent, compliance_interval_sent = NULL, compliance_interval_sent_at = NULL
WHERE api_id = @api_id AND compliance_interval_sent_at > NOW() - make_interval(secs => @seconds::FLOAT8)
  AND compliance_interval_resent IS DISTINCT FROM compliance_interval_sent;

-- name: StopScanIntervalSend :exec
UPDATE hosts SET compliance_interval_sending_at = NULL WHERE api_id = @api_id AND compliance_interval_sending_at IS NOT NULL;

-- name: RecheckScanInterval :exec
UPDATE hosts SET compliance_interval_recheck_at = NOW() WHERE id = @host_id;

-- name: ScanIntervalAgentStarted :exec
UPDATE hosts SET compliance_interval_sent = NULL, compliance_interval_sent_at = NULL, compliance_interval_recheck_at = NULL,
    compliance_interval_sending_at = NULL, compliance_interval_resent = NULL
WHERE id = @host_id AND compliance_interval_recheck_at IS NOT NULL;

-- The policy a host in only these groups would get; keep the ORDER BY in step with GetAssignedPolicyForHost.
-- name: GetGroupsWinningPolicySettings :one
SELECT p.id, p.name, p.settings
FROM policy_assignments pa
JOIN policies p ON p.id = pa.policy_id
WHERE pa.target_type = 'group' AND pa.target_id = ANY(@host_group_ids::TEXT[]) AND NOT p.is_default
ORDER BY p.priority, p.created_at, p.id
LIMIT 1;

-- name: GetHostScanInterval :one
SELECT (compliance_enabled AND NOT compliance_on_demand_only)::BOOLEAN AS scheduled, compliance_interval_sent AS minutes,
       (compliance_interval_sent_at IS NOT NULL)::BOOLEAN AS told
FROM hosts WHERE id = @host_id;

-- Makes the next send reach an agent that was never told its interval, or with resend any agent. An agent restarts its scan
-- timer each time it is told.
-- name: ForgetScanInterval :exec
UPDATE hosts SET compliance_interval_sent = NULL, compliance_interval_sent_at = NULL, compliance_interval_resent = NULL
WHERE id = @host_id AND (@resend::BOOLEAN OR compliance_interval_sent_at IS NULL);
