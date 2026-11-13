ALTER TABLE mcp_oauth_clients ADD COLUMN IF NOT EXISTS source TEXT NOT NULL DEFAULT 'database';
ALTER TABLE mcp_oauth_clients ADD COLUMN IF NOT EXISTS metadata_fetched_at TIMESTAMPTZ;
ALTER TABLE mcp_oauth_clients ADD COLUMN IF NOT EXISTS metadata_expires_at TIMESTAMPTZ;
ALTER TABLE mcp_oauth_clients DROP CONSTRAINT IF EXISTS mcp_oauth_clients_source_check;
ALTER TABLE mcp_oauth_clients ADD CONSTRAINT mcp_oauth_clients_source_check CHECK (source IN ('database','metadata_document'));
CREATE INDEX IF NOT EXISTS mcp_patch_requests_updated ON mcp_patch_requests(updated_at);
