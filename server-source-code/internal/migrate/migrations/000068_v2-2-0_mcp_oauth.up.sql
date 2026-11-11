-- Stored separately from browser sessions and agent credentials. Tenant isolation
-- follows the existing per-context database routing.
CREATE TABLE mcp_oauth_grants (
 id TEXT PRIMARY KEY,
 user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 client_id TEXT NOT NULL,
 resource TEXT NOT NULL,
 scopes JSONB NOT NULL,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 expires_at TIMESTAMPTZ NOT NULL,
 revoked_at TIMESTAMPTZ
);
CREATE INDEX mcp_oauth_grants_user ON mcp_oauth_grants(user_id);
CREATE TABLE mcp_oauth_sessions (
 kind TEXT NOT NULL CHECK (kind IN ('code','pkce','access')),
 signature TEXT NOT NULL,
 grant_id TEXT NOT NULL REFERENCES mcp_oauth_grants(id) ON DELETE CASCADE,
 request JSONB NOT NULL,
 active BOOLEAN NOT NULL DEFAULT true,
 expires_at TIMESTAMPTZ NOT NULL,
 PRIMARY KEY(kind,signature)
);
CREATE INDEX mcp_oauth_sessions_grant ON mcp_oauth_sessions(grant_id);
CREATE TABLE mcp_oauth_consents (
 id TEXT PRIMARY KEY,
 user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 session_id TEXT NOT NULL,
 request_query TEXT NOT NULL,
 expires_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX mcp_oauth_grants_expiry ON mcp_oauth_grants(expires_at);
CREATE INDEX mcp_oauth_consents_expiry ON mcp_oauth_consents(expires_at);
