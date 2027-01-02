-- name: ListStalledComplianceScans :many
SELECT id, host_id, profile_id, started_at, status FROM compliance_scans
WHERE (status = 'running' OR (completed_at IS NULL AND status != 'failed'))
AND started_at < $1;

-- name: UpdateStalledComplianceScans :exec
UPDATE compliance_scans
SET status = 'failed', completed_at = NOW(), error_message = $2
WHERE (status = 'running' OR (completed_at IS NULL AND status != 'failed'))
AND started_at < $1;

-- name: ListComplianceScansByHost :many
SELECT cs.id, cs.host_id, cs.profile_id, cs.started_at, cs.completed_at, cs.status,
       cs.total_rules, cs.passed, cs.failed, cs.warnings, cs.skipped, cs.not_applicable,
       cs.score, cs.error_message, cs.created_at, cs.updated_at, cs.api_credential_id, cs.api_credential_name,
       cp.name as profile_name, cp.type as profile_type
FROM compliance_scans cs
JOIN compliance_profiles cp ON cp.id = cs.profile_id
WHERE cs.host_id = $1
ORDER BY cs.completed_at DESC NULLS LAST, cs.started_at DESC, cs.id
LIMIT $2 OFFSET $3;

-- name: CountComplianceScansByHost :one
SELECT COUNT(*) FROM compliance_scans WHERE host_id = $1;

-- name: GetLatestComplianceScanByHost :one
SELECT cs.id, cs.host_id, cs.profile_id, cs.started_at, cs.completed_at, cs.status,
       cs.total_rules, cs.passed, cs.failed, cs.warnings, cs.skipped, cs.not_applicable,
       cs.score, cs.error_message, cs.raw_output, cs.created_at, cs.updated_at, cs.api_credential_id, cs.api_credential_name,
       cp.name as profile_name, cp.type as profile_type
FROM compliance_scans cs
JOIN compliance_profiles cp ON cp.id = cs.profile_id
WHERE cs.host_id = $1 AND cs.status = 'completed'
ORDER BY cs.completed_at DESC
LIMIT 1;

-- name: GetLatestCompletedScans :many
SELECT cs.id, cs.host_id, cs.profile_id, cs.completed_at, cs.passed, cs.failed,
       cs.warnings, cs.skipped, cs.not_applicable, cs.score, cs.total_rules,
       cp.name as profile_name, cp.type as profile_type
FROM (
    SELECT DISTINCT ON (host_id, profile_id)
        id, host_id, profile_id, completed_at, passed, failed, warnings,
        skipped, not_applicable, score, total_rules
    FROM compliance_scans
    WHERE status = 'completed'
    ORDER BY host_id, profile_id, completed_at DESC
) cs
JOIN compliance_profiles cp ON cp.id = cs.profile_id;

-- name: GetLatestCompletedScansByProfile :many
SELECT cs.id, cs.host_id, cs.profile_id, cs.completed_at, cs.passed, cs.failed,
       cs.warnings, cs.skipped, cs.not_applicable, cs.score, cs.total_rules,
       cp.name as profile_name, cp.type as profile_type
FROM (
    SELECT DISTINCT ON (host_id)
        id, host_id, profile_id, completed_at, passed, failed, warnings,
        skipped, not_applicable, score, total_rules
    FROM compliance_scans
    WHERE status = 'completed' AND profile_id = $1
    ORDER BY host_id, completed_at DESC
) cs
JOIN compliance_profiles cp ON cp.id = cs.profile_id;

-- name: ListComplianceScansHistory :many
SELECT cs.id, cs.host_id, cs.status, cs.started_at, cs.completed_at,
       cs.total_rules, cs.passed, cs.failed, cs.warnings, cs.skipped, cs.not_applicable,
       cs.score, cs.error_message, cs.api_credential_id, cs.api_credential_name,
       h.hostname, h.friendly_name,
       cp.name as profile_name, cp.type as profile_type
