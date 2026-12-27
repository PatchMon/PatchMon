-- The snapshot itself is not read: with its storages it can take 200 KB for one guest.
-- name: ListReadinessRows :many
SELECT h.id AS host_id, h.friendly_name AS host_name, h.api_id AS host_api_id,
    l.guest_id, l.trust, l.verified_by, l.unlinked, l.problem, l.pinned_external_id, l.pinned_uuid, l.pinned_uid,
    COALESCE(g.external_id, '')::text AS external_id, COALESCE(g.kind, '')::text AS kind, g.hardware_uuid, g.platform_uid, g.macs, g.gone_at,
    COALESCE(g.snapshot->'supported' = 'true'::jsonb, false)::boolean AS snapshot_supported, COALESCE(g.snapshot->>'reason', '')::text AS snapshot_reason,
    COALESCE((SELECT max(GREATEST(CASE WHEN jsonb_typeof(st->'used_percent') = 'number' THEN (st->>'used_percent')::float8 END, CASE WHEN jsonb_typeof(st->'metadata_percent') = 'number' THEN (st->>'metadata_percent')::float8 END))
        FROM jsonb_array_elements(CASE WHEN jsonb_typeof(g.snapshot->'storage') = 'array' THEN g.snapshot->'storage' ELSE '[]'::jsonb END) st), 0)::float8 AS storage_used,
    COALESCE(hv.host_id, '')::text AS node_host_id, COALESCE(hv.id_label, '')::text AS id_label, COALESCE(hv.inventory_allowed, false)::boolean AS inventory_allowed,
    COALESCE(hv.snapshots_allowed, false)::boolean AS snapshots_allowed, hv.max_used_percent, hv.capabilities, hv.reported_at,
    COALESCE(NULLIF(n.friendly_name, ''), hv.node_name, '')::text AS node_name, COALESCE(n.api_id, '')::text AS node_api_id
FROM hosts h
LEFT JOIN host_hypervisor_links l ON l.host_id = h.id
LEFT JOIN hypervisor_guests g ON g.id = l.guest_id
LEFT JOIN hypervisors hv ON hv.host_id = COALESCE(g.node_host_id,
    (SELECT x.host_id FROM hypervisors x WHERE x.cluster_key = l.pinned_cluster_key AND NOT x.inventory_allowed ORDER BY x.host_id LIMIT 1))
LEFT JOIN hosts n ON n.id = hv.host_id
WHERE h.id = ANY(sqlc.arg('host_ids')::text[])
ORDER BY h.id;

-- name: InsertGuestJob :execrows
INSERT INTO guest_jobs (id, node_host_id, host_id, op, request, proof, patch_run_id, snapshot_id, guest_id, requested_by_user_id, status, deadline_at, created_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, 'queued', $11, $12)
ON CONFLICT (host_id) WHERE op = 'read_proof' AND status IN ('queued', 'sent', 'started') DO NOTHING;

-- name: GetGuestJob :one
SELECT * FROM guest_jobs WHERE id = $1;

-- name: LockGuestJob :one
SELECT * FROM guest_jobs WHERE id = $1 FOR UPDATE;

-- name: ListQueuedGuestJobs :many
SELECT j.id, j.op, j.node_host_id, n.api_id AS node_api_id, h.api_id AS host_api_id
FROM guest_jobs j
JOIN hosts n ON n.id = j.node_host_id
JOIN hosts h ON h.id = j.host_id
WHERE j.status = 'queued' AND j.deadline_at > sqlc.arg('now')::timestamptz
ORDER BY (j.patch_run_id IS NULL AND j.snapshot_id IS NULL), j.created_at, j.id
LIMIT 10000;

-- name: ListGuestReadsUnderWay :many
SELECT node_host_id, COUNT(*) AS jobs FROM guest_jobs
WHERE status IN ('sent', 'started') AND op NOT IN ('snapshot_create', 'snapshot_delete') GROUP BY node_host_id;

-- A job whose node is connected but busy with others keeps waiting.
-- name: KeepGuestJobsQueued :exec
UPDATE guest_jobs SET deadline_at = LEAST(sqlc.arg('until')::timestamptz, created_at + sqlc.arg('longest_seconds')::float8 * INTERVAL '1 second')
WHERE id = ANY(sqlc.arg('ids')::text[]) AND status = 'queued' AND deadline_at < sqlc.arg('soon')::timestamptz
  AND deadline_at < created_at + sqlc.arg('longest_seconds')::float8 * INTERVAL '1 second';

