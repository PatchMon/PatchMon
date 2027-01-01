-- name: GetMCPOAuthClient :one
SELECT id, name, redirect_uris FROM mcp_oauth_clients WHERE id = $1 AND enabled;

-- name: GetMCPOAuthClientForShare :one
SELECT id, name, redirect_uris FROM mcp_oauth_clients WHERE id = $1 AND enabled FOR SHARE;

-- name: GetMCPOAuthClientRecord :one
SELECT id, name, redirect_uris, enabled, source, metadata_expires_at FROM mcp_oauth_clients WHERE id = $1;

-- name: UpsertMCPOAuthMetadataClient :one
INSERT INTO mcp_oauth_clients (id, name, redirect_uris, source, metadata_fetched_at, metadata_expires_at)
VALUES ($1, $2, $3, 'metadata_document', now(), $4)
ON CONFLICT (id) DO UPDATE SET name = EXCLUDED.name, redirect_uris = EXCLUDED.redirect_uris,
  metadata_fetched_at = EXCLUDED.metadata_fetched_at, metadata_expires_at = EXCLUDED.metadata_expires_at
WHERE mcp_oauth_clients.source = 'metadata_document'
RETURNING enabled, (xmax = 0)::boolean AS added;

-- name: InsertMCPOAuthSession :exec
INSERT INTO mcp_oauth_sessions (kind, signature, grant_id, request, expires_at) VALUES ($1, $2, $3, $4, $5);

-- name: GetMCPOAuthSession :one
SELECT s.request, s.active FROM mcp_oauth_sessions s JOIN mcp_oauth_grants g ON g.id = s.grant_id
WHERE s.kind = $1 AND s.signature = $2 AND s.expires_at > now() AND g.expires_at > now() AND g.revoked_at IS NULL AND g.resource = $3;

-- name: GetMCPOAuthSessionForUpdate :one
SELECT s.request, s.active FROM mcp_oauth_sessions s JOIN mcp_oauth_grants g ON g.id = s.grant_id
WHERE s.kind = $1 AND s.signature = $2 AND s.expires_at > now() AND g.expires_at > now() AND g.revoked_at IS NULL AND g.resource = $3
FOR UPDATE OF s, g;

-- name: DeleteMCPOAuthSession :exec
DELETE FROM mcp_oauth_sessions WHERE kind = $1 AND signature = $2;

-- name: InvalidateMCPOAuthCode :execrows
UPDATE mcp_oauth_sessions SET active = false WHERE kind = 'code' AND signature = $1 AND active;

-- name: DeactivateMCPOAuthRefresh :exec
UPDATE mcp_oauth_sessions SET active = false WHERE kind = 'refresh' AND signature = $1;

-- name: RotateMCPOAuthRefresh :execrows
UPDATE mcp_oauth_sessions SET active = false WHERE kind = 'refresh' AND signature = $1 AND grant_id = $2 AND active;

-- name: DeactivateMCPOAuthGrantAccess :exec
UPDATE mcp_oauth_sessions SET active = false WHERE kind = 'access' AND grant_id = $1 AND active;

-- name: GetMCPOAuthGrantOwner :one
SELECT user_id, client_id FROM mcp_oauth_grants WHERE id = $1;

-- name: InsertMCPOAuthGrant :exec
INSERT INTO mcp_oauth_grants (id, user_id, client_id, resource, scopes, expires_at) VALUES ($1, $2, $3, $4, $5, $6);

-- name: RevokeMCPOAuthGrant :exec
UPDATE mcp_oauth_grants SET revoked_at = now() WHERE id = $1;

-- name: GetMCPOAuthGrantExpiry :one
SELECT expires_at FROM mcp_oauth_grants WHERE id = $1;

-- name: SetMCPOAuthGrantAccessExpiry :exec
UPDATE mcp_oauth_grants SET expires_at = $1 WHERE id = $2 AND NOT (scopes ? 'offline_access');

-- name: TouchMCPOAuthGrant :execrows
UPDATE mcp_oauth_grants SET last_used_at = now() WHERE id = $1 AND revoked_at IS NULL AND expires_at > now();

-- name: DeleteExpiredMCPOAuthGrants :exec
DELETE FROM mcp_oauth_grants WHERE expires_at < now();

-- name: InsertMCPOAuthConsent :exec
INSERT INTO mcp_oauth_consents (id, user_id, session_id, request_query, expires_at) VALUES ($1, $2, $3, $4, $5);