FROM compliance_scans cs
JOIN hosts h ON h.id = cs.host_id
JOIN compliance_profiles cp ON cp.id = cs.profile_id
WHERE (sqlc.narg('status')::text IS NULL OR cs.status = sqlc.narg('status'))
  AND (sqlc.narg('host_id')::text IS NULL OR cs.host_id = sqlc.narg('host_id'))
  AND (sqlc.narg('profile_type')::text IS NULL OR cp.type = sqlc.narg('profile_type'))
  AND (sqlc.narg('search')::text IS NULL OR h.friendly_name ILIKE '%' || sqlc.narg('search') || '%' OR h.hostname ILIKE '%' || sqlc.narg('search') || '%' OR cp.name ILIKE '%' || sqlc.narg('search') || '%')
ORDER BY cs.started_at DESC, cs.id
LIMIT $1 OFFSET $2;

-- name: CountComplianceScansHistory :one
SELECT COUNT(*)
FROM compliance_scans cs
JOIN hosts h ON h.id = cs.host_id
JOIN compliance_profiles cp ON cp.id = cs.profile_id
WHERE (sqlc.narg('status')::text IS NULL OR cs.status = sqlc.narg('status'))
  AND (sqlc.narg('host_id')::text IS NULL OR cs.host_id = sqlc.narg('host_id'))
  AND (sqlc.narg('profile_type')::text IS NULL OR cp.type = sqlc.narg('profile_type'))
  AND (sqlc.narg('search')::text IS NULL OR h.friendly_name ILIKE '%' || sqlc.narg('search') || '%' OR h.hostname ILIKE '%' || sqlc.narg('search') || '%' OR cp.name ILIKE '%' || sqlc.narg('search') || '%');

-- name: ListActiveComplianceScans :many
SELECT cs.id, cs.host_id, cs.profile_id, cs.started_at, cs.status, cs.api_credential_id, cs.api_credential_name,
       h.hostname, h.friendly_name, h.api_id,
       cp.name as profile_name, cp.type as profile_type
FROM compliance_scans cs
JOIN hosts h ON h.id = cs.host_id
JOIN compliance_profiles cp ON cp.id = cs.profile_id
WHERE cs.status = 'running' OR (cs.completed_at IS NULL AND cs.status != 'failed')
ORDER BY cs.started_at DESC;

-- name: ListStalledComplianceScansWithDetails :many
SELECT cs.id, cs.host_id, cs.profile_id, cs.started_at, cs.status,
       h.hostname, h.friendly_name, h.api_id,
       cp.name as profile_name, cp.type as profile_type
FROM compliance_scans cs
JOIN hosts h ON h.id = cs.host_id
JOIN compliance_profiles cp ON cp.id = cs.profile_id
WHERE (cs.status = 'running' OR (cs.completed_at IS NULL AND cs.status != 'failed'))
  AND cs.started_at < $1
ORDER BY cs.started_at ASC;

-- name: GetComplianceScanByID :one
SELECT cs.id, cs.host_id, cs.profile_id, cs.started_at, cs.completed_at, cs.status,
       cs.total_rules, cs.passed, cs.failed, cs.warnings, cs.skipped, cs.not_applicable,
       cs.score, cs.error_message, cs.raw_output, cs.created_at, cs.updated_at,
       cp.name as profile_name, cp.type as profile_type
FROM compliance_scans cs
JOIN compliance_profiles cp ON cp.id = cs.profile_id
WHERE cs.id = $1;

-- name: CreateComplianceScan :one
INSERT INTO compliance_scans (
    id, host_id, profile_id, started_at, completed_at, status,
    total_rules, passed, failed, warnings, skipped, not_applicable,
    score, error_message, raw_output, created_at, updated_at, api_credential_id, api_credential_name
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, NOW(), NOW(), $16, $17)
RETURNING id, host_id, profile_id, started_at, completed_at, status,
          total_rules, passed, failed, warnings, skipped, not_applicable,
          score, error_message, raw_output, created_at, updated_at;

