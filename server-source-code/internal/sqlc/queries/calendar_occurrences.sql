-- name: GetCalendarBuildState :one
SELECT s.built_from, s.built_through, s.max_window_minutes, s.org_timezone, s.windows_capped, s.budget_at, s.budget_tokens, s.tz_exempt_at, s.version, s.last_full_build_at,
       EXISTS (SELECT 1 FROM calendar_changes c WHERE c.scope IN ('windows', 'policy'))::BOOLEAN AS pending_windows,
       EXISTS (SELECT 1 FROM calendar_changes c WHERE c.scope = 'report')::BOOLEAN AS pending_reports,
       (SELECT MIN(c.created_at) FROM calendar_changes c)::TIMESTAMP AS oldest_pending
FROM calendar_build_state s
WHERE s.id;

-- name: CalendarSettingsTimezone :one
SELECT timezone FROM settings LIMIT 1;

-- name: ListCalendarChangeScopes :many
SELECT scope, source_id FROM calendar_changes GROUP BY scope, source_id ORDER BY scope, source_id;

-- name: DeleteCalendarChanges :exec
DELETE FROM calendar_changes;

-- name: SaveCalendarBuildState :exec
INSERT INTO calendar_build_state (id, built_from, built_through, max_window_minutes, org_timezone, windows_capped, budget_at, budget_tokens, tz_exempt_at, version, last_full_build_at, updated_at)
VALUES (true, @built_from, @built_through, @max_window_minutes, @org_timezone, @windows_capped, sqlc.narg(budget_at), @budget_tokens, sqlc.narg(tz_exempt_at), 1, @last_full_build_at, CURRENT_TIMESTAMP)
ON CONFLICT (id) DO UPDATE SET built_from = EXCLUDED.built_from, built_through = EXCLUDED.built_through,
    max_window_minutes = EXCLUDED.max_window_minutes, org_timezone = EXCLUDED.org_timezone, windows_capped = EXCLUDED.windows_capped,
    budget_at = EXCLUDED.budget_at, budget_tokens = EXCLUDED.budget_tokens, tz_exempt_at = EXCLUDED.tz_exempt_at,
    version = calendar_build_state.version + 1, last_full_build_at = EXCLUDED.last_full_build_at, updated_at = CURRENT_TIMESTAMP;

-- name: DeleteCalendarWindowOccurrences :exec
DELETE FROM calendar_occurrences
WHERE kind = 'policy_window' AND (sqlc.narg(policy_id)::TEXT IS NULL OR source_id = sqlc.narg(policy_id)::TEXT);

-- name: DeleteCalendarWindowSets :exec
DELETE FROM calendar_window_sets
WHERE sqlc.narg(policy_id)::TEXT IS NULL OR policy_id = sqlc.narg(policy_id)::TEXT;

-- name: ListCalendarWindowSetsAll :many
SELECT id, policy_id, policy_name, timezone, timing, first_host_id, host_count, host_ids, group_ids
FROM calendar_window_sets
ORDER BY id;

-- name: ListCalendarWindowSetHosts :many
SELECT set_id, host_id FROM calendar_window_set_hosts ORDER BY set_id, host_id;

-- name: DeleteCalendarWindowOccurrencesForSet :exec
DELETE FROM calendar_occurrences
WHERE kind = 'policy_window' AND starts_at = ANY(@starts::TIMESTAMP[]) AND source_id = @policy_id AND set_id = @set_id;

-- name: DeleteCalendarWindowOccurrencesForSets :exec
DELETE FROM calendar_occurrences
WHERE kind = 'policy_window' AND set_id = ANY(@set_ids::TEXT[]);

-- name: DeleteCalendarOrphanWindows :exec
DELETE FROM calendar_occurrences o
WHERE o.kind = 'policy_window' AND NOT EXISTS (SELECT 1 FROM calendar_window_sets s WHERE s.id = o.set_id);

-- name: DeleteCalendarWindowSetsByID :exec
DELETE FROM calendar_window_sets WHERE id = ANY(@set_ids::TEXT[]);

-- name: UpdateCalendarWindowSet :exec
UPDATE calendar_window_sets
SET policy_name = @policy_name, timezone = @timezone, first_host_id = @first_host_id, host_count = @host_count,
    host_ids = @host_ids::TEXT[], group_ids = @group_ids::TEXT[]
WHERE id = @id;

-- name: DeleteCalendarWindowSetHostPairs :exec
DELETE FROM calendar_window_set_hosts
WHERE host_id = ANY(@host_ids::TEXT[]) AND (set_id || chr(31) || host_id) = ANY(@pairs::TEXT[]);

-- name: PruneCalendarWindowOccurrences :exec
DELETE FROM calendar_occurrences
WHERE kind = 'policy_window' AND ((starts_at < @before_at AND active_until <= @before_at) OR starts_at >= @after_at);

-- name: DeleteCalendarReportOccurrences :exec
DELETE FROM calendar_occurrences
WHERE kind = 'scheduled_report' AND (sqlc.narg(report_id)::TEXT IS NULL OR source_id = sqlc.narg(report_id)::TEXT);

-- name: ListCalendarReportSchedules :many
SELECT id, cron_expr, timezone, enabled
FROM scheduled_reports
WHERE sqlc.narg(report_id)::TEXT IS NULL OR id = sqlc.narg(report_id)::TEXT
ORDER BY id;