-- name: ConsumeMCPOAuthConsent :one
DELETE FROM mcp_oauth_consents WHERE id = $1 AND user_id = $2 AND session_id = $3 AND expires_at > now() RETURNING request_query;

-- name: DeleteExpiredMCPOAuthConsents :exec
DELETE FROM mcp_oauth_consents WHERE expires_at < now();

-- name: InsertMCPOAuthActivity :exec
INSERT INTO mcp_oauth_activity (user_id, client_id, tool, allowed) VALUES ($1, $2, $3, $4);

-- name: DeleteOldMCPOAuthActivity :exec
DELETE FROM mcp_oauth_activity WHERE created_at < now() - interval '30 days';

-- name: DeleteOldMCPPatchRequests :exec
DELETE FROM mcp_patch_requests
WHERE updated_at < now() - interval '30 days' AND (state IN ('submitted', 'failed') OR (state = 'preview' AND expires_at < now()));

-- name: LockMCPConsentUser :one
SELECT id FROM users
WHERE id = $1 AND is_active
  AND NOT (password_change_required AND password_hash IS NOT NULL)
  AND NOT (tfa_enrolment_required AND password_hash IS NOT NULL AND oidc_sub IS NULL AND oidc_provider IS NULL)
FOR SHARE;

-- name: GetMCPSettingsForShare :one
SELECT enabled, patching_write_enabled FROM mcp_settings WHERE id = 1 FOR SHARE;

-- name: LockMCPConsentSession :one
SELECT id FROM user_sessions WHERE id = $1 AND user_id = $2 AND NOT is_revoked AND expires_at > now() FOR SHARE;

