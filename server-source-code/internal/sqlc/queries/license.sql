-- name: GetInstallIdentity :one
SELECT install_id, first_seen_at FROM install_identity WHERE id = 1;

-- name: InsertInstallIdentityIfMissing :execrows
INSERT INTO install_identity (id, install_id, first_seen_at)
SELECT 1, gen_random_uuid(), COALESCE((SELECT MIN(created_at) FROM users), CURRENT_TIMESTAMP)
ON CONFLICT (id) DO NOTHING;

-- name: EnsureLicenseStateRow :exec
INSERT INTO license_state (id) VALUES (1) ON CONFLICT (id) DO NOTHING;

-- name: GetLicenseState :one
SELECT * FROM license_state WHERE id = 1;

-- name: GetLicenseRevision :one
SELECT revision FROM license_state WHERE id = 1;

-- name: StoreLicenseDocument :one
UPDATE license_state SET
    revision = revision + 1,
    source = sqlc.arg(source),
    token = sqlc.arg(token),
    doc_issued_at = sqlc.arg(doc_issued_at),
    high_water_at = GREATEST(COALESCE(high_water_at, sqlc.arg(doc_issued_at)), sqlc.arg(doc_issued_at)),
    licence_key_enc = sqlc.narg(licence_key_enc),
    licence_key_hint = sqlc.narg(licence_key_hint),
    activation_id = sqlc.narg(activation_id),
    activation_token_enc = sqlc.narg(activation_token_enc),
    next_refresh_at = sqlc.narg(next_refresh_at),
    last_refresh_ok_at = sqlc.narg(last_refresh_ok_at),
    last_refresh_error = NULL,
    refresh_failures = 0,
    refresh_blocked_reason = NULL,
    server_notices = sqlc.narg(server_notices),
    support_tier = sqlc.narg(support_tier),
    env_file_mtime = sqlc.narg(env_file_mtime),
    trial_request_id = NULL,
    trial_request_expires_at = NULL,
    trial_email = NULL,
    clock_high_water_at = CASE
        WHEN clock_high_water_at IS NOT NULL AND (sqlc.arg(doc_issued_at)::timestamp >= clock_high_water_at - interval '48 hours'
            OR sqlc.arg(doc_issued_at)::timestamp > COALESCE(high_water_at, '-infinity'::timestamp))
            THEN LEAST(clock_high_water_at, GREATEST(sqlc.arg(doc_issued_at)::timestamp, sqlc.arg(verified_at)::timestamp))
        ELSE clock_high_water_at
    END,
    updated_at = CURRENT_TIMESTAMP,
    updated_by_user_id = sqlc.narg(updated_by_user_id)
WHERE id = 1 AND (sqlc.narg(expected_revision)::bigint IS NULL OR revision = sqlc.narg(expected_revision)::bigint)
RETURNING revision;

-- name: StoreRefreshedDocument :execrows
UPDATE license_state SET
    revision = revision + 1,
    token = sqlc.arg(token),
    doc_issued_at = sqlc.arg(doc_issued_at),
    high_water_at = GREATEST(COALESCE(high_water_at, sqlc.arg(doc_issued_at)), sqlc.arg(doc_issued_at)),
    activation_id = COALESCE(sqlc.narg(activation_id), activation_id),
    activation_token_enc = COALESCE(sqlc.narg(activation_token_enc), activation_token_enc),
    next_refresh_at = sqlc.arg(next_refresh_at),
    last_refresh_attempt_at = CURRENT_TIMESTAMP,
    last_refresh_ok_at = CURRENT_TIMESTAMP,
    last_refresh_error = NULL,
    refresh_failures = 0,
    refresh_blocked_reason = NULL,
    server_notices = sqlc.narg(server_notices),
    support_tier = COALESCE(sqlc.narg(support_tier), support_tier),
    clock_high_water_at = CASE
        WHEN sqlc.arg(doc_issued_at)::timestamp > COALESCE(high_water_at, '-infinity'::timestamp)
            THEN LEAST(clock_high_water_at, GREATEST(sqlc.arg(doc_issued_at)::timestamp, sqlc.arg(verified_at)::timestamp))
        ELSE clock_high_water_at
    END,
    updated_at = CURRENT_TIMESTAMP
WHERE id = 1 AND revision = sqlc.arg(expected_revision);

-- name: RecordRefreshFailure :execrows
UPDATE license_state SET
    revision = revision + 1,
    last_refresh_attempt_at = CURRENT_TIMESTAMP,
    last_refresh_error = sqlc.arg(last_refresh_error),
    refresh_failures = CASE WHEN sqlc.arg(count_failure)::boolean THEN refresh_failures + 1 ELSE refresh_failures END,
    refresh_blocked_reason = sqlc.narg(refresh_blocked_reason),
    next_refresh_at = sqlc.arg(next_refresh_at),
    updated_at = CURRENT_TIMESTAMP
