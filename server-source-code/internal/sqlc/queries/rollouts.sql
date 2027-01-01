-- name: ListPolicyRings :many
SELECT id, policy_id, ordinal, soak_minutes, wait_minutes, targets FROM rollout_rings WHERE policy_id = @policy_id ORDER BY ordinal;

-- name: DeletePolicyRings :exec
DELETE FROM rollout_rings WHERE policy_id = @policy_id;

-- name: InsertPolicyRing :exec
INSERT INTO rollout_rings (id, policy_id, ordinal, soak_minutes, wait_minutes, targets) VALUES (@id, @policy_id, @ordinal, @soak_minutes, @wait_minutes, @targets);

-- name: ListRingTargetHosts :many
SELECT r.policy_id, r.id AS ring_id, r.ordinal, (t.value ->> 'id')::TEXT AS host_id
FROM rollout_rings r CROSS JOIN LATERAL jsonb_array_elements(r.targets) t
WHERE r.policy_id = ANY(@policy_ids::TEXT[]) AND t.value ->> 'type' = 'host'
UNION ALL
SELECT r.policy_id, r.id AS ring_id, r.ordinal, m.host_id
FROM rollout_rings r CROSS JOIN LATERAL jsonb_array_elements(r.targets) t
JOIN host_group_memberships m ON m.host_group_id = t.value ->> 'id'
WHERE r.policy_id = ANY(@policy_ids::TEXT[]) AND t.value ->> 'type' = 'group'
ORDER BY 1, 3;

-- name: ListRingTargetGroups :many
SELECT DISTINCT r.policy_id, (t.value ->> 'id')::TEXT AS group_id
FROM rollout_rings r CROSS JOIN LATERAL jsonb_array_elements(r.targets) t
WHERE t.value ->> 'type' = 'group';

-- name: StartRollout :execrows
INSERT INTO rollouts (id, policy_id, policy_name, trigger, fire_at, trigger_ref, status, current_ring, ring_started_at, ring_window_at, rings)
VALUES (@id, @policy_id, @policy_name, @trigger, sqlc.narg(fire_at), @trigger_ref, 'running', 1, @now, sqlc.narg(fire_at), @rings)
ON CONFLICT (policy_id) WHERE status IN ('running', 'soaking', 'halted') DO NOTHING;

-- name: GetActiveRolloutForPolicy :one
SELECT * FROM rollouts WHERE policy_id = @policy_id AND status IN ('running', 'soaking', 'halted');

-- name: GetRollout :one
SELECT * FROM rollouts WHERE id = @id;

-- name: ListRolloutsForPolicy :many
SELECT id, policy_id, policy_name, trigger_ref, status, current_ring, created_at, updated_at, completed_at, trigger, fire_at, ring_started_at, soak_until, halted_reason, rings, ring_window_at, ring_requested_by FROM rollouts WHERE policy_id = @policy_id ORDER BY created_at DESC LIMIT @lim;

-- name: ListProgressingRollouts :many
SELECT id, policy_id, policy_name, trigger_ref, status, current_ring, created_at, updated_at, completed_at, trigger, fire_at, ring_started_at, soak_until, halted_reason, rings, ring_window_at, ring_requested_by FROM rollouts WHERE status IN ('running', 'soaking') ORDER BY created_at;

-- name: ListActiveRollouts :many
SELECT id, policy_id, current_ring FROM rollouts WHERE status IN ('running', 'soaking', 'halted') ORDER BY created_at;

-- name: GetRolloutPackageSet :one
SELECT package_set FROM rollouts WHERE id = @id;

-- name: SetPolicyFireRollout :exec
UPDATE policy_fires SET rollout_id = @rollout_id WHERE policy_id = @policy_id AND fire_at = @fire_at;

-- name: InsertRolloutHost :exec
INSERT INTO rollout_ring_hosts (id, rollout_id, ring_ordinal, ring_id, host_id, status, platform, detail)
VALUES (@id, @rollout_id, @ring_ordinal, @ring_id, @host_id, @status, @platform, sqlc.narg(detail))
ON CONFLICT (rollout_id, host_id) DO NOTHING;