-- name: InsertMCPPatchRequest :one
INSERT INTO mcp_patch_requests (id, user_id, client_id, grant_id, host_id, package_names, snapshot, run_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING expires_at;

-- name: ClaimMCPPatchRequest :one
UPDATE mcp_patch_requests SET state = 'submitting', updated_at = now()
WHERE id = $1 AND user_id = $2 AND client_id = $3 AND grant_id = $4 AND state = 'preview' AND expires_at > now()
RETURNING host_id, run_id, package_names, snapshot;

-- name: GetMCPPatchRequestState :one
SELECT state, run_id, result, updated_at FROM mcp_patch_requests WHERE id = $1 AND user_id = $2 AND client_id = $3 AND grant_id = $4;

-- name: FinishMCPPatchRequest :exec
UPDATE mcp_patch_requests SET state = $2, result = $3, updated_at = now()
WHERE id = $1 AND (state = 'submitting'
    OR (state = 'submitted' AND result->>'resolved_from' IS NOT NULL AND ($3::jsonb)->>'resolved_from' IS NULL));

-- name: RecordMCPPatchRequestBeforeRun :execrows
UPDATE mcp_patch_requests SET result = $2 WHERE id = $1 AND state = 'submitting';

-- Keep the filters of ListMCPHosts and CountMCPHosts the same.
-- name: ListMCPHosts :many
WITH counts AS (
    SELECT hp.host_id, count(*) AS updates, count(*) FILTER (WHERE hp.is_security_update) AS security
    FROM host_packages hp
    WHERE hp.needs_update AND @sort_key::text IN ('updates', 'security_updates')
    GROUP BY hp.host_id
), page AS (
    SELECT h.id, h.friendly_name, h.hostname, h.os_type, h.os_version, h.last_update, h.status, h.api_id,
        COALESCE(h.needs_reboot, false)::boolean AS needs_reboot,
        row_number() OVER (ORDER BY
            CASE @sort_key::text WHEN 'updates' THEN COALESCE(c.updates, 0) WHEN 'security_updates' THEN COALESCE(c.security, 0) END DESC,
            CASE WHEN @sort_key::text = 'last_report' THEN h.last_update END,
            h.friendly_name, h.id) AS position
    FROM hosts h LEFT JOIN counts c ON c.host_id = h.id
    WHERE (@search::text = '' OR h.friendly_name ILIKE '%' || @search::text || '%' OR h.hostname ILIKE '%' || @search::text || '%')
      AND (@os_type::text = '' OR h.os_type = @os_type::text)
      AND (@group_id::text = '' OR EXISTS (SELECT 1 FROM host_group_memberships g WHERE g.host_id = h.id AND g.host_group_id = @group_id::text))
      AND (sqlc.narg('needs_reboot')::boolean IS NULL OR COALESCE(h.needs_reboot, false) = sqlc.narg('needs_reboot')::boolean)
      AND (sqlc.narg('connected')::boolean IS NULL OR (h.api_id = ANY(@connected_api_ids::text[])) = sqlc.narg('connected')::boolean)
      AND (@reporting_state::text = '' OR @reporting_state::text = CASE
            WHEN h.status = 'pending' THEN 'pending'
            WHEN h.last_update < @stale_before::timestamp THEN 'stale'
            WHEN h.last_update < @overdue_before::timestamp THEN 'overdue'
            ELSE 'reporting' END)
      AND (sqlc.narg('has_updates')::boolean IS NULL
        OR (sqlc.narg('has_updates')::boolean AND EXISTS (SELECT 1 FROM host_packages u WHERE u.host_id = h.id AND u.needs_update))
        OR (NOT sqlc.narg('has_updates')::boolean AND NOT EXISTS (SELECT 1 FROM host_packages u WHERE u.host_id = h.id AND u.needs_update)))
      AND (sqlc.narg('has_security_updates')::boolean IS NULL
        OR (sqlc.narg('has_security_updates')::boolean AND EXISTS (SELECT 1 FROM host_packages u WHERE u.host_id = h.id AND u.needs_update AND u.is_security_update))
        OR (NOT sqlc.narg('has_security_updates')::boolean AND NOT EXISTS (SELECT 1 FROM host_packages u WHERE u.host_id = h.id AND u.needs_update AND u.is_security_update)))
    ORDER BY position LIMIT @lim OFFSET @off
)
SELECT p.id, p.friendly_name, p.hostname, p.os_type, p.os_version, p.last_update, p.status, p.needs_reboot,
    (p.api_id = ANY(@connected_api_ids::text[]))::boolean AS is_connected,
    (@with_packages::boolean AND EXISTS (SELECT 1 FROM host_packages hp WHERE hp.host_id = p.id))::boolean AS has_package_data,
    COALESCE(n.updates, 0)::int AS updates, COALESCE(n.security, 0)::int AS security_updates
FROM page p
LEFT JOIN LATERAL (
    SELECT count(*) AS updates, count(*) FILTER (WHERE hp.is_security_update) AS security
    FROM host_packages hp WHERE @with_packages::boolean AND hp.host_id = p.id AND hp.needs_update
) n ON true
ORDER BY p.position;

-- name: CountMCPHosts :one
SELECT count(*)::int AS total,
    (count(*) FILTER (WHERE h.status = 'pending'))::int AS never_reported,
    (count(*) FILTER (WHERE h.status <> 'pending' AND h.last_update < @stale_before::timestamp))::int AS stale
FROM hosts h
WHERE (@search::text = '' OR h.friendly_name ILIKE '%' || @search::text || '%' OR h.hostname ILIKE '%' || @search::text || '%')
  AND (@os_type::text = '' OR h.os_type = @os_type::text)
  AND (@group_id::text = '' OR EXISTS (SELECT 1 FROM host_group_memberships g WHERE g.host_id = h.id AND g.host_group_id = @group_id::text))
  AND (sqlc.narg('needs_reboot')::boolean IS NULL OR COALESCE(h.needs_reboot, false) = sqlc.narg('needs_reboot')::boolean)
  AND (sqlc.narg('connected')::boolean IS NULL OR (h.api_id = ANY(@connected_api_ids::text[])) = sqlc.narg('connected')::boolean)
  AND (@reporting_state::text = '' OR @reporting_state::text = CASE
        WHEN h.status = 'pending' THEN 'pending'
        WHEN h.last_update < @stale_before::timestamp THEN 'stale'
        WHEN h.last_update < @overdue_before::timestamp THEN 'overdue'
        ELSE 'reporting' END)
  AND (sqlc.narg('has_updates')::boolean IS NULL
        OR (sqlc.narg('has_updates')::boolean AND EXISTS (SELECT 1 FROM host_packages u WHERE u.host_id = h.id AND u.needs_update))
        OR (NOT sqlc.narg('has_updates')::boolean AND NOT EXISTS (SELECT 1 FROM host_packages u WHERE u.host_id = h.id AND u.needs_update)))
  AND (sqlc.narg('has_security_updates')::boolean IS NULL
        OR (sqlc.narg('has_security_updates')::boolean AND EXISTS (SELECT 1 FROM host_packages u WHERE u.host_id = h.id AND u.needs_update AND u.is_security_update))
        OR (NOT sqlc.narg('has_security_updates')::boolean AND NOT EXISTS (SELECT 1 FROM host_packages u WHERE u.host_id = h.id AND u.needs_update AND u.is_security_update)));

-- name: ListMCPGroupsOfHosts :many
SELECT t.host_id, t.id, t.name, t.total FROM (
    SELECT m.host_id, g.id, g.name,
        row_number() OVER (PARTITION BY m.host_id ORDER BY g.name, g.id) AS position,
        (count(*) OVER (PARTITION BY m.host_id))::int AS total
    FROM host_group_memberships m JOIN host_groups g ON g.id = m.host_group_id
    WHERE m.host_id = ANY(@host_ids::text[])
) t
WHERE t.position <= @per_host::int
ORDER BY t.host_id, t.position;

-- name: GetMCPUpdateSummary :one
SELECT count(DISTINCT hp.host_id) AS hosts, count(*) AS updates,
       count(*) FILTER (WHERE hp.is_security_update) AS security, max(hp.last_checked)::timestamp AS newest
FROM host_packages hp
WHERE hp.needs_update AND (@group_id::text = '' OR EXISTS (SELECT 1 FROM host_group_memberships g WHERE g.host_id = hp.host_id AND g.host_group_id = @group_id::text));

-- name: ListMCPHostGroups :many
SELECT g.id, g.name, count(m.host_id) AS hosts FROM host_groups g
LEFT JOIN host_group_memberships m ON m.host_group_id = g.id
GROUP BY g.id, g.name ORDER BY g.name, g.id LIMIT @lim OFFSET @off;

-- name: CountMCPHostGroups :one
SELECT count(*)::int FROM host_groups;

-- name: MCPHostExists :one
SELECT EXISTS (SELECT 1 FROM hosts WHERE id = $1);

-- name: ListMCPHostRepositories :many
SELECT r.id, r.name, r.distribution, r.repo_type, hr.is_enabled, r.is_secure, hr.last_checked
FROM host_repositories hr JOIN repositories r ON r.id = hr.repository_id
WHERE hr.host_id = @host_id ORDER BY r.name, r.id LIMIT @lim OFFSET @off;

-- name: CountMCPHostRepositories :one
SELECT count(*)::int FROM host_repositories WHERE host_id = @host_id;

-- name: ListMCPHostPackages :many
SELECT p.name, hp.current_version, hp.available_version, hp.needs_update, hp.is_security_update, hp.last_checked
FROM host_packages hp JOIN packages p ON p.id = hp.package_id
WHERE hp.host_id = @host_id AND (NOT @updates_only::boolean OR hp.needs_update)
  AND (NOT @security_only::boolean OR (hp.needs_update AND hp.is_security_update))
  AND (@search::text = '' OR p.name ILIKE '%' || @search::text || '%')
ORDER BY (@updates_only::boolean AND hp.is_security_update) DESC, p.name, hp.id LIMIT @lim OFFSET @off;

-- name: CountMCPHostPackages :one
SELECT count(*)::int AS total, (count(*) FILTER (WHERE hp.needs_update AND hp.is_security_update))::int AS security
FROM host_packages hp JOIN packages p ON p.id = hp.package_id
WHERE hp.host_id = @host_id AND (NOT @updates_only::boolean OR hp.needs_update)
  AND (NOT @security_only::boolean OR (hp.needs_update AND hp.is_security_update))
  AND (@search::text = '' OR p.name ILIKE '%' || @search::text || '%');

-- name: FindMCPPackage :many
SELECT id FROM packages WHERE name = @name::text;

-- name: FindMCPPackages :many
SELECT id FROM packages WHERE name ILIKE '%' || @search::text || '%' LIMIT @lim;

-- name: ListMCPPackageHosts :many
SELECT h.id, h.friendly_name, h.hostname, h.os_type, h.os_version, h.last_update, h.status,
    p.name, hp.current_version, hp.available_version, hp.needs_update, hp.is_security_update
FROM host_packages hp JOIN hosts h ON h.id = hp.host_id JOIN packages p ON p.id = hp.package_id
WHERE hp.package_id = ANY(@package_ids::text[])
  AND (sqlc.narg('needs_update')::boolean IS NULL OR hp.needs_update = sqlc.narg('needs_update')::boolean)
  AND (NOT @security_only::boolean OR (hp.needs_update AND hp.is_security_update))
  AND (@group_id::text = '' OR EXISTS (SELECT 1 FROM host_group_memberships g WHERE g.host_id = hp.host_id AND g.host_group_id = @group_id::text))
ORDER BY h.friendly_name, h.id, p.name LIMIT @lim OFFSET @off;

-- name: CountMCPPackageHosts :one
SELECT count(*)::int AS total, count(DISTINCT hp.host_id)::int AS hosts,
    (count(DISTINCT hp.host_id) FILTER (WHERE h.last_update < @stale_before::timestamp))::int AS stale
FROM host_packages hp JOIN hosts h ON h.id = hp.host_id
WHERE hp.package_id = ANY(@package_ids::text[])
  AND (sqlc.narg('needs_update')::boolean IS NULL OR hp.needs_update = sqlc.narg('needs_update')::boolean)
  AND (NOT @security_only::boolean OR (hp.needs_update AND hp.is_security_update))
  AND (@group_id::text = '' OR EXISTS (SELECT 1 FROM host_group_memberships g WHERE g.host_id = hp.host_id AND g.host_group_id = @group_id::text));

-- name: ListSelectedHostUpdates :many
SELECT p.name, hp.current_version, hp.available_version, hp.needs_update
FROM host_packages hp JOIN packages p ON p.id = hp.package_id
WHERE hp.host_id = @host_id AND p.name = ANY(@names::text[]) ORDER BY p.name;

-- No MCP query reads patch_runs.shell_output or error_message: both can hold raw output.
-- name: ListMCPPatchRuns :many
WITH page AS (
    SELECT r.id, COALESCE(r.started_at, r.completed_at, r.created_at) AS at FROM patch_runs r
    WHERE (@host_id::text = '' OR r.host_id = @host_id::text)
      AND (@group_id::text = '' OR EXISTS (SELECT 1 FROM host_group_memberships g WHERE g.host_id = r.host_id AND g.host_group_id = @group_id::text))
      AND (COALESCE(cardinality(@statuses::text[]), 0) = 0 OR r.status = ANY(@statuses::text[]))
      AND (sqlc.narg('dry_run')::boolean IS NULL OR r.dry_run = sqlc.narg('dry_run')::boolean)
      AND (sqlc.narg('since')::timestamp IS NULL OR COALESCE(r.started_at, r.completed_at, r.created_at) >= sqlc.narg('since')::timestamp)
      AND (sqlc.narg('until')::timestamp IS NULL OR COALESCE(r.started_at, r.completed_at, r.created_at) < sqlc.narg('until')::timestamp)
    ORDER BY at DESC, r.id LIMIT @lim OFFSET @off
)
SELECT r.id, r.host_id, h.friendly_name, h.hostname, r.patch_type, r.status, r.dry_run, r.created_at, r.scheduled_at, r.started_at, r.completed_at,
    r.reboot_required, r.failure_cause, r.failure_evidence,
    COALESCE(ru.username, r.requested_by_username_snapshot, '')::text AS requested_by, COALESCE(au.username, '')::text AS approved_by,
    COALESCE(r.api_credential_name, '')::text AS api_credential, (r.dry_run AND COALESCE(r.policy_snapshot ? 'used_without_approval', false))::boolean AS used_without_approval
FROM page p
JOIN patch_runs r ON r.id = p.id
JOIN hosts h ON h.id = r.host_id
LEFT JOIN users ru ON ru.id = r.triggered_by_user_id
LEFT JOIN users au ON au.id = r.approved_by_user_id
ORDER BY p.at DESC, r.id;

-- name: CountMCPPatchRuns :one
SELECT count(*)::int FROM patch_runs r
WHERE (@host_id::text = '' OR r.host_id = @host_id::text)
  AND (@group_id::text = '' OR EXISTS (SELECT 1 FROM host_group_memberships g WHERE g.host_id = r.host_id AND g.host_group_id = @group_id::text))
  AND (COALESCE(cardinality(@statuses::text[]), 0) = 0 OR r.status = ANY(@statuses::text[]))
  AND (sqlc.narg('dry_run')::boolean IS NULL OR r.dry_run = sqlc.narg('dry_run')::boolean)
  AND (sqlc.narg('since')::timestamp IS NULL OR COALESCE(r.started_at, r.completed_at, r.created_at) >= sqlc.narg('since')::timestamp)
  AND (sqlc.narg('until')::timestamp IS NULL OR COALESCE(r.started_at, r.completed_at, r.created_at) < sqlc.narg('until')::timestamp);