WHERE id = 1 AND revision = sqlc.arg(expected_revision);

-- name: ClearLicenseState :exec
UPDATE license_state SET
    revision = revision + 1,
    source = 'none',
    token = NULL,
    doc_issued_at = NULL,
    licence_key_enc = NULL,
    licence_key_hint = NULL,
    activation_id = NULL,
    activation_token_enc = NULL,
    next_refresh_at = NULL,
    last_refresh_attempt_at = NULL,
    last_refresh_ok_at = NULL,
    last_refresh_error = NULL,
    refresh_failures = 0,
    refresh_blocked_reason = NULL,
    server_notices = NULL,
    support_tier = NULL,
    env_file_mtime = NULL,
    trial_request_id = NULL,
    trial_request_expires_at = NULL,
    trial_email = NULL,
    updated_at = CURRENT_TIMESTAMP,
    updated_by_user_id = sqlc.narg(updated_by_user_id)
WHERE id = 1;

-- name: ClearLicenseStateAtRevision :execrows
UPDATE license_state SET
    revision = revision + 1,
    source = 'none',
    token = NULL,
    doc_issued_at = NULL,
    licence_key_enc = NULL,
    licence_key_hint = NULL,
    activation_id = NULL,
    activation_token_enc = NULL,
    next_refresh_at = NULL,
    last_refresh_attempt_at = NULL,
    last_refresh_ok_at = NULL,
    last_refresh_error = NULL,
    refresh_failures = 0,
    refresh_blocked_reason = NULL,
    server_notices = NULL,
    support_tier = NULL,
    env_file_mtime = NULL,
    trial_request_id = NULL,
    trial_request_expires_at = NULL,
    trial_email = NULL,
    updated_at = CURRENT_TIMESTAMP,
    updated_by_user_id = NULL
WHERE id = 1 AND revision = sqlc.arg(expected_revision);

-- name: SetPendingTrial :exec
UPDATE license_state SET
    revision = revision + 1,
    trial_request_id = sqlc.narg(trial_request_id),
    trial_request_expires_at = sqlc.narg(trial_request_expires_at),
    trial_email = sqlc.narg(trial_email),
    updated_at = CURRENT_TIMESTAMP
WHERE id = 1;

-- name: AdvanceClockHighWater :exec
UPDATE license_state
SET clock_high_water_at = LEAST(sqlc.arg(observed)::timestamp, COALESCE(clock_high_water_at, sqlc.arg(observed)::timestamp) + interval '2 hours')
WHERE id = 1 AND (clock_high_water_at IS NULL OR clock_high_water_at < sqlc.arg(observed)::timestamp);

-- name: AdvanceDocumentHighWater :exec
UPDATE license_state SET high_water_at = sqlc.arg(issued_at)
WHERE id = 1 AND (high_water_at IS NULL OR high_water_at < sqlc.arg(issued_at));

-- name: InsertLicenseDocument :exec
INSERT INTO license_documents (doc_id, licence_id, kid, token, source, issued_at, expires_at)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (doc_id) DO NOTHING;

-- name: PruneLicenseDocuments :exec
DELETE FROM license_documents
WHERE doc_id NOT IN (SELECT doc_id FROM license_documents ORDER BY received_at DESC LIMIT 20);

-- name: TouchSeatLedger :exec
INSERT INTO license_seat_ledger (machine_key, last_seen_at, last_host_id)
VALUES (sqlc.arg(machine_key), CURRENT_TIMESTAMP, sqlc.arg(last_host_id))
ON CONFLICT (machine_key) DO UPDATE SET last_seen_at = CURRENT_TIMESTAMP, last_host_id = EXCLUDED.last_host_id
WHERE license_seat_ledger.last_seen_at < CURRENT_TIMESTAMP - interval '1 hour'
   OR license_seat_ledger.last_host_id IS DISTINCT FROM EXCLUDED.last_host_id;

-- name: PruneSeatLedger :exec
DELETE FROM license_seat_ledger WHERE last_seen_at < CURRENT_TIMESTAMP - interval '35 days';

-- name: CountLicenseSeats :one
SELECT (
    (SELECT count(*) FROM hosts h
      WHERE (h.status = 'pending' AND h.created_at >= CURRENT_TIMESTAMP - interval '30 days')
         OR (h.status <> 'pending' AND h.last_update >= CURRENT_TIMESTAMP - interval '30 days')
         OR h.read_only_released_at >= CURRENT_TIMESTAMP - interval '30 days')
  + (SELECT count(*) FROM license_seat_ledger l
      WHERE l.last_seen_at >= CURRENT_TIMESTAMP - interval '30 days'
        AND NOT EXISTS (SELECT 1 FROM hosts h2
                        WHERE lower(replace(h2.machine_id, '-', '')) = l.machine_key))
)::bigint AS seats;