-- A snapshot is only made of the guest that passed the proof.
-- name: ClaimGuestJob :one
UPDATE guest_jobs SET status = 'sent', sent_at = sqlc.arg('now')::timestamptz, deadline_at = sqlc.arg('deadline_at')::timestamptz
WHERE guest_jobs.id = sqlc.arg('id') AND guest_jobs.status = 'queued' AND guest_jobs.deadline_at > sqlc.arg('now')::timestamptz
  AND (guest_jobs.op <> 'snapshot_create' OR EXISTS (SELECT 1 FROM host_hypervisor_links l
      WHERE l.host_id = guest_jobs.host_id AND l.guest_id = guest_jobs.guest_id AND l.trust = 'verified' AND NOT l.unlinked
      AND (l.problem IS NULL OR (l.problem = 'ambiguous' AND l.verified_by = 'proof'))))
  AND (guest_jobs.op IN ('snapshot_create', 'snapshot_delete') OR (SELECT COUNT(*) FROM guest_jobs o
      WHERE o.node_host_id = guest_jobs.node_host_id AND o.op NOT IN ('snapshot_create', 'snapshot_delete') AND o.status IN ('sent', 'started')) < sqlc.arg('reads')::int)
RETURNING guest_jobs.request, guest_jobs.proof;

-- name: UnclaimGuestJob :execrows
UPDATE guest_jobs SET status = 'queued' WHERE id = $1 AND status = 'sent';

-- name: StartGuestJob :execrows
UPDATE guest_jobs SET status = 'started' WHERE id = $1 AND node_host_id = $2 AND status IN ('sent', 'started');

-- name: FinishGuestJob :execrows
UPDATE guest_jobs SET status = sqlc.arg('status'), code = sqlc.narg('code'), error = sqlc.narg('error'), result = sqlc.narg('result'),
    proof = NULL, finished_at = sqlc.arg('now')::timestamptz
WHERE id = sqlc.arg('id') AND status = sqlc.arg('from_status');

-- name: ListExpiredGuestJobs :many
SELECT id FROM guest_jobs WHERE status IN ('queued', 'sent', 'started') AND deadline_at <= sqlc.arg('now')::timestamptz ORDER BY deadline_at, id LIMIT 500;

-- name: DeleteOldGuestJobs :exec
DELETE FROM guest_jobs WHERE status IN ('succeeded', 'failed', 'timed_out') AND finished_at < sqlc.arg('before')::timestamptz;

-- name: GetOpenGuestJob :one
SELECT id FROM guest_jobs WHERE host_id = $1 AND op = $2 AND status IN ('queued', 'sent', 'started') ORDER BY created_at DESC LIMIT 1;

-- name: GetLastVerifyJob :one
SELECT * FROM guest_jobs WHERE host_id = $1 AND op = 'read_proof' AND patch_run_id IS NULL AND snapshot_id IS NULL ORDER BY created_at DESC, id DESC LIMIT 1;

-- name: SnapshotIsChanging :one
SELECT EXISTS (SELECT 1 FROM guest_jobs WHERE snapshot_id = sqlc.arg('snapshot_id')::text AND op IN ('snapshot_create', 'snapshot_delete') AND status IN ('queued', 'sent', 'started'));

-- name: SnapshotHasOpenJob :one
SELECT EXISTS (SELECT 1 FROM guest_jobs WHERE snapshot_id = sqlc.arg('snapshot_id')::text AND status IN ('queued', 'sent', 'started'));

-- name: GetSnapshotCreateJob :one
SELECT * FROM guest_jobs WHERE snapshot_id = sqlc.arg('snapshot_id')::text AND op = 'snapshot_create' ORDER BY created_at DESC, id DESC LIMIT 1;

-- name: InsertGuestSnapshot :execrows
INSERT INTO guest_snapshots (id, host_id, node_host_id, patch_run_id, run_id, host_name, node_name, external_id, kind, platform, id_label, identity, name, state, delete_after, created_at, can_freeze)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, 'creating', $14, $15, $16)
ON CONFLICT (node_host_id, external_id) WHERE state IN ('creating', 'present', 'deleting') DO NOTHING;

-- name: GetGuestSnapshot :one
SELECT * FROM guest_snapshots WHERE id = $1;

-- name: LockGuestSnapshot :one
SELECT * FROM guest_snapshots WHERE id = $1 FOR UPDATE;

-- name: MarkSnapshotPresent :execrows
UPDATE guest_snapshots SET state = 'present', ref = sqlc.arg('ref'), taken_at = sqlc.arg('taken_at')::timestamptz, frozen = COALESCE(sqlc.narg('frozen')::boolean, frozen),
    uncovered_mounts = COALESCE(sqlc.narg('uncovered_mounts')::int, uncovered_mounts),
    next_attempt_at = NULL, last_code = NULL, last_error = NULL
WHERE id = sqlc.arg('id') AND state = 'creating';

-- name: MarkSnapshotFailed :execrows
UPDATE guest_snapshots SET state = 'failed', last_code = sqlc.arg('code'), last_error = sqlc.narg('error'), next_attempt_at = NULL WHERE id = sqlc.arg('id') AND state = 'creating';

-- name: AskSnapshotAgain :execrows
UPDATE guest_snapshots SET next_attempt_at = sqlc.arg('at')::timestamptz, last_code = COALESCE(sqlc.narg('code'), last_code) WHERE id = sqlc.arg('id') AND state = 'creating';

