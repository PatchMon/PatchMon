-- name: GetMCPSettings :one
SELECT enabled, patching_write_enabled FROM mcp_settings WHERE id = 1;

-- name: UpsertMCPSettings :one
INSERT INTO mcp_settings (id, enabled, patching_write_enabled, updated_at, updated_by) VALUES (1, $1, $2, now(), $3)
ON CONFLICT (id) DO UPDATE SET enabled = EXCLUDED.enabled, patching_write_enabled = EXCLUDED.patching_write_enabled, updated_at = now(), updated_by = EXCLUDED.updated_by
RETURNING enabled, patching_write_enabled;

-- name: InsertMCPOAuthAudit :exec
INSERT INTO mcp_oauth_audit (user_id, actor_id, client_id, event, detail, ip) VALUES ($1, $2, $3, $4, $5, $6);

-- name: ListMCPOAuthAudit :many
SELECT a.created_at, a.user_id, COALESCE(u.username, '')::text AS username, a.client_id, a.event, a.detail
FROM mcp_oauth_audit a LEFT JOIN users u ON u.id = a.user_id
ORDER BY a.id DESC LIMIT 200;

-- name: ListMCPOAuthActivityNamed :many
SELECT a.created_at, a.user_id, COALESCE(u.username, '')::text AS username, a.client_id, a.tool, a.allowed
FROM mcp_oauth_activity a LEFT JOIN users u ON u.id = a.user_id
WHERE a.created_at > now() - interval '30 days' ORDER BY a.id DESC LIMIT 200;

-- name: ListMCPPatchRequestsNamed :many
SELECT p.created_at, p.user_id, COALESCE(u.username, '')::text AS username, p.client_id, p.host_id,
       COALESCE(NULLIF(h.friendly_name, ''), h.hostname, '')::text AS host_name, p.package_names, p.state,
       COALESCE(r.status, 'not created')::text AS run_status, p.run_id
FROM mcp_patch_requests p
LEFT JOIN users u ON u.id = p.user_id
LEFT JOIN hosts h ON h.id = p.host_id
LEFT JOIN patch_runs r ON r.id = p.run_id
ORDER BY p.created_at DESC LIMIT 200;

-- name: ListMCPAdminClients :many
SELECT id, name, redirect_uris, enabled, source, created_at FROM mcp_oauth_clients ORDER BY name, id LIMIT 500;

-- name: GetMCPAdminClient :one
SELECT id, name, redirect_uris, enabled, source, created_at FROM mcp_oauth_clients WHERE id = $1;

-- name: SetMCPAdminClientEnabled :execrows
UPDATE mcp_oauth_clients SET enabled = $2 WHERE id = $1;

-- name: RevokeMCPOAuthClientGrants :execrows
UPDATE mcp_oauth_grants SET revoked_at = now() WHERE client_id = $1 AND revoked_at IS NULL;

-- name: RevokeMCPOAuthGrantsForUser :execrows
UPDATE mcp_oauth_grants SET revoked_at = now() WHERE user_id = $1 AND revoked_at IS NULL;

-- name: RevokeMCPOAuthGrantForUser :execrows
UPDATE mcp_oauth_grants SET revoked_at = now() WHERE id = $1 AND user_id = $2 AND revoked_at IS NULL;

-- name: ListMCPUserConnections :many
SELECT id, client_id, scopes, created_at, expires_at, last_used_at FROM mcp_oauth_grants
WHERE user_id = $1 AND revoked_at IS NULL AND expires_at > now() ORDER BY created_at DESC LIMIT 100;

-- name: InsertMCPAdminClient :execrows
INSERT INTO mcp_oauth_clients (id, name, redirect_uris) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING;

-- name: LockMCPOAuthAuditKey :exec
SELECT pg_advisory_xact_lock(hashtextextended(@key::text, 0));

-- name: CountRecentMCPOAuthAudit :one
SELECT count(*) AS total, count(*) FILTER (WHERE client_id = @client_id::text) AS for_client
FROM mcp_oauth_audit WHERE event = @event AND created_at > now() - interval '1 day';