-- An approved validation run is followed by the run its approval created.
-- name: ListRolloutRingHosts :many
SELECT rh.id, rh.host_id, rh.ring_ordinal, rh.status, rh.patch_run_id, rh.platform, rh.planned, rh.detail, rh.claimed_at, rh.waiting_reason,
       COALESCE(pr.id, '')::TEXT AS run_id,
       COALESCE(NULLIF(h.friendly_name, ''), NULLIF(h.hostname, ''), h.id)::TEXT AS host_name, h.api_id, h.status AS host_status, h.os_type, h.os_version, h.package_manager, COALESCE(h.needs_reboot, false)::BOOLEAN AS needs_reboot,
       (h.patch_reboot_pending_boot_time IS NOT NULL)::BOOLEAN AS reboot_pending,
       (h.awaiting_post_patch_report_run_id IS NOT NULL AND h.awaiting_post_patch_report_run_id = pr.id)::BOOLEAN AS awaiting_report,
       (h.last_full_report_at IS NOT NULL AND pr.completed_at IS NOT NULL AND h.last_full_report_at > pr.completed_at)::BOOLEAN AS reported_since,
       h.last_full_report_at, COALESCE(pr.status, '')::TEXT AS run_status, COALESCE(pr.error_message, '')::TEXT AS run_error, pr.started_at AS run_started_at, pr.completed_at AS run_completed_at, pr.package_names AS run_package_names,
       EXISTS (SELECT 1 FROM host_reboots hr WHERE hr.host_id = rh.host_id AND hr.status IN ('queued', 'sent', 'rebooting'))::BOOLEAN AS reboot_active,
       COALESCE((SELECT hr.status FROM host_reboots hr WHERE hr.host_id = rh.host_id AND pr.started_at IS NOT NULL AND hr.created_at >= pr.started_at
                 ORDER BY hr.created_at DESC, hr.id DESC LIMIT 1), '')::TEXT AS last_reboot_status
FROM rollout_ring_hosts rh
JOIN hosts h ON h.id = rh.host_id
LEFT JOIN patch_runs pv ON pv.id = rh.patch_run_id
LEFT JOIN LATERAL (SELECT a.id FROM patch_runs a WHERE pv.status = 'approved' AND a.validation_run_id = pv.id ORDER BY a.created_at DESC, a.id DESC LIMIT 1) ap ON true
LEFT JOIN patch_runs pr ON pr.id = COALESCE(ap.id, rh.patch_run_id)
WHERE rh.rollout_id = @rollout_id AND (sqlc.narg(ring_ordinal)::INTEGER IS NULL OR rh.ring_ordinal = sqlc.narg(ring_ordinal)::INTEGER)
ORDER BY rh.ring_ordinal, rh.host_id;

-- name: ListRolloutPageHosts :many
-- For the page of a rollout. Without with_planned a long list of planned packages is left out: there is one for each host.
SELECT rh.host_id, rh.ring_ordinal, rh.status, rh.patch_run_id, rh.platform, rh.detail, rh.waiting_reason,
       (CASE WHEN @with_planned::boolean OR octet_length(rh.planned::text) <= 8000 THEN rh.planned END)::jsonb AS planned,
       COALESCE(NOT @with_planned::boolean AND octet_length(rh.planned::text) > 8000, false)::boolean AS planned_left_out,
       COALESCE(pr.status, '')::TEXT AS run_status
FROM rollout_ring_hosts rh
JOIN hosts h ON h.id = rh.host_id
LEFT JOIN patch_runs pv ON pv.id = rh.patch_run_id
LEFT JOIN LATERAL (SELECT a.id FROM patch_runs a WHERE pv.status = 'approved' AND a.validation_run_id = pv.id ORDER BY a.created_at DESC, a.id DESC LIMIT 1) ap ON true
LEFT JOIN patch_runs pr ON pr.id = COALESCE(ap.id, rh.patch_run_id)
WHERE rh.rollout_id = @rollout_id
ORDER BY rh.ring_ordinal, rh.host_id;

-- name: CountRolloutRingHosts :one
SELECT count(*)::INTEGER FROM rollout_ring_hosts WHERE rollout_id = @rollout_id AND ring_ordinal = @ring_ordinal;

-- name: MaxRolloutRing :one
SELECT COALESCE(max(ring_ordinal), 0)::INTEGER FROM rollout_ring_hosts WHERE rollout_id = @rollout_id;