-- name: CalendarWindowSetIDs :many
SELECT s.id
FROM calendar_window_sets s
WHERE EXISTS (SELECT 1 FROM policies p WHERE p.id = s.policy_id)
  AND (sqlc.narg(policy_ids)::TEXT[] IS NULL OR s.policy_id = ANY(sqlc.narg(policy_ids)::TEXT[]))
  AND NOT (s.policy_id = ANY(@hidden_policies::TEXT[]))
  AND (sqlc.narg(group_ids)::TEXT[] IS NULL OR EXISTS (
       SELECT 1 FROM calendar_window_set_hosts sh
       JOIN host_group_memberships m ON m.host_id = sh.host_id
       WHERE sh.set_id = s.id AND m.host_group_id = ANY(sqlc.narg(group_ids)::TEXT[])));

-- name: CalendarWindowRowsAsc :many
SELECT o.source_id::TEXT AS policy_id, o.set_id::TEXT AS set_id, o.starts_at, o.active_until, o.ends_at
FROM calendar_occurrences o
WHERE o.kind = 'policy_window'
  AND o.starts_at >= @low_at AND o.starts_at < @high_at AND o.active_until > @from_at
  AND (o.starts_at, o.source_id, o.set_id) > (@after_at::TIMESTAMP, @after_source::TEXT, @after_set::TEXT)
  AND (sqlc.narg(set_ids)::TEXT[] IS NULL OR o.set_id = ANY(sqlc.narg(set_ids)::TEXT[]))
ORDER BY o.starts_at, o.source_id, o.set_id
LIMIT @max_rows::INT;

-- name: CalendarWindowRowsDesc :many
SELECT o.source_id::TEXT AS policy_id, o.set_id::TEXT AS set_id, o.starts_at, o.active_until, o.ends_at
FROM calendar_occurrences o
WHERE o.kind = 'policy_window'
  AND o.starts_at >= @low_at AND o.starts_at < @high_at AND o.active_until > @from_at
  AND (o.starts_at, o.source_id, o.set_id) < (@after_at::TIMESTAMP, @after_source::TEXT, @after_set::TEXT)
  AND (sqlc.narg(set_ids)::TEXT[] IS NULL OR o.set_id = ANY(sqlc.narg(set_ids)::TEXT[]))
ORDER BY o.starts_at DESC, o.source_id DESC, o.set_id DESC
LIMIT @max_rows::INT;

-- name: CalendarWindowSets :many
SELECT s.id,
       (SELECT COUNT(*) FROM calendar_window_set_hosts sh JOIN hosts h ON h.id = sh.host_id WHERE sh.set_id = s.id)::INT AS host_count,
       ARRAY(SELECT x FROM unnest(s.host_ids) WITH ORDINALITY AS u(x, n) WHERE EXISTS (SELECT 1 FROM hosts h WHERE h.id = u.x) ORDER BY u.n)::TEXT[] AS host_ids,
       s.group_ids, s.first_host_id, s.timezone, p.name::TEXT AS policy_name
FROM calendar_window_sets s
JOIN policies p ON p.id = s.policy_id
WHERE s.id = ANY(@set_ids::TEXT[]);
-- name: CalendarWindowSetsInGroups :many
SELECT sh.set_id::TEXT AS id,
       MIN(sh.host_id)::TEXT AS first_host_id,
       COUNT(*)::INT AS host_count,
       (array_agg(sh.host_id ORDER BY sh.host_id))[1:50]::TEXT[] AS host_ids,
       COALESCE((SELECT array_agg(DISTINCT m2.host_group_id ORDER BY m2.host_group_id) FROM host_group_memberships m2
                 WHERE m2.host_id = ANY(array_agg(sh.host_id))), '{}')::TEXT[] AS group_ids
FROM calendar_window_set_hosts sh
JOIN hosts h ON h.id = sh.host_id
WHERE sh.set_id = ANY(@set_ids::TEXT[])
  AND EXISTS (SELECT 1 FROM host_group_memberships m WHERE m.host_id = sh.host_id AND m.host_group_id = ANY(@group_ids::TEXT[]))
GROUP BY sh.set_id;

-- name: CalendarReportOccurrences :many
WITH r AS (
    SELECT id, name, next_run_at, last_run_at, updated_at
    FROM scheduled_reports
    WHERE enabled AND next_run_at IS NOT NULL
), c AS (
    SELECT r.id, o.starts_at
    FROM calendar_occurrences o
    JOIN r ON r.id = o.source_id
    WHERE o.kind = 'scheduled_report' AND o.starts_at < @to_at
      AND o.starts_at >= GREATEST(@from_at::TIMESTAMP, @now_at::TIMESTAMP, r.next_run_at)
    UNION
    SELECT r.id, r.next_run_at
    FROM r
    WHERE r.next_run_at >= GREATEST(@from_at::TIMESTAMP, @now_at::TIMESTAMP) AND r.next_run_at < @to_at
), n AS (
    SELECT c.id, c.starts_at, ROW_NUMBER() OVER (PARTITION BY c.id ORDER BY c.starts_at) AS rn
    FROM c
    JOIN r ON r.id = c.id
    WHERE r.last_run_at IS NULL OR c.starts_at <> r.last_run_at
)
SELECT n.id::TEXT AS id, r.name, n.starts_at::TIMESTAMP AS starts_at, r.updated_at, n.rn::INT AS rn
FROM n
JOIN r ON r.id = n.id
WHERE n.rn <= @per_report::INT
ORDER BY n.starts_at, n.id
LIMIT @max_rows::INT;

-- name: CalendarReportCoverageShort :one
SELECT EXISTS (
    SELECT 1 FROM calendar_occurrences o
    JOIN scheduled_reports r ON r.id = o.source_id
    WHERE o.kind = 'scheduled_report' AND o.capped AND r.enabled AND o.starts_at < @to_at
)::BOOLEAN AS short;