-- name: MoveSnapshotToNode :execrows
UPDATE guest_snapshots SET node_host_id = sqlc.arg('node_host_id')::text, node_name = sqlc.arg('node_name'), attempts = 0, next_attempt_at = NULL,
    last_code = CASE state WHEN 'creating' THEN last_code END, last_error = CASE state WHEN 'creating' THEN last_error END,
    ask_at = CASE WHEN state = 'present' AND (ask_at IS NOT NULL OR stuck_code IS NOT NULL) THEN sqlc.arg('now')::timestamptz END,
    stuck_code = NULL, stuck_at = NULL, stuck_answers = 0, thawed = NULL, thaw_needed = false, thaw_confirmed = false
WHERE guest_snapshots.id = sqlc.arg('id') AND guest_snapshots.state IN ('creating', 'present')
  AND NOT EXISTS (SELECT 1 FROM guest_snapshots o WHERE o.id <> guest_snapshots.id AND o.node_host_id = sqlc.arg('node_host_id')::text
      AND o.external_id = guest_snapshots.external_id AND o.state IN ('creating', 'present', 'deleting'));

-- name: SnapshotOfGuestOnNode :one
SELECT EXISTS (SELECT 1 FROM guest_snapshots WHERE id <> sqlc.arg('id') AND node_host_id = sqlc.arg('node_host_id')::text AND external_id = sqlc.arg('external_id')
    AND state IN ('creating', 'present', 'deleting'));

-- name: SetSnapshotIdentity :exec
UPDATE guest_snapshots SET identity = sqlc.arg('identity')::jsonb, attempts = 0, next_attempt_at = CASE state WHEN 'present' THEN NULL ELSE next_attempt_at END
WHERE node_host_id = sqlc.arg('node_host_id')::text AND external_id = sqlc.arg('external_id') AND kind = sqlc.arg('kind') AND (host_id IS NULL OR host_id = sqlc.arg('host_id')::text)
  AND state IN ('creating', 'present', 'deleting') AND identity <> sqlc.arg('identity')::jsonb;

-- name: PostponeSnapshotDelete :execrows
UPDATE guest_snapshots SET attempts = attempts + 1, next_attempt_at = sqlc.arg('at')::timestamptz, ask_at = CASE WHEN ask_at IS NOT NULL THEN sqlc.arg('at')::timestamptz END, last_code = sqlc.arg('code'), last_error = sqlc.narg('error')
WHERE id = sqlc.arg('id') AND state = 'present';

-- name: MarkSnapshotMissing :execrows
UPDATE guest_snapshots SET state = 'missing', deleted_at = sqlc.arg('now')::timestamptz, next_attempt_at = NULL, last_code = NULL, last_error = NULL,
    stuck_code = NULL, stuck_at = NULL, stuck_answers = 0, ask_at = NULL
WHERE id = sqlc.arg('id') AND (state = 'present' OR (node_host_id IS NULL AND state IN ('creating', 'deleting')));

-- name: ListClusteredNodes :many
SELECT host_id, clustered FROM hypervisors WHERE host_id = ANY(sqlc.arg('host_ids')::text[]);

-- name: ListClusterNodes :many
SELECT h.host_id, h.inventory_allowed, h.reported_at, h.left_out, COALESCE(NULLIF(n.friendly_name, ''), h.node_name)::text AS node_label
FROM hypervisors own
JOIN hypervisors h ON h.cluster_key = own.cluster_key
JOIN hosts n ON n.id = h.host_id
WHERE own.host_id = $1
ORDER BY node_label, h.host_id;

-- name: ListListedGuests :many
SELECT node_host_id, kind, hardware_uuid, platform_uid, macs FROM hypervisor_guests
WHERE node_host_id = ANY(sqlc.arg('node_host_ids')::text[]) AND external_id = sqlc.arg('external_id') AND gone_at IS NULL
ORDER BY node_host_id;

-- name: DropTrustOfGoneGuest :execrows
UPDATE host_hypervisor_links l SET trust = 'linked', verified_by = NULL, verified_by_user_id = NULL, proved_guest_id = NULL, updated_at = sqlc.arg('now')::timestamptz
WHERE l.host_id = sqlc.arg('host_id')::text AND l.trust = 'verified' AND l.pinned_external_id = sqlc.arg('external_id')::text
  AND NOT EXISTS (SELECT 1 FROM hypervisor_guests g WHERE g.id = l.guest_id AND g.gone_at IS NULL);

-- Nothing is removed while the guest may be stuck: the node does not look at that when it removes a snapshot.
-- name: ClaimSnapshotDelete :execrows
UPDATE guest_snapshots SET state = 'deleting', next_attempt_at = NULL
WHERE id = $1 AND state = 'present' AND ask_at IS NULL AND stuck_code IS NULL AND NOT thaw_needed;