-- A claim older than stale_seconds whose run never appeared was left by a sweep that died.
-- name: ClaimRolloutHost :execrows
UPDATE rollout_ring_hosts rh
SET status = 'running', patch_run_id = @patch_run_id, claimed_at = LOCALTIMESTAMP, planned = sqlc.narg(planned), platform = @platform, updated_at = NOW()
WHERE rh.id = @id
  AND EXISTS (SELECT 1 FROM rollouts ro WHERE ro.id = rh.rollout_id AND ro.status = 'running')
  AND (rh.status = 'pending'
       OR (rh.status = 'running' AND rh.claimed_at < LOCALTIMESTAMP - make_interval(secs => @stale_seconds::FLOAT8)
           AND NOT EXISTS (SELECT 1 FROM patch_runs r WHERE r.id = rh.patch_run_id)));

-- name: LockRolloutHostClaim :one
SELECT rh.id FROM rollout_ring_hosts rh WHERE rh.id = @id AND rh.patch_run_id = @patch_run_id AND rh.status = 'running'
  AND EXISTS (SELECT 1 FROM rollouts ro WHERE ro.id = rh.rollout_id AND ro.status = 'running') FOR UPDATE OF rh;

-- A run timed out because its window closed sends its host back for the next window.
-- name: RequeueRolloutHost :execrows
UPDATE rollout_ring_hosts SET status = 'pending', patch_run_id = NULL, claimed_at = NULL, updated_at = NOW()
WHERE id = @id AND status = 'running' AND patch_run_id = @patch_run_id;

-- name: ReleaseRolloutHost :exec
UPDATE rollout_ring_hosts SET status = 'pending', patch_run_id = NULL, claimed_at = NULL, updated_at = NOW()
WHERE id = @id AND patch_run_id = @patch_run_id;

-- A host whose run succeeded keeps a waiting reason until it passes the gate; without one it counts as passed.
-- name: SetRolloutHostStatus :execrows
UPDATE rollout_ring_hosts SET status = @status, detail = sqlc.narg(detail), platform = COALESCE(sqlc.narg(platform), platform), updated_at = NOW(),
    waiting_reason = CASE WHEN @status = 'succeeded' AND patch_run_id IS NOT NULL THEN 'waiting for the check after its patch run' ELSE waiting_reason END
WHERE id = @id AND status = @from_status;

-- name: SetRolloutHostRun :execrows
UPDATE rollout_ring_hosts SET patch_run_id = @run_id, updated_at = NOW()
WHERE id = @id AND patch_run_id = @from_run_id AND status IN ('running', 'succeeded');

-- Before a resume resets them, the lost runs of hosts whose agent disconnected are ended, so a late report is refused.
-- name: SupersedeDisconnectedRolloutRuns :execrows
UPDATE patch_runs pr SET status = 'failed', error_message = @error_message, updated_at = NOW(),
    failure_cause = COALESCE(pr.failure_cause, @failure_cause::text),
    failure_evidence = COALESCE(pr.failure_evidence, NULLIF(left(btrim(split_part(COALESCE(pr.error_message, ''), E'\n', 1), E' \t\r'), 300), ''))
FROM rollout_ring_hosts rh
WHERE rh.rollout_id = @rollout_id AND rh.ring_ordinal = @ring_ordinal AND rh.patch_run_id = pr.id
  AND rh.status IN ('failed', 'running') AND pr.status = 'agent_disconnected';

-- name: ResetFailedRolloutHosts :execrows
UPDATE rollout_ring_hosts rh SET status = 'pending', patch_run_id = NULL, claimed_at = NULL, detail = NULL, updated_at = NOW()
WHERE rh.rollout_id = @rollout_id AND rh.ring_ordinal = @ring_ordinal
  AND (rh.status = 'failed'
       OR (rh.status = 'skipped' AND rh.detail = ANY(@retry_skipped::TEXT[]))
       OR (rh.status = 'running' AND EXISTS (SELECT 1 FROM patch_runs r WHERE r.id = rh.patch_run_id AND r.status IN ('failed', 'timed_out', 'cancelled', 'skipped', 'agent_disconnected', 'declined'))));

