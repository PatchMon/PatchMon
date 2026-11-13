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

-- Other member hosts disrupted now: dispatched patch runs (unless reboots only), reboots in progress, and
-- runs that just finished and are about to reboot.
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
               AND (pr.reboot_policy = 'always' OR (pr.reboot_policy = 'if_required' AND pr.reboot_required IS NOT FALSE))
               AND pr.completed_at > NOW() - INTERVAL '10 minutes'
               AND NOT EXISTS (SELECT 1 FROM host_reboots r WHERE r.patch_run_id = pr.id)));

-- Predecessor hosts that are disrupted now, or have a patch run (unless reboots only) or reboot that became
-- due at or before due_at and has not finished.
-- name: CountPendingPredecessors :one
WITH preds AS (
    SELECT t.target_id AS host_id FROM coordination_rule_targets t WHERE t.rule_id = @rule_id AND t.role = 'predecessor' AND t.target_type = 'host'
    UNION
    SELECT m.host_id FROM coordination_rule_targets t JOIN host_group_memberships m ON m.host_group_id = t.target_id
    WHERE t.rule_id = @rule_id AND t.role = 'predecessor' AND t.target_type = 'group'
)
SELECT count(*)::INTEGER FROM preds pd
WHERE pd.host_id <> @host_id::TEXT AND (
    (NOT @reboots_only::BOOLEAN AND EXISTS (SELECT 1 FROM patch_runs pr WHERE pr.host_id = pd.host_id AND NOT pr.dry_run
        AND (pr.status = 'running'
             OR (pr.status IN ('scheduled', 'queued', 'pending_approval', 'approved') AND COALESCE(pr.scheduled_at, pr.created_at) <= @due_at::TIMESTAMP))))
    OR EXISTS (SELECT 1 FROM host_reboots r WHERE r.host_id = pd.host_id
        AND (r.status IN ('sent', 'rebooting') OR (r.status = 'queued' AND COALESCE(r.scheduled_at, r.created_at) <= @due_at::TIMESTAMP))));