-- name: MarkSnapshotStuck :execrows
UPDATE guest_snapshots SET stuck_code = sqlc.arg('code'), stuck_at = sqlc.arg('at')::timestamptz, stuck_answers = sqlc.arg('answers'),
    next_attempt_at = CASE state WHEN 'creating' THEN sqlc.arg('ask_at')::timestamptz ELSE next_attempt_at END,
    ask_at = CASE state WHEN 'present' THEN sqlc.arg('ask_at')::timestamptz END
WHERE id = sqlc.arg('id') AND state IN ('creating', 'present');

-- name: SetSnapshotThaw :exec
UPDATE guest_snapshots SET thawed = sqlc.narg('thawed')::boolean, thaw_needed = sqlc.arg('needed'), thaw_confirmed = sqlc.arg('confirmed') WHERE id = sqlc.arg('id');

-- The node is asked again at once: what else it says about the guest still counts.
-- name: ConfirmSnapshotThawed :execrows
UPDATE guest_snapshots SET thaw_needed = false, thaw_confirmed = true, stuck_code = NULL, stuck_at = NULL, stuck_answers = 0,
    ask_at = CASE state WHEN 'present' THEN sqlc.arg('now')::timestamptz END,
    next_attempt_at = CASE state WHEN 'creating' THEN sqlc.arg('now')::timestamptz ELSE next_attempt_at END
WHERE id = sqlc.arg('id') AND state IN ('creating', 'present') AND stuck_code = 'guest_frozen' AND thawed IS DISTINCT FROM false;

-- name: CloseSnapshotsNobodyHolds :many
UPDATE guest_snapshots SET state = 'missing', deleted_at = sqlc.arg('now')::timestamptz, next_attempt_at = NULL, stuck_code = NULL, stuck_at = NULL, stuck_answers = 0, ask_at = NULL
WHERE host_id IS NULL AND node_host_id IS NULL AND state IN ('creating', 'present', 'deleting') RETURNING *;

-- Without the errors: a node can have 2,000 guests, and an error can take 8 KB.
-- name: ListOpenSnapshotsOnNode :many
SELECT id, host_id, node_host_id, patch_run_id, run_id, host_name, node_name, external_id, kind, platform, id_label, identity, name, ref, state, healthy, frozen, uncovered_mounts, taken_at, delete_after, deleted_at, attempts, next_attempt_at, last_code, NULL::text AS last_error, ask_at, stuck_code, stuck_at, stuck_answers, thawed, can_freeze, thaw_needed, thaw_confirmed, created_at FROM guest_snapshots WHERE node_host_id = sqlc.arg('node_host_id')::text AND state IN ('creating', 'present', 'deleting') ORDER BY host_name, id;

-- name: ClearSnapshotStuck :exec
UPDATE guest_snapshots SET stuck_code = NULL, stuck_at = NULL, stuck_answers = 0, ask_at = NULL WHERE id = $1;

-- name: AskAboutStuckSnapshotAgain :exec
UPDATE guest_snapshots SET ask_at = CASE WHEN stuck_code IS NOT NULL THEN sqlc.arg('at')::timestamptz END WHERE id = sqlc.arg('id') AND state = 'present';

-- name: ListSnapshotsToAskAbout :many
SELECT s.id, s.state FROM guest_snapshots s
WHERE s.state = 'present' AND s.ask_at <= sqlc.arg('now')::timestamptz AND s.node_host_id IS NOT NULL
  AND NOT EXISTS (SELECT 1 FROM guest_jobs j WHERE j.snapshot_id = s.id AND j.status IN ('queued', 'sent', 'started'))
ORDER BY s.ask_at, s.id LIMIT 500;

-- A guest counts as stuck from two answers.
-- name: ListStuckSnapshots :many
SELECT s.* FROM guest_snapshots s
WHERE s.stuck_answers > 1 AND s.node_host_id IS NOT NULL AND s.state IN ('creating', 'present', 'deleting')
  AND NOT EXISTS (SELECT 1 FROM host_hypervisor_links l JOIN hypervisor_guests g ON g.id = l.guest_id
      WHERE l.host_id = s.host_id AND l.trust = 'verified' AND l.proved_guest_id = l.guest_id AND (l.verified_by = 'proof' OR NOT s.thaw_needed) AND g.node_host_id <> s.node_host_id)
ORDER BY s.stuck_at, s.id LIMIT 500;

-- Only a guest that was proved or confirmed on another node is free of what this node says: a link keeps its trust when it follows.
-- name: GetStuckSnapshotOfHost :one
SELECT s.* FROM guest_snapshots s
WHERE s.host_id = $1 AND s.stuck_answers > 1 AND s.node_host_id IS NOT NULL AND s.state IN ('creating', 'present', 'deleting')
  AND NOT EXISTS (SELECT 1 FROM host_hypervisor_links l JOIN hypervisor_guests g ON g.id = l.guest_id
      WHERE l.host_id = s.host_id AND l.trust = 'verified' AND l.proved_guest_id = l.guest_id AND (l.verified_by = 'proof' OR NOT s.thaw_needed) AND g.node_host_id <> s.node_host_id)