-- Takes ring 1's hosts as the policy has them now, as long as no ring 1 host of the rollout was patched or failed.
-- name: RereadRolloutRingOne :execrows
INSERT INTO rollout_ring_hosts (id, rollout_id, ring_ordinal, ring_id, host_id, status)
SELECT gen_random_uuid()::TEXT, ro.id, 1, x.ring_id, x.host_id, 'pending'
FROM rollouts ro
CROSS JOIN LATERAL (
    SELECT DISTINCT h.id AS host_id, r.id AS ring_id
    FROM rollout_rings r CROSS JOIN LATERAL jsonb_array_elements(r.targets) t
    LEFT JOIN host_group_memberships m ON t.value ->> 'type' = 'group' AND m.host_group_id = t.value ->> 'id'
    JOIN hosts h ON h.id = CASE WHEN t.value ->> 'type' = 'host' THEN t.value ->> 'id' ELSE m.host_id END
    WHERE r.policy_id = ro.policy_id AND r.ordinal = 1
) x
WHERE ro.id = @rollout_id AND ro.current_ring = 1
  AND NOT EXISTS (SELECT 1 FROM rollout_ring_hosts d WHERE d.rollout_id = ro.id AND d.ring_ordinal = 1 AND d.status <> 'skipped')
ON CONFLICT (rollout_id, host_id) DO UPDATE SET ring_ordinal = 1, ring_id = EXCLUDED.ring_id, status = 'pending', detail = NULL, updated_at = NOW()
WHERE rollout_ring_hosts.ring_ordinal > 1;

-- name: SkipRolloutHost :execrows
UPDATE rollout_ring_hosts SET status = 'skipped', detail = @detail, updated_at = NOW()
WHERE rollout_id = @rollout_id AND host_id = @host_id AND ring_ordinal = @ring_ordinal AND status IN ('pending', 'running', 'failed', 'succeeded');

-- name: MoveRolloutHostToApprovedRun :exec
UPDATE rollout_ring_hosts rh SET patch_run_id = a.id, updated_at = NOW()
FROM patch_runs a
WHERE a.validation_run_id = @run_id AND rh.patch_run_id = @run_id AND rh.host_id = a.host_id;

-- name: SkipRolloutHostOfRun :many
UPDATE rollout_ring_hosts rh SET status = 'skipped', detail = @detail, updated_at = NOW()
FROM patch_runs r
WHERE r.id = @run_id AND r.policy_snapshot ->> 'source' = 'policy' AND rh.host_id = r.host_id
  AND rh.rollout_id = r.policy_snapshot ->> 'rollout_id' AND rh.status = 'running' AND rh.patch_run_id IN (r.id, r.validation_run_id)
RETURNING rh.rollout_id, rh.ring_ordinal, rh.host_id;

-- Hosts that keep a ring halted: failed, or running a run that ended badly; keep in step with ResetFailedRolloutHosts.
-- name: CountFailedRolloutRingHosts :one
SELECT count(*)::INTEGER FROM rollout_ring_hosts rh
WHERE rh.rollout_id = @rollout_id AND rh.ring_ordinal = @ring_ordinal
  AND (rh.status = 'failed'
       OR (rh.status = 'running' AND EXISTS (SELECT 1 FROM patch_runs r WHERE r.id = rh.patch_run_id AND r.status IN ('failed', 'timed_out', 'cancelled', 'skipped', 'agent_disconnected', 'declined'))));

-- Ring hosts failed because their agent's result was lost, whose run has since ended.
-- name: ListRecoveredDisconnectedRingHosts :many
SELECT rh.id, rh.rollout_id, rh.ring_ordinal, r.status AS rollout_status, pr.status AS run_status
FROM rollout_ring_hosts rh
JOIN rollouts r ON r.id = rh.rollout_id AND r.current_ring = rh.ring_ordinal
JOIN patch_runs pr ON pr.id = rh.patch_run_id
WHERE rh.status = 'failed' AND rh.detail = @detail AND r.status IN ('running', 'halted') AND pr.status IN ('completed', 'failed')
ORDER BY rh.rollout_id, rh.id;

-- name: CountUnfinishedRolloutRingHosts :one
SELECT count(*)::INTEGER FROM rollout_ring_hosts
WHERE rollout_id = @rollout_id AND ring_ordinal = @ring_ordinal AND status IN ('pending', 'running', 'failed');

-- name: SkipOpenRolloutHosts :execrows
UPDATE rollout_ring_hosts SET status = 'skipped', detail = @detail, updated_at = NOW()
WHERE rollout_id = @rollout_id AND ring_ordinal = @ring_ordinal AND status IN ('pending', 'running', 'failed');

-- name: HaltRollout :execrows
UPDATE rollouts SET status = 'halted', halted_reason = @reason, updated_at = NOW()
WHERE id = @id AND status = 'running' AND current_ring = @ring;

