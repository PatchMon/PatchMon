CREATE TABLE IF NOT EXISTS mcp_settings (
 id SMALLINT PRIMARY KEY DEFAULT 1 CONSTRAINT mcp_settings_single_row CHECK (id = 1),
 enabled BOOLEAN NOT NULL DEFAULT false,
 patching_write_enabled BOOLEAN NOT NULL DEFAULT false,
 updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 updated_by TEXT
);
CREATE TABLE IF NOT EXISTS mcp_oauth_audit (
 id BIGSERIAL PRIMARY KEY,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 user_id TEXT,
 actor_id TEXT,
 client_id TEXT,
 event TEXT NOT NULL,
 detail TEXT NOT NULL DEFAULT '',
 ip TEXT
);
CREATE INDEX IF NOT EXISTS mcp_oauth_audit_time ON mcp_oauth_audit(created_at);