ORDER BY s.stuck_at, s.id LIMIT 1;

-- name: MarkSnapshotDeleted :execrows
UPDATE guest_snapshots SET state = sqlc.arg('state'), deleted_at = sqlc.arg('now')::timestamptz, next_attempt_at = NULL, last_code = NULL, last_error = NULL
WHERE id = sqlc.arg('id') AND state = 'deleting';

-- name: ReturnSnapshotDelete :execrows
UPDATE guest_snapshots SET state = 'present', attempts = attempts + sqlc.arg('failures')::int, next_attempt_at = sqlc.arg('at')::timestamptz, last_code = sqlc.narg('code'), last_error = sqlc.narg('error'),
    ask_at = sqlc.narg('ask_at')::timestamptz
WHERE id = sqlc.arg('id') AND state = 'deleting';

-- name: SetSnapshotDeleteAfter :execrows
UPDATE guest_snapshots SET delete_after = LEAST(delete_after, sqlc.arg('delete_after')::timestamptz), next_attempt_at = CASE WHEN state = 'present' THEN NULL ELSE next_attempt_at END
WHERE id = sqlc.arg('id') AND state IN ('creating', 'present');

-- name: ExtendSnapshot :execrows
UPDATE guest_snapshots SET delete_after = GREATEST(delete_after, sqlc.arg('delete_after')::timestamptz), healthy = NULL WHERE id = sqlc.arg('id') AND state = 'present';

-- A snapshot that is due already, because a person deleted it, stays due.
-- name: SetSnapshotHealthy :execrows
UPDATE guest_snapshots SET healthy = sqlc.arg('healthy')::boolean,
    delete_after = CASE WHEN delete_after <= sqlc.arg('now')::timestamptz THEN delete_after ELSE GREATEST(delete_after, sqlc.narg('delete_after')::timestamptz) END
WHERE id = sqlc.arg('id') AND state IN ('creating', 'present', 'deleting') AND healthy IS DISTINCT FROM sqlc.arg('healthy')::boolean;

-- name: ReleaseUnusedRunSnapshot :execrows
UPDATE guest_snapshots SET delete_after = LEAST(delete_after, sqlc.arg('now')::timestamptz) WHERE patch_run_id = $1 AND state IN ('creating', 'present') AND delete_after > sqlc.arg('now')::timestamptz;

-- name: ListUnsettledSnapshots :many
SELECT s.id, s.state FROM guest_snapshots s
WHERE s.state = 'creating' AND (s.next_attempt_at IS NULL OR s.next_attempt_at <= sqlc.arg('now')::timestamptz)
  AND NOT EXISTS (SELECT 1 FROM guest_jobs j WHERE j.snapshot_id = s.id AND j.status IN ('queued', 'sent', 'started'))
ORDER BY s.created_at, s.id LIMIT 500;

-- name: ListSnapshotsToDelete :many
SELECT s.id, s.state FROM guest_snapshots s
WHERE s.state = 'present' AND s.delete_after <= sqlc.arg('now')::timestamptz AND (s.next_attempt_at IS NULL OR s.next_attempt_at <= sqlc.arg('now')::timestamptz)
  AND s.node_host_id IS NOT NULL AND s.ask_at IS NULL AND s.stuck_code IS NULL AND NOT s.thaw_needed
  AND NOT EXISTS (SELECT 1 FROM guest_jobs j WHERE j.snapshot_id = s.id AND j.status IN ('queued', 'sent', 'started'))
  AND NOT EXISTS (SELECT 1 FROM patch_run_steps st JOIN patch_runs pr ON pr.id = st.patch_run_id
      WHERE st.snapshot_id = s.id AND pr.status = 'running' AND pr.phase IN ('pre', 'patch'))
ORDER BY s.delete_after, s.id LIMIT 500;

-- name: ListOverdueSnapshots :many
SELECT * FROM guest_snapshots WHERE state IN ('creating', 'present', 'deleting') AND delete_after < sqlc.arg('before')::timestamptz ORDER BY delete_after, id LIMIT 500;

-- One row for each storage, from the guest that reports it fullest. The order by name keeps the same storages in the list while their fill level changes.
-- name: ListLiveSnapshotStorage :many
SELECT f.host_name, f.node_host_id, f.node_name, f.storage, f.used
FROM (
    SELECT o.*, row_number() OVER (PARTITION BY o.node_host_id ORDER BY o.storage) AS place
    FROM (
        SELECT DISTINCT ON (s.node_host_id, st->>'name') s.host_name, s.node_host_id, s.node_name, COALESCE(st->>'name', '')::text AS storage, u.used::float8 AS used
        FROM guest_snapshots s
        JOIN hypervisor_guests g ON g.node_host_id = s.node_host_id AND g.external_id = s.external_id AND g.gone_at IS NULL
        CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(g.snapshot->'storage') = 'array' THEN g.snapshot->'storage' ELSE '[]'::jsonb END) st
        CROSS JOIN LATERAL (SELECT GREATEST(CASE WHEN jsonb_typeof(st->'used_percent') = 'number' THEN (st->>'used_percent')::float8 END, CASE WHEN jsonb_typeof(st->'metadata_percent') = 'number' THEN (st->>'metadata_percent')::float8 END) AS used) u
        WHERE s.state IN ('creating', 'present', 'deleting') AND u.used >= sqlc.arg('from_percent')::float8
        ORDER BY s.node_host_id, st->>'name', u.used DESC, s.id
    ) o
) f
WHERE f.place <= sqlc.arg('per_node')::int
ORDER BY f.node_host_id, f.storage LIMIT 5000;

