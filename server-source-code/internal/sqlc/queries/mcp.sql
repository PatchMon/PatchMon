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
RETURNING enabled;

-- name: ListMCPOAuthClients :many
SELECT id, name, redirect_uris, enabled FROM mcp_oauth_clients ORDER BY name, id LIMIT 500;

-- name: InsertMCPOAuthClient :execrows
INSERT INTO mcp_oauth_clients (id, name, redirect_uris) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING;

-- name: SetMCPOAuthClientEnabled :execrows
UPDATE mcp_oauth_clients SET enabled = $2 WHERE id = $1;

-- name: RevokeMCPOAuthGrantsForClient :exec
UPDATE mcp_oauth_grants SET revoked_at = COALESCE(revoked_at, now()) WHERE client_id = $1;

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

-- name: RevokeMCPOAuthUserGrant :execrows
UPDATE mcp_oauth_grants SET revoked_at = now() WHERE id = $1 AND user_id = $2 AND revoked_at IS NULL;

-- name: GetMCPOAuthGrantExpiry :one
SELECT expires_at FROM mcp_oauth_grants WHERE id = $1;

-- name: SetMCPOAuthGrantAccessExpiry :exec
UPDATE mcp_oauth_grants SET expires_at = $1 WHERE id = $2 AND NOT (scopes ? 'offline_access');

-- name: TouchMCPOAuthGrant :exec
UPDATE mcp_oauth_grants SET last_used_at = now() WHERE id = $1;

-- name: DeleteExpiredMCPOAuthGrants :exec
DELETE FROM mcp_oauth_grants WHERE expires_at < now();

-- name: ListMCPOAuthUserGrants :many
SELECT id, client_id, scopes, created_at, expires_at, last_used_at FROM mcp_oauth_grants
WHERE user_id = $1 AND revoked_at IS NULL AND expires_at > now() ORDER BY created_at DESC LIMIT 100;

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

-- name: ListMCPOAuthActivity :many
SELECT user_id, client_id, tool, allowed, created_at FROM mcp_oauth_activity
WHERE created_at > now() - interval '30 days' ORDER BY id DESC LIMIT 200;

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
UPDATE mcp_patch_requests SET state = $2, result = $3, updated_at = now() WHERE id = $1 AND state = 'submitting';

-- name: ListMCPPatchRequestActivity :many
SELECT p.created_at, p.user_id, p.client_id, p.host_id, p.package_names::text AS package_names, p.state,
       COALESCE(r.status, 'not created')::text AS run_status, p.run_id
FROM mcp_patch_requests p LEFT JOIN patch_runs r ON r.id = p.run_id
ORDER BY p.created_at DESC LIMIT 200;

-- name: ListMCPHosts :many
SELECT h.id, h.friendly_name, h.hostname, h.os_type, h.os_version, h.last_update, h.status FROM hosts h
WHERE (@search::text = '' OR h.friendly_name ILIKE '%' || @search::text || '%' OR h.hostname ILIKE '%' || @search::text || '%')
  AND (@os_type::text = '' OR h.os_type = @os_type::text)
  AND (@group_id::text = '' OR EXISTS (SELECT 1 FROM host_group_memberships g WHERE g.host_id = h.id AND g.host_group_id = @group_id::text))
ORDER BY h.friendly_name, h.id LIMIT @lim OFFSET @off;

-- name: GetMCPUpdateSummary :one
SELECT count(DISTINCT hp.host_id) AS hosts, count(*) AS updates,
       count(*) FILTER (WHERE hp.is_security_update) AS security, max(hp.last_checked)::timestamp AS newest
FROM host_packages hp
WHERE hp.needs_update AND (@group_id::text = '' OR EXISTS (SELECT 1 FROM host_group_memberships g WHERE g.host_id = hp.host_id AND g.host_group_id = @group_id::text));

-- name: ListMCPHostGroups :many
SELECT g.id, g.name, count(m.host_id) AS hosts FROM host_groups g
LEFT JOIN host_group_memberships m ON m.host_group_id = g.id
GROUP BY g.id, g.name ORDER BY g.name, g.id LIMIT @lim OFFSET @off;

-- name: MCPHostExists :one
SELECT EXISTS (SELECT 1 FROM hosts WHERE id = $1);

-- name: ListMCPHostRepositories :many
SELECT r.id, r.name, r.distribution, r.repo_type, hr.is_enabled, r.is_secure, hr.last_checked
FROM host_repositories hr JOIN repositories r ON r.id = hr.repository_id
WHERE hr.host_id = @host_id ORDER BY r.name, r.id LIMIT @lim OFFSET @off;

-- name: ListMCPHostPackages :many
SELECT p.name, hp.current_version, hp.available_version, hp.needs_update, hp.is_security_update, hp.last_checked
FROM host_packages hp JOIN packages p ON p.id = hp.package_id
WHERE hp.host_id = @host_id AND (NOT @updates_only::boolean OR hp.needs_update)
ORDER BY p.name, hp.id LIMIT @lim OFFSET @off;

-- name: ListSelectedHostUpdates :many
SELECT p.name, hp.current_version, hp.available_version, hp.needs_update
FROM host_packages hp JOIN packages p ON p.id = hp.package_id
WHERE hp.host_id = @host_id AND p.name = ANY(@names::text[]) ORDER BY p.name;
