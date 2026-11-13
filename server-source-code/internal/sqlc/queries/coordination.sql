-- name: ListCoordinationRules :many
SELECT * FROM coordination_rules ORDER BY name, id;

-- name: GetCoordinationRule :one
SELECT * FROM coordination_rules WHERE id = @id;

-- name: InsertCoordinationRule :exec
INSERT INTO coordination_rules (id, name, kind, limit_count, reboots_only, wait_minutes, enabled)
VALUES (@id, @name, @kind, sqlc.narg(limit_count), @reboots_only, sqlc.narg(wait_minutes), @enabled);

-- name: UpdateCoordinationRule :execrows
UPDATE coordination_rules SET name = @name, kind = @kind, limit_count = sqlc.narg(limit_count), reboots_only = @reboots_only,
    wait_minutes = sqlc.narg(wait_minutes), enabled = @enabled, updated_at = NOW()
WHERE id = @id;

-- name: DeleteCoordinationRule :execrows
DELETE FROM coordination_rules WHERE id = @id;

-- name: ListCoordinationRuleTargets :many
SELECT rule_id, target_type, target_id, role FROM coordination_rule_targets WHERE rule_id = ANY(@rule_ids::TEXT[]) ORDER BY rule_id, role, target_type, target_id;

-- name: DeleteCoordinationRuleTargets :exec
DELETE FROM coordination_rule_targets WHERE rule_id = @rule_id;

-- name: InsertCoordinationRuleTarget :exec
INSERT INTO coordination_rule_targets (rule_id, target_type, target_id, role) VALUES (@rule_id, @target_type, @target_id, @role);

-- The rules that cover a host as a member, oldest first by ID so locks are always taken in one order.
-- name: ListCoordinationRulesForHost :many
SELECT DISTINCT r.id, r.name, r.kind, r.limit_count, r.reboots_only, r.wait_minutes
FROM coordination_rules r JOIN coordination_rule_targets t ON t.rule_id = r.id
WHERE r.enabled AND t.role = 'member'
  AND ((t.target_type = 'host' AND t.target_id = @host_id)
       OR (t.target_type = 'group' AND t.target_id IN (SELECT host_group_id FROM host_group_memberships WHERE host_id = @host_id)))
ORDER BY r.id;

-- name: LockCoordinationRule :exec
SELECT pg_advisory_xact_lock(hashtextextended('patchmon.coord:' || @rule_id::text, 0));

-- Other member hosts disrupted now: dispatched patch runs (unless reboots only), reboots in progress, a run
-- that just finished and has no reboot row yet, and a queued post-patch reboot until it ends or expires (24 h).
-- name: CountCoordinationDisruptions :one
WITH members AS (
    SELECT t.target_id AS host_id FROM coordination_rule_targets t WHERE t.rule_id = @rule_id AND t.role = 'member' AND t.target_type = 'host'
    UNION
    SELECT m.host_id FROM coordination_rule_targets t JOIN host_group_memberships m ON m.host_group_id = t.target_id
    WHERE t.rule_id = @rule_id AND t.role = 'member' AND t.target_type = 'group'
)
SELECT count(*)::INTEGER FROM members m
WHERE m.host_id <> @host_id AND (
    (NOT @reboots_only::BOOLEAN AND EXISTS (SELECT 1 FROM patch_runs pr WHERE pr.host_id = m.host_id AND pr.status = 'running' AND NOT pr.dry_run))
    OR EXISTS (SELECT 1 FROM host_reboots r WHERE r.host_id = m.host_id AND r.status IN ('sent', 'rebooting'))
    OR EXISTS (SELECT 1 FROM patch_runs pr WHERE pr.host_id = m.host_id AND pr.status = 'completed' AND NOT pr.dry_run
               AND pr.completed_at > NOW() - INTERVAL '10 minutes'
               AND (pr.reboot_policy = 'always' OR (pr.reboot_policy = 'if_required' AND pr.reboot_required IS NOT FALSE))
               AND NOT EXISTS (SELECT 1 FROM host_reboots r WHERE r.patch_run_id = pr.id))
    OR EXISTS (SELECT 1 FROM host_reboots q WHERE q.host_id = m.host_id AND q.status = 'queued' AND q.patch_run_id IS NOT NULL
               AND COALESCE(q.scheduled_at, q.created_at) > NOW() - INTERVAL '24 hours'
               AND NOT (@is_reboot::BOOLEAN AND (COALESCE(q.scheduled_at, q.created_at), q.host_id) > (@due_at::TIMESTAMP, @host_id::TEXT))));