-- A node also lists what it holds of hosts that are no longer in PatchMon.
-- name: ListHostSnapshots :many
SELECT * FROM guest_snapshots WHERE host_id = sqlc.arg('host_id')::text OR (host_id IS NULL AND node_host_id = sqlc.arg('host_id')::text) ORDER BY created_at DESC, id DESC LIMIT 100;

-- name: GetLiveSnapshotOfGuest :one
SELECT * FROM guest_snapshots WHERE node_host_id = sqlc.arg('node_host_id')::text AND external_id = sqlc.arg('external_id') AND state IN ('creating', 'present', 'deleting');

-- name: InsertPatchRunStep :exec
INSERT INTO patch_run_steps (id, patch_run_id, ordinal, kind) VALUES ($1, $2, $3, $4) ON CONFLICT (patch_run_id, ordinal) DO NOTHING;

-- name: ListPatchRunSteps :many
SELECT * FROM patch_run_steps WHERE patch_run_id = $1 ORDER BY ordinal;

-- name: StartPatchRunStep :execrows
UPDATE patch_run_steps SET status = 'running', started_at = sqlc.arg('now')::timestamptz, deadline_at = sqlc.narg('deadline_at')::timestamptz, code = NULL, detail = NULL, params = NULL
WHERE id = sqlc.arg('id') AND status = 'pending';

-- A step that waits before it starts is pending and has a reason, which the run shows.
-- name: HoldPatchRunStep :execrows
UPDATE patch_run_steps SET status = 'pending', job_id = NULL, code = sqlc.arg('code'), detail = sqlc.arg('detail'), params = sqlc.arg('params'), deadline_at = sqlc.arg('deadline_at')::timestamptz
WHERE id = sqlc.arg('id') AND status IN ('pending', 'running') AND job_id IS NOT DISTINCT FROM sqlc.narg('from_job_id');

-- name: SetPatchRunStepJob :execrows
UPDATE patch_run_steps SET job_id = sqlc.narg('job_id'), snapshot_id = COALESCE(sqlc.narg('snapshot_id'), snapshot_id), code = sqlc.narg('code'),
    deadline_at = COALESCE(sqlc.narg('deadline_at')::timestamptz, deadline_at)
WHERE id = sqlc.arg('id') AND status = 'running' AND job_id IS NOT DISTINCT FROM sqlc.narg('from_job_id');

-- name: FinishPatchRunStep :execrows
UPDATE patch_run_steps SET status = sqlc.arg('status'), code = sqlc.narg('code'), detail = sqlc.narg('detail'), params = sqlc.narg('params'), snapshot_id = COALESCE(sqlc.narg('snapshot_id'), snapshot_id),
    started_at = COALESCE(started_at, sqlc.arg('now')::timestamptz), finished_at = sqlc.arg('now')::timestamptz
WHERE id = sqlc.arg('id') AND status IN ('pending', 'running');

-- name: SetPatchRunStepDeadline :execrows
UPDATE patch_run_steps SET deadline_at = sqlc.arg('deadline_at')::timestamptz WHERE id = sqlc.arg('id') AND deadline_at IS NULL;

-- The guest is proved again on another node: its check is under way again, and the snapshot waits for it.
-- name: RestartGuestSteps :exec
UPDATE patch_run_steps SET status = CASE kind WHEN 'guest_check' THEN 'running' ELSE 'pending' END, job_id = NULL, snapshot_id = NULL, code = NULL, detail = NULL,
    params = NULL, finished_at = NULL, deadline_at = CASE kind WHEN 'guest_check' THEN deadline_at END
WHERE patch_run_id = sqlc.arg('patch_run_id') AND kind IN ('guest_check', 'guest_snapshot') AND status IN ('pending', 'running', 'succeeded');

-- name: SkipOpenPatchRunSteps :exec
UPDATE patch_run_steps SET status = 'skipped', code = NULL, detail = NULL, params = NULL, finished_at = sqlc.arg('now')::timestamptz WHERE patch_run_id = sqlc.arg('patch_run_id') AND status IN ('pending', 'running');

-- name: ListRunsWithOpenSteps :many
SELECT DISTINCT st.patch_run_id FROM patch_run_steps st WHERE st.status IN ('pending', 'running') ORDER BY st.patch_run_id LIMIT 5000;