-- name: ListRunningComplianceScansOfHost :many
SELECT cs.id, cs.started_at, cp.type AS profile_type, cs.api_credential_id, cs.api_credential_name
FROM compliance_scans cs JOIN compliance_profiles cp ON cp.id = cs.profile_id
WHERE cs.host_id = $1 AND cs.status = 'running'
ORDER BY cs.started_at, cs.id
FOR UPDATE OF cs;

-- name: DeleteRunningComplianceScans :exec
DELETE FROM compliance_scans WHERE id = ANY(@ids::TEXT[]) AND status = 'running';

-- name: TryLockScansOfHost :one
SELECT pg_try_advisory_xact_lock(hashtextextended('compliance_scan:' || @host_id::TEXT, 0));

-- name: HostHasRunningComplianceScan :one
SELECT EXISTS (SELECT 1 FROM compliance_scans
    WHERE host_id = @host_id AND (status = 'running' OR (completed_at IS NULL AND status != 'failed')));

-- name: FailStalledComplianceScansOfHost :execrows
UPDATE compliance_scans
SET status = 'failed', completed_at = NOW(), error_message = @error_message
WHERE host_id = @host_id AND (status = 'running' OR (completed_at IS NULL AND status != 'failed')) AND started_at < @before;

-- name: CreateRunningComplianceScan :exec
INSERT INTO compliance_scans (id, host_id, profile_id, started_at, status, updated_at, api_credential_id, api_credential_name)
VALUES ($1, $2, $3, clock_timestamp() AT TIME ZONE 'UTC', 'running', NOW(), $4, $5);

-- name: DatabaseClock :one
SELECT (clock_timestamp() AT TIME ZONE 'UTC')::TIMESTAMP;

-- name: DeleteUnsentComplianceScans :exec
DELETE FROM compliance_scans
WHERE id = ANY(@ids::TEXT[]) AND (status = 'running' OR (status = 'failed' AND error_message = @lost::TEXT));

-- name: KeepSentComplianceScans :exec
UPDATE compliance_scans SET status = 'running', started_at = (statement_timestamp() - make_interval(secs => @sent_seconds_ago::FLOAT8)) AT TIME ZONE 'UTC', completed_at = NULL, error_message = NULL
WHERE id = ANY(@ids::TEXT[]) AND (status = 'running' OR (status = 'failed' AND error_message = @lost::TEXT));

-- name: DeleteRunningComplianceScansOfHost :exec
DELETE FROM compliance_scans WHERE host_id = $1 AND status = 'running';

-- name: HostHasGivenUpComplianceScan :one
SELECT EXISTS (SELECT 1 FROM compliance_scans WHERE host_id = @host_id AND completed_at >= @since
    AND (status = 'cancelled' OR (status = 'failed' AND error_message = ANY(@messages::TEXT[]))));

-- name: ForgetCredentialOfRunningScans :exec
UPDATE compliance_scans SET api_credential_id = NULL, api_credential_name = NULL
WHERE host_id = $1 AND status = 'running' AND api_credential_id IS NOT NULL;

-- name: DeletePreviousFinishedScansByHostAndProfile :exec
DELETE FROM compliance_scans
WHERE host_id = $1 AND profile_id = $2 AND status IN ('completed', 'failed');

-- name: GetRecentComplianceScans :many
SELECT cs.id, cs.host_id, cs.profile_id, cs.started_at, cs.completed_at, cs.status,
       cs.total_rules, cs.passed, cs.failed, cs.warnings, cs.skipped, cs.not_applicable,
       cs.score, cs.error_message,
       h.hostname, h.friendly_name,
       cp.name as profile_name, cp.type as profile_type
FROM compliance_scans cs
JOIN hosts h ON h.id = cs.host_id
JOIN compliance_profiles cp ON cp.id = cs.profile_id
ORDER BY cs.completed_at DESC NULLS LAST, cs.started_at DESC, cs.id
LIMIT 10;