-- name: SoakRollout :execrows
UPDATE rollouts SET status = 'soaking', soak_until = @soak_until, package_set = COALESCE(sqlc.narg(package_set), package_set), updated_at = NOW()
WHERE id = @id AND status = 'running' AND current_ring = @ring;

-- name: AdvanceRollout :execrows
UPDATE rollouts SET status = 'running', current_ring = current_ring + 1, ring_started_at = sqlc.narg(now), ring_window_at = NULL, soak_until = NULL, halted_reason = NULL,
    ring_requested_by = sqlc.narg(requested_by),
    package_set = COALESCE(sqlc.narg(package_set), package_set), updated_at = NOW()
WHERE id = @id AND current_ring = @ring AND status = ANY(@from_statuses::TEXT[]);

-- name: CompleteRollout :execrows
UPDATE rollouts SET status = 'completed', completed_at = @now, soak_until = NULL, updated_at = NOW()
WHERE id = @id AND current_ring = @ring AND status = ANY(@from_statuses::TEXT[]);

-- name: ResumeRollout :execrows
UPDATE rollouts SET status = 'running', ring_started_at = NULL, halted_reason = NULL, ring_requested_by = sqlc.narg(requested_by), updated_at = NOW()
WHERE id = @id AND status = 'halted';

-- A ring started by an administrator gets its start time from the next sweep's clock.
-- name: SetRolloutRingStarted :execrows
UPDATE rollouts SET ring_started_at = @now, updated_at = NOW()
WHERE id = @id AND current_ring = @ring AND status = 'running' AND ring_started_at IS NULL;

-- name: CancelRollout :execrows
UPDATE rollouts SET status = 'cancelled', completed_at = @now, soak_until = NULL, updated_at = NOW()
WHERE id = @id AND status IN ('running', 'soaking', 'halted');

-- name: SkipPendingRolloutHosts :execrows
UPDATE rollout_ring_hosts SET status = 'skipped', detail = @detail, updated_at = NOW()
WHERE rollout_id = @rollout_id AND status = 'pending';

-- name: SetRolloutRingWindow :execrows
UPDATE rollouts SET ring_window_at = @window_at, updated_at = NOW()
WHERE id = @id AND current_ring = @ring AND status = 'running' AND (ring_window_at IS NULL OR ring_window_at < @window_at);

-- name: InsertRolloutEvent :exec
INSERT INTO rollout_events (id, rollout_id, event, host_id, user_id, detail) VALUES (@id, @rollout_id, @event, sqlc.narg(host_id), sqlc.narg(user_id), sqlc.narg(detail));

-- name: HasRolloutEvent :one
SELECT EXISTS (SELECT 1 FROM rollout_events WHERE rollout_id = @rollout_id AND event = @event)::BOOLEAN;

-- The time in the event is the sweep's clock in UTC, always in the same format, so text order is time order.
-- name: RolloutHaltToldSince :one
SELECT EXISTS (SELECT 1 FROM rollout_events WHERE rollout_id = @rollout_id AND event IN ('halted', 'halt_reminded') AND detail ->> 'at' > @since::TEXT)::BOOLEAN;

-- name: HasRolloutHostEvent :one
SELECT EXISTS (SELECT 1 FROM rollout_events WHERE rollout_id = @rollout_id AND event = @event AND host_id = @host_id
               AND detail ->> 'ring' = @ring::TEXT)::BOOLEAN;

-- name: ListRolloutEvents :many
SELECT id, event, host_id, user_id, detail, created_at FROM rollout_events WHERE rollout_id = @rollout_id ORDER BY created_at, id
LIMIT @lim OFFSET @off;

-- name: CountRolloutEvents :one
SELECT count(*)::INTEGER FROM rollout_events WHERE rollout_id = @rollout_id;

-- Windows Update and macOS system update rows exist only while missing; rings verify them from run results.
-- name: ListHostPendingPackages :many
SELECT p.name, COALESCE(hp.available_version, '')::TEXT AS available_version, hp.is_security_update,
       COALESCE(lower(hp.wua_guid), '')::TEXT AS wua_guid, COALESCE(hp.wua_revision_number, 0)::INTEGER AS wua_revision,
       (COALESCE(hp.category, '') = 'macos-update')::BOOLEAN AS macos_update,
       COALESCE(hp.wua_browse_only, false)::BOOLEAN AS unverifiable, COALESCE(hp.winget_id, '')::TEXT AS winget_id
FROM host_packages hp JOIN packages p ON p.id = hp.package_id
WHERE hp.host_id = @host_id AND hp.needs_update
ORDER BY p.name, p.id;