-- name: LockPatchRunForSteps :one
SELECT pr.id, pr.host_id, pr.status, pr.phase, pr.actions, pr.started_at, pr.completed_at, pr.updated_at, pr.dispatch_deadline, pr.reboot_policy, pr.reboot_required,
    COALESCE(pr.policy_name, '')::text AS policy_name, h.api_id, COALESCE(NULLIF(h.friendly_name, ''), h.hostname, '')::text AS host_name,
    h.awaiting_post_patch_report_run_id, h.last_full_report_at
FROM patch_runs pr JOIN hosts h ON h.id = pr.host_id
WHERE pr.id = $1 FOR UPDATE OF pr;

-- name: StartPatchRunActions :execrows
UPDATE patch_runs SET phase = 'pre' WHERE id = $1 AND status = 'running' AND actions IS NOT NULL AND phase IS NULL;

-- The conditions are the guard: no patch while a step is open, a snapshot of the host is being made, removed or unknown, or
-- the guest may be stuck after one. A node the guest has provably left does not count.
-- name: StartPatchPhase :execrows
UPDATE patch_runs SET phase = 'patch', updated_at = NOW()
WHERE patch_runs.id = $1 AND patch_runs.status = 'running' AND patch_runs.phase = 'pre'
  AND (patch_runs.dispatch_deadline IS NULL OR patch_runs.dispatch_deadline >= (clock_timestamp() AT TIME ZONE 'UTC'))
  AND NOT EXISTS (SELECT 1 FROM patch_run_steps st WHERE st.patch_run_id = patch_runs.id AND st.kind <> 'health_check'
      AND st.status NOT IN ('succeeded', 'warned', 'skipped'))
  AND NOT EXISTS (SELECT 1 FROM patch_run_steps st LEFT JOIN guest_snapshots s ON s.id = st.snapshot_id
      WHERE st.patch_run_id = patch_runs.id AND st.kind = 'guest_snapshot' AND st.status = 'succeeded' AND s.state IS DISTINCT FROM 'present')
  AND NOT EXISTS (SELECT 1 FROM guest_snapshots s
      WHERE s.host_id = patch_runs.host_id AND s.node_host_id IS NOT NULL
        AND (s.state IN ('creating', 'deleting') OR (s.state = 'present' AND (s.ask_at IS NOT NULL OR s.stuck_code IS NOT NULL)))
        AND NOT EXISTS (SELECT 1 FROM host_hypervisor_links l JOIN hypervisor_guests g ON g.id = l.guest_id
            WHERE l.host_id = s.host_id AND l.trust = 'verified' AND l.proved_guest_id = l.guest_id AND (l.verified_by = 'proof' OR NOT s.thaw_needed) AND g.node_host_id <> s.node_host_id))
  AND NOT EXISTS (SELECT 1 FROM guest_jobs j WHERE j.host_id = patch_runs.host_id AND j.op IN ('snapshot_create', 'snapshot_delete') AND j.status IN ('sent', 'started'));

-- name: UndoPatchPhase :execrows
UPDATE patch_runs SET phase = 'pre', updated_at = NOW() WHERE id = $1 AND status = 'running' AND phase = 'patch' AND started_at IS NULL;

-- name: EndPatchRunBeforePatch :execrows
UPDATE patch_runs SET status = sqlc.arg('status'), error_message = sqlc.arg('error_message')::text, completed_at = NOW(), updated_at = NOW()
WHERE id = sqlc.arg('id') AND status = 'running' AND phase = 'pre';

-- name: StartPostPhase :execrows
UPDATE patch_runs SET phase = 'post' WHERE id = $1 AND phase = 'patch' AND status <> 'running';

-- name: GetRunReboot :one
SELECT status, completed_at FROM host_reboots WHERE patch_run_id = $1 ORDER BY created_at DESC, id DESC LIMIT 1;

-- Node and guest wait for each other only over a verified link, and for a run of at most 6 hours, as in GetHoldingPatchRun: a host
-- can claim to be a guest, and can keep a run going.
-- name: GuestOfHostIsPatching :one
SELECT EXISTS (SELECT 1 FROM patch_runs pr
    JOIN host_hypervisor_links l ON l.host_id = pr.host_id AND l.trust = 'verified' AND l.proved_guest_id = l.guest_id
    JOIN hypervisor_guests g ON g.id = l.guest_id
    WHERE g.node_host_id = $1 AND pr.status = 'running' AND pr.phase IN ('pre', 'patch')
      AND NOT EXISTS (SELECT 1 FROM patch_run_steps st WHERE st.patch_run_id = pr.id AND st.started_at <= NOW() - INTERVAL '6 hours'));

-- name: HostIsPatchingOrRebooting :one
SELECT (EXISTS (SELECT 1 FROM patch_runs WHERE patch_runs.host_id = sqlc.arg('host_id') AND patch_runs.status = 'running'
        AND COALESCE(patch_runs.started_at, NOW()) > NOW() - INTERVAL '6 hours')
    OR EXISTS (SELECT 1 FROM host_reboots WHERE host_reboots.host_id = sqlc.arg('host_id') AND host_reboots.status IN ('sent', 'rebooting')))::boolean;