-- name: SeatHeldByDeletedMachine :one
SELECT EXISTS (
    SELECT 1 FROM license_seat_ledger l
    WHERE l.machine_key = sqlc.arg(machine_key)
      AND l.last_seen_at >= CURRENT_TIMESTAMP - interval '30 days'
      AND NOT EXISTS (SELECT 1 FROM hosts h
                      WHERE lower(replace(h.machine_id, '-', '')) = l.machine_key)
) AS held;

-- name: CountActiveHostsByPlatform :many
SELECT
    CASE
        WHEN h.package_manager = 'macos'
          OR lower(h.os_type) LIKE '%darwin%' OR lower(h.os_type) LIKE '%macos%' OR lower(h.os_type) LIKE '%mac os%'
          OR lower(COALESCE(h.expected_platform, '')) IN ('darwin', 'macos')
            THEN 'darwin'
        WHEN lower(h.os_type) LIKE '%windows%'
          OR lower(COALESCE(h.expected_platform, '')) = 'windows'
            THEN 'windows'
        WHEN lower(h.os_type) LIKE '%freebsd%'
          OR lower(COALESCE(h.expected_platform, '')) LIKE '%freebsd%' OR lower(COALESCE(h.expected_platform, '')) LIKE '%pfsense%'
            THEN 'freebsd'
        ELSE 'linux'
    END::text AS platform,
    count(*)::bigint AS hosts
FROM hosts h
WHERE (h.status = 'pending' AND h.created_at >= CURRENT_TIMESTAMP - interval '30 days')
   OR (h.status <> 'pending' AND h.last_update >= CURRENT_TIMESTAMP - interval '30 days')
   OR h.read_only_released_at >= CURRENT_TIMESTAMP - interval '30 days'
GROUP BY 1;

-- name: CountMacOrVulnHosts :one
SELECT count(*)::bigint FROM hosts h
WHERE h.id <> @exclude_host_id::text
  AND ((((h.status = 'pending' AND h.created_at >= CURRENT_TIMESTAMP - interval '30 days')
          OR (h.status <> 'pending' AND h.last_update >= CURRENT_TIMESTAMP - interval '30 days')
          OR h.read_only_released_at >= CURRENT_TIMESTAMP - interval '30 days')
       AND (h.package_manager = 'macos'
          OR lower(h.os_type) LIKE '%darwin%' OR lower(h.os_type) LIKE '%macos%' OR lower(h.os_type) LIKE '%mac os%'
          OR lower(COALESCE(h.expected_platform, '')) IN ('darwin', 'macos')))
   OR (NOT COALESCE(h.package_manager = 'macos'
          OR lower(h.os_type) LIKE '%darwin%' OR lower(h.os_type) LIKE '%macos%' OR lower(h.os_type) LIKE '%mac os%'
          OR lower(COALESCE(h.expected_platform, '')) IN ('darwin', 'macos'), FALSE)
       AND EXISTS (SELECT 1 FROM vuln_host_state v WHERE v.host_id = h.id)));

-- name: CountCveHosts :one
SELECT count(*)::bigint FROM hosts h
WHERE EXISTS (SELECT 1 FROM vuln_host_state v WHERE v.host_id = h.id)
  AND ((h.status = 'pending' AND h.created_at >= CURRENT_TIMESTAMP - interval '30 days')
   OR (h.status <> 'pending' AND h.last_update >= CURRENT_TIMESTAMP - interval '30 days')
   OR h.read_only_released_at >= CURRENT_TIMESTAMP - interval '30 days'
   OR NOT COALESCE(h.package_manager = 'macos'
          OR lower(h.os_type) LIKE '%darwin%' OR lower(h.os_type) LIKE '%macos%' OR lower(h.os_type) LIKE '%mac os%'
          OR lower(COALESCE(h.expected_platform, '')) IN ('darwin', 'macos'), FALSE));

-- name: CountAllHosts :one
SELECT count(*)::bigint FROM hosts;

-- name: CountActiveUsers :one
SELECT count(*)::bigint FROM users WHERE is_active = true;

-- name: LicenseSeatLock :exec
SELECT pg_advisory_xact_lock(7243150917204551);

-- name: SetHostExpectedPlatform :exec
UPDATE hosts SET expected_platform = $2 WHERE id = $1;