-- Windows Updates are verified from run results, so their inventory rows (pending or installed KBs) are left out.
-- name: ListHostInstalledVersions :many
SELECT p.name, hp.current_version, COALESCE(hp.winget_id, '')::TEXT AS winget_id
FROM host_packages hp JOIN packages p ON p.id = hp.package_id
WHERE hp.host_id = @host_id AND COALESCE(hp.wua_guid, '') = '' AND COALESCE(hp.wua_kb, '') = '' AND hp.current_version <> 'pending'
ORDER BY p.name, hp.current_version;

-- name: ListHostWingetVersions :many
SELECT hp.winget_id::TEXT AS winget_id, hp.current_version FROM host_packages hp
WHERE hp.host_id = @host_id AND hp.winget_id = ANY(@winget_ids::TEXT[])
ORDER BY hp.winget_id;

-- name: ListHostPackageVersions :many
SELECT p.name, hp.current_version, COALESCE(hp.available_version, '')::TEXT AS available_version, hp.needs_update
FROM host_packages hp JOIN packages p ON p.id = hp.package_id
WHERE hp.host_id = @host_id AND p.name = ANY(@names::TEXT[]);

-- name: ListRolloutHostIDs :many
SELECT host_id FROM rollout_ring_hosts WHERE rollout_id = @rollout_id ORDER BY host_id;

-- name: ListRunInstalledWUA :many
SELECT identifier, COALESCE(revision_number, 0)::INTEGER AS revision, status FROM patch_run_items
WHERE patch_run_id = @patch_run_id AND kind = 'wua' ORDER BY identifier;

-- name: ListRunConfirmedSoftwareUpdates :many
SELECT identifier, COALESCE(version, '')::TEXT AS version FROM patch_run_items
WHERE patch_run_id = @patch_run_id AND kind = 'softwareupdate' AND status = 'confirmed' ORDER BY identifier;

-- name: SetRolloutHostWaitingReasons :exec
UPDATE rollout_ring_hosts rh SET waiting_reason = NULLIF(v.reason, '')
FROM (SELECT unnest(@ids::TEXT[]) AS id, unnest(@reasons::TEXT[]) AS reason) v
WHERE rh.id = v.id AND rh.waiting_reason IS DISTINCT FROM NULLIF(v.reason, '');

-- name: GetHostRollout :one
-- The policy's active rollout and the host's place in it, if any. The host waits while it still gets a run, which
-- includes a run that was never made or ran out of its window: the next sweep queues those again.
SELECT r.status, r.current_ring, r.ring_started_at, r.ring_window_at, r.soak_until,
       COALESCE(rh.ring_ordinal, 0)::INTEGER AS host_ring,
       COALESCE(rh.status = 'pending' OR (rh.status = 'running' AND (pr.id IS NULL OR (pr.status = 'timed_out' AND pr.error_message = @window_closed::TEXT))), FALSE)::BOOLEAN AS host_waits
FROM rollouts r LEFT JOIN rollout_ring_hosts rh ON rh.rollout_id = r.id AND rh.host_id = @host_id
LEFT JOIN patch_runs pv ON pv.id = rh.patch_run_id
LEFT JOIN LATERAL (SELECT a.id FROM patch_runs a WHERE pv.status = 'approved' AND a.validation_run_id = pv.id ORDER BY a.created_at DESC, a.id DESC LIMIT 1) ap ON true
LEFT JOIN patch_runs pr ON pr.id = COALESCE(ap.id, rh.patch_run_id)
WHERE r.policy_id = @policy_id AND r.status IN ('running', 'soaking', 'halted');

-- name: GetHostRing :one
-- How many rings the policy has, and the first one that contains the host, or 0.
SELECT COUNT(*)::INTEGER AS rings, COALESCE(MIN(r.ordinal) FILTER (WHERE EXISTS (
    SELECT 1 FROM jsonb_array_elements(r.targets) t
    WHERE (t.value ->> 'type' = 'host' AND t.value ->> 'id' = @host_id::TEXT)
       OR (t.value ->> 'type' = 'group' AND EXISTS (SELECT 1 FROM host_group_memberships m WHERE m.host_id = @host_id::TEXT AND m.host_group_id = t.value ->> 'id')))), 0)::INTEGER AS host_ring
FROM rollout_rings r WHERE r.policy_id = @policy_id;