-- name: GetLinkedNodeID :one
SELECT g.node_host_id FROM host_hypervisor_links l JOIN hypervisor_guests g ON g.id = l.guest_id WHERE l.host_id = $1 AND l.trust = 'verified' AND l.proved_guest_id = l.guest_id;

-- name: MarkLinkVerified :execrows
UPDATE host_hypervisor_links SET trust = 'verified', verified_by = sqlc.arg('verified_by'), verified_by_user_id = sqlc.narg('verified_by_user_id'),
    verified_at = sqlc.arg('now')::timestamptz, pinned_cluster_key = sqlc.arg('pinned_cluster_key'), pinned_external_id = sqlc.arg('pinned_external_id'),
    pinned_uuid = sqlc.narg('pinned_uuid'),
    pinned_uid = CASE WHEN sqlc.narg('pinned_uid')::text IS NULL AND pinned_external_id = sqlc.arg('pinned_external_id') AND pinned_uuid IS NOT DISTINCT FROM sqlc.narg('pinned_uuid')
        THEN pinned_uid ELSE sqlc.narg('pinned_uid') END,
    problem = CASE WHEN problem = 'ambiguous' AND sqlc.arg('verified_by')::text = 'proof' THEN problem END, updated_at = sqlc.arg('now')::timestamptz,
    proved_guest_id = guest_id
WHERE host_id = sqlc.arg('host_id') AND guest_id = sqlc.arg('guest_id') AND NOT unlinked;

-- name: GuestIsProved :one
SELECT EXISTS (SELECT 1 FROM host_hypervisor_links WHERE host_id = $1 AND trust = 'verified' AND verified_by = 'proof' AND proved_guest_id = guest_id);

-- name: MarkGuestProved :exec
UPDATE host_hypervisor_links SET proved_guest_id = guest_id
WHERE host_id = sqlc.arg('host_id') AND guest_id = sqlc.arg('guest_id')::text AND trust = 'verified' AND verified_by = 'proof';

-- A failed proof ends the trust only when there is a reason to doubt the guest: it moved, or another guest matches the host.
-- name: DropTrustInDoubt :one
UPDATE host_hypervisor_links SET trust = 'linked', verified_by = NULL, verified_by_user_id = NULL,
    problem = CASE WHEN problem = 'ambiguous' THEN problem ELSE 'changed' END, updated_at = sqlc.arg('now')::timestamptz
WHERE host_id = sqlc.arg('host_id') AND guest_id = sqlc.arg('guest_id')::text AND trust = 'verified'
  AND (problem = 'ambiguous' OR (verified_by = 'proof' AND proved_guest_id <> guest_id))
RETURNING problem;

-- name: MarkLinkChanged :execrows
UPDATE host_hypervisor_links SET trust = 'linked', verified_by = NULL, verified_by_user_id = NULL, problem = 'changed', updated_at = sqlc.arg('now')::timestamptz
WHERE host_id = sqlc.arg('host_id') AND guest_id IS NOT NULL AND problem IS DISTINCT FROM 'changed';

-- name: SnapshotIsInUse :one
SELECT EXISTS (SELECT 1 FROM patch_run_steps st JOIN patch_runs pr ON pr.id = st.patch_run_id
    WHERE st.snapshot_id = sqlc.arg('snapshot_id')::text AND pr.status = 'running' AND pr.phase IN ('pre', 'patch'));

-- name: ListHostsToVerify :many
SELECT l.host_id FROM host_hypervisor_links l
JOIN hypervisor_guests g ON g.id = l.guest_id
WHERE g.node_host_id = $1 AND g.gone_at IS NULL AND g.state = 'running' AND l.trust = 'linked' AND NOT l.unlinked AND (l.problem IS NULL OR l.problem IN ('ambiguous', 'mismatch'))
ORDER BY l.host_id LIMIT 2000;

-- name: ListLiveGuestSnapshotsForHost :many
SELECT * FROM guest_snapshots WHERE host_id = $1 AND state IN ('creating', 'present', 'deleting') ORDER BY created_at DESC, id DESC;

-- name: LockUnsentRunJobs :many
SELECT * FROM guest_jobs WHERE patch_run_id = $1 AND status = 'queued' AND sent_at IS NULL ORDER BY id FOR UPDATE;

-- name: RunWaitsForSnapshot :one
SELECT EXISTS (SELECT 1 FROM patch_runs WHERE id = $1 AND status = 'running' AND phase = 'pre');

-- name: SetSkippedStepReason :execrows
UPDATE patch_run_steps SET status = 'failed', code = sqlc.arg('code'), detail = sqlc.arg('detail'), params = sqlc.arg('params')
WHERE patch_run_id = sqlc.arg('patch_run_id') AND kind = 'health_check' AND status = 'skipped';
