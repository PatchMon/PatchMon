DROP TABLE IF EXISTS mcp_oauth_activity;
DROP TABLE IF EXISTS mcp_oauth_clients;
DELETE FROM mcp_oauth_grants WHERE scopes ? 'offline_access';
ALTER TABLE mcp_oauth_grants DROP COLUMN IF EXISTS last_used_at;
ALTER TABLE mcp_oauth_sessions DROP CONSTRAINT IF EXISTS mcp_oauth_sessions_kind_check;
ALTER TABLE mcp_oauth_sessions ADD CONSTRAINT mcp_oauth_sessions_kind_check CHECK (kind IN ('code','pkce','access'));