-- Unfinished predecessor work due by due_at. The mutual tie-break stops two after rules waiting on each other;
-- see the design notes before changing it.
-- name: CountPendingPredecessors :one
WITH members AS (
    SELECT t.target_id AS host_id FROM coordination_rule_targets t WHERE t.rule_id = @rule_id AND t.role = 'member' AND t.target_type = 'host'
    UNION
    SELECT m.host_id FROM coordination_rule_targets t JOIN host_group_memberships m ON m.host_group_id = t.target_id
    WHERE t.rule_id = @rule_id AND t.role = 'member' AND t.target_type = 'group'
), raw_preds AS (
    SELECT t.target_id AS host_id FROM coordination_rule_targets t WHERE t.rule_id = @rule_id AND t.role = 'predecessor' AND t.target_type = 'host'
    UNION
    SELECT m.host_id FROM coordination_rule_targets t JOIN host_group_memberships m ON m.host_group_id = t.target_id
    WHERE t.rule_id = @rule_id AND t.role = 'predecessor' AND t.target_type = 'group'
), preds AS (
    SELECT p.host_id, EXISTS (
        SELECT 1 FROM coordination_rules r2
        JOIN coordination_rule_targets tm ON tm.rule_id = r2.id AND tm.role = 'member'
        JOIN coordination_rule_targets tp ON tp.rule_id = r2.id AND tp.role = 'predecessor'
        WHERE r2.enabled AND r2.kind = 'after'
          AND ((tm.target_type = 'host' AND tm.target_id = p.host_id)
               OR (tm.target_type = 'group' AND tm.target_id IN (SELECT host_group_id FROM host_group_memberships WHERE host_id = p.host_id)))
          AND ((tp.target_type = 'host' AND tp.target_id = @host_id::TEXT)
               OR (tp.target_type = 'group' AND tp.target_id IN (SELECT host_group_id FROM host_group_memberships WHERE host_id = @host_id::TEXT)))
          AND (NOT r2.reboots_only OR @reboots_only::BOOLEAN)
          AND NOT EXISTS (SELECT 1 FROM coordination_rule_targets sm WHERE sm.rule_id = r2.id AND sm.role = 'member'
              AND ((sm.target_type = 'host' AND sm.target_id = @host_id::TEXT)
                   OR (sm.target_type = 'group' AND sm.target_id IN (SELECT host_group_id FROM host_group_memberships WHERE host_id = @host_id::TEXT))))
    ) AS mutual
    FROM raw_preds p
    WHERE p.host_id <> @host_id::TEXT AND p.host_id NOT IN (SELECT host_id FROM members)
)
SELECT count(*)::INTEGER FROM preds pd
WHERE (
    (NOT @reboots_only::BOOLEAN AND EXISTS (SELECT 1 FROM patch_runs pr WHERE pr.host_id = pd.host_id AND NOT pr.dry_run
        AND (pr.status = 'running'
             OR ((pr.status IN ('scheduled', 'queued')
                  OR (pr.status = 'pending_approval' AND pr.dispatch_deadline IS NOT NULL AND pr.dispatch_deadline > NOW()))
                 AND (COALESCE(pr.scheduled_at, pr.created_at) < @due_at::TIMESTAMP
                      OR (COALESCE(pr.scheduled_at, pr.created_at) = @due_at::TIMESTAMP AND (NOT pd.mutual OR pd.host_id < @host_id::TEXT)))))))
    OR EXISTS (SELECT 1 FROM host_reboots r WHERE r.host_id = pd.host_id
        AND (r.status IN ('sent', 'rebooting')
             OR (r.status = 'queued' AND (COALESCE(r.scheduled_at, r.created_at) < @due_at::TIMESTAMP
                 OR (COALESCE(r.scheduled_at, r.created_at) = @due_at::TIMESTAMP AND (NOT pd.mutual OR pd.host_id < @host_id::TEXT)))))));