-- name: GetComplianceScansForTrends :many
SELECT cs.completed_at, cs.score, cp.name as profile_name, cp.type as profile_type
FROM compliance_scans cs
JOIN compliance_profiles cp ON cp.id = cs.profile_id
WHERE cs.host_id = $1 AND cs.status = 'completed' AND cs.completed_at >= $2
ORDER BY cs.completed_at ASC;

-- name: GetLatestComplianceScanByHostAndType :one
SELECT cs.id, cs.host_id, cs.profile_id, cs.started_at, cs.completed_at, cs.status,
       cs.total_rules, cs.passed, cs.failed, cs.warnings, cs.skipped, cs.not_applicable,
       cs.score, cs.error_message, cs.raw_output, cs.created_at, cs.updated_at, cs.api_credential_id, cs.api_credential_name,
       cp.name as profile_name, cp.type as profile_type
FROM compliance_scans cs
JOIN compliance_profiles cp ON cp.id = cs.profile_id
WHERE cs.host_id = $1 AND cs.status = 'completed' AND cp.type = $2
ORDER BY cs.completed_at DESC
LIMIT 1;

-- name: CancelActiveComplianceScansByHost :execrows
UPDATE compliance_scans
SET status = 'cancelled', completed_at = NOW(), error_message = $2, updated_at = NOW()
WHERE host_id = $1
  AND (status = 'running' OR (completed_at IS NULL AND status != 'failed'));

-- name: GetRemediationProfileNameByHost :one
SELECT cp.name
FROM compliance_scans cs
JOIN compliance_profiles cp ON cp.id = cs.profile_id
WHERE cs.host_id = sqlc.arg('host_id') AND cs.status = 'completed' AND cp.type = 'openscap'
ORDER BY EXISTS (
    SELECT 1 FROM compliance_results cr
    JOIN compliance_rules ru ON ru.id = cr.rule_id
    WHERE cr.scan_id = cs.id AND ru.rule_ref = sqlc.arg('rule_ref')::text
) DESC, cs.completed_at DESC
LIMIT 1;

-- name: GetLatestCompletedScansByHostAllTypes :many
SELECT DISTINCT ON (cp.type)
       cs.id, cs.host_id, cs.profile_id, cs.completed_at, cs.passed, cs.failed,
       cs.warnings, cs.skipped, cs.not_applicable, cs.score, cs.total_rules, cs.api_credential_id, cs.api_credential_name,
       cp.name as profile_name, cp.type as profile_type
FROM compliance_scans cs
JOIN compliance_profiles cp ON cp.id = cs.profile_id
WHERE cs.host_id = $1 AND cs.status = 'completed'
ORDER BY cp.type, cs.completed_at DESC;

-- name: UpsertComplianceQueuedScan :one
INSERT INTO compliance_queued_scans (host_id, profile_type, queued_at)
VALUES ($1, $2, $3)
ON CONFLICT (host_id) DO UPDATE SET profile_type = EXCLUDED.profile_type, queued_at = EXCLUDED.queued_at
RETURNING queued_at;

-- name: InsertComplianceQueuedScanIfAbsent :exec
INSERT INTO compliance_queued_scans (host_id, profile_type, queued_at)
VALUES ($1, $2, $3)
ON CONFLICT (host_id) DO NOTHING;

-- name: ListComplianceQueuedScans :many
SELECT q.host_id, q.profile_type, q.queued_at, h.hostname, h.friendly_name, h.api_id
FROM compliance_queued_scans q
JOIN hosts h ON h.id = q.host_id
ORDER BY q.queued_at DESC;

-- name: DeleteComplianceQueuedScan :exec
DELETE FROM compliance_queued_scans WHERE host_id = $1;

-- name: DeleteComplianceQueuedScanIfUnchanged :exec
DELETE FROM compliance_queued_scans WHERE host_id = $1 AND queued_at = $2;
