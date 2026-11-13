ALTER TABLE mcp_oauth_sessions DROP CONSTRAINT IF EXISTS mcp_oauth_sessions_kind_check;
ALTER TABLE mcp_oauth_sessions ADD CONSTRAINT mcp_oauth_sessions_kind_check CHECK (kind IN ('code','pkce','access','refresh'));
ALTER TABLE mcp_oauth_grants ADD COLUMN IF NOT EXISTS last_used_at TIMESTAMPTZ;
CREATE TABLE IF NOT EXISTS mcp_oauth_clients (
 id TEXT PRIMARY KEY,
 name TEXT NOT NULL,
 redirect_uris JSONB NOT NULL,
 enabled BOOLEAN NOT NULL DEFAULT true,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS mcp_oauth_activity (
 id BIGSERIAL PRIMARY KEY,
 user_id TEXT NOT NULL,
 client_id TEXT NOT NULL,
 tool TEXT NOT NULL,
 allowed BOOLEAN NOT NULL,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS mcp_oauth_activity_time ON mcp_oauth_activity(created_at);