-- Every enabled after rule's members and predecessors, groups expanded, by ID only, for the loop checks.
-- name: CountAfterRuleHosts :one
SELECT count(*)::INTEGER FROM (
    SELECT 1 FROM coordination_rule_targets t JOIN coordination_rules r ON r.id = t.rule_id
    WHERE r.enabled AND r.kind = 'after' AND t.target_type = 'host'
    UNION ALL
    SELECT 1 FROM coordination_rule_targets t JOIN coordination_rules r ON r.id = t.rule_id
    JOIN host_group_memberships m ON m.host_group_id = t.target_id
    WHERE r.enabled AND r.kind = 'after' AND t.target_type = 'group'
    LIMIT 200001
) capped;

-- name: ListAfterRuleHosts :many
SELECT t.rule_id, t.role, t.target_id AS host_id
FROM coordination_rule_targets t JOIN coordination_rules r ON r.id = t.rule_id
WHERE r.enabled AND r.kind = 'after' AND t.target_type = 'host'
UNION ALL
SELECT t.rule_id, t.role, m.host_id
FROM coordination_rule_targets t JOIN coordination_rules r ON r.id = t.rule_id
JOIN host_group_memberships m ON m.host_group_id = t.target_id
WHERE r.enabled AND r.kind = 'after' AND t.target_type = 'group'
LIMIT 200001;

-- name: ListCoordinationRuleNames :many
SELECT id, name FROM coordination_rules WHERE id = ANY(@ids::TEXT[]);

-- name: ListLoopWarnedRules :many
SELECT id FROM coordination_rules WHERE cycle_warning;

-- name: SetCoordinationLoopWarnings :exec
UPDATE coordination_rules SET cycle_warning = CASE
        WHEN NOT @checked::BOOLEAN OR NOT enabled OR kind <> 'after' THEN NULL
        ELSE id = ANY(@looped::TEXT[]) END
WHERE cycle_warning IS DISTINCT FROM CASE
        WHEN NOT @checked::BOOLEAN OR NOT enabled OR kind <> 'after' THEN NULL
        ELSE id = ANY(@looped::TEXT[]) END;

-- name: CountCoordinationRules :one
SELECT count(*)::INTEGER FROM coordination_rules;

-- name: HasEnabledAfterRules :one
SELECT EXISTS (SELECT 1 FROM coordination_rules WHERE enabled AND kind = 'after');

-- name: LockCoordinationRuleWrites :exec
SELECT pg_advisory_xact_lock(hashtextextended('patchmon.coord-writes', 0));

-- name: GroupsInAfterRules :one
SELECT EXISTS (SELECT 1 FROM coordination_rule_targets t JOIN coordination_rules r ON r.id = t.rule_id
    WHERE r.enabled AND r.kind = 'after' AND t.target_type = 'group' AND t.target_id = ANY(@group_ids::TEXT[]));

-- name: HostsInAfterRules :one
SELECT EXISTS (SELECT 1 FROM coordination_rule_targets t JOIN coordination_rules r ON r.id = t.rule_id
    WHERE r.enabled AND r.kind = 'after' AND (
        (t.target_type = 'host' AND t.target_id = ANY(@host_ids::TEXT[]))
        OR (t.target_type = 'group' AND t.target_id IN (SELECT host_group_id FROM host_group_memberships WHERE host_id = ANY(@host_ids::TEXT[])))));