-- name: UpsertPoolUsage :exec
INSERT INTO license_pool_usage (limit_key, included, used, reset_at, reported_at)
VALUES ($1, $2, $3, $4, CURRENT_TIMESTAMP)
ON CONFLICT (limit_key) DO UPDATE SET
    included = EXCLUDED.included, used = EXCLUDED.used, reset_at = EXCLUDED.reset_at, reported_at = CURRENT_TIMESTAMP;

-- name: ListPoolUsage :many
SELECT limit_key, included, used, reset_at, reported_at FROM license_pool_usage;

-- name: RecordHostSeat :exec
UPDATE hosts SET
    last_update = CURRENT_TIMESTAMP,
    status = CASE WHEN status = 'pending' THEN 'active' ELSE status END,
    machine_id = COALESCE(sqlc.narg(machine_id), machine_id),
    updated_at = CURRENT_TIMESTAMP
WHERE id = sqlc.arg(id);

-- name: OverLimitCounts :one
SELECT
    (SELECT count(*) FROM hosts h
      WHERE h.read_only_at IS NULL
        AND ((h.status = 'pending' AND h.created_at >= CURRENT_TIMESTAMP - interval '30 days')
          OR (h.status <> 'pending' AND h.last_update >= CURRENT_TIMESTAMP - interval '30 days')
          OR h.read_only_released_at >= CURRENT_TIMESTAMP - interval '30 days'))::bigint AS working,
    (SELECT count(*) FROM hosts h WHERE h.read_only_at IS NOT NULL)::bigint AS read_only,
    (SELECT min(h.read_only_at) FROM hosts h WHERE h.read_only_at IS NOT NULL)::timestamp AS earliest_read_only_at;

-- name: MarkNewestHostsReadOnly :many
UPDATE hosts SET read_only_at = CURRENT_TIMESTAMP, read_only_released_at = NULL
WHERE id IN (
    SELECT h.id FROM hosts h
    WHERE h.read_only_at IS NULL
      AND ((h.status = 'pending' AND h.created_at >= CURRENT_TIMESTAMP - interval '30 days')
        OR (h.status <> 'pending' AND h.last_update >= CURRENT_TIMESTAMP - interval '30 days')
        OR h.read_only_released_at >= CURRENT_TIMESTAMP - interval '30 days')
    ORDER BY h.created_at DESC, h.id DESC
    LIMIT sqlc.arg(n)::int
)
RETURNING id, api_id;

-- name: ReleaseOldestReadOnlyHosts :many
UPDATE hosts SET read_only_at = NULL, read_only_released_at = CURRENT_TIMESTAMP
WHERE id IN (
    SELECT h.id FROM hosts h
    WHERE h.read_only_at IS NOT NULL
    ORDER BY h.created_at ASC, h.id ASC
    LIMIT sqlc.arg(n)::int
)
RETURNING id, api_id;

-- name: ReleaseAllReadOnlyHosts :many
UPDATE hosts SET read_only_at = NULL, read_only_released_at = CURRENT_TIMESTAMP
WHERE read_only_at IS NOT NULL
RETURNING id, api_id;

-- name: MarkHostReadOnly :execrows
UPDATE hosts SET read_only_at = CURRENT_TIMESTAMP, read_only_released_at = NULL
WHERE id = $1 AND read_only_at IS NULL;

-- name: ListHostsReadOnlyFor :many
SELECT id, api_id, friendly_name, hostname, created_at, read_only_at
FROM hosts
WHERE read_only_at IS NOT NULL
  AND read_only_at <= CURRENT_TIMESTAMP - make_interval(days => sqlc.arg(days)::int)
ORDER BY read_only_at, id;

-- name: DeleteHostReadOnlyFor :execrows
DELETE FROM hosts
WHERE id = sqlc.arg(id)
  AND read_only_at IS NOT NULL
  AND read_only_at <= CURRENT_TIMESTAMP - make_interval(days => sqlc.arg(days)::int);

-- name: TryLicenseProvisionLock :one
SELECT pg_try_advisory_xact_lock(hashtextextended('patchmon.license-provision', 0))::bool AS locked;

-- name: CountFleetHosts :one
SELECT
    (SELECT COUNT(*) FROM hosts h WHERE EXISTS (SELECT 1 FROM host_packages p WHERE p.host_id = h.id AND p.needs_update))::int AS outdated,
    (SELECT COUNT(*) FROM hosts h WHERE EXISTS (SELECT 1 FROM host_packages p WHERE p.host_id = h.id AND p.needs_update AND p.is_security_update))::int AS security,
    (SELECT COUNT(*) FROM (SELECT p.package_id FROM host_packages p WHERE p.needs_update AND p.is_security_update GROUP BY p.package_id) t)::int AS security_updates;
