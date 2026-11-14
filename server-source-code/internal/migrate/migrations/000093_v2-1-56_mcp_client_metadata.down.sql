DROP INDEX IF EXISTS mcp_patch_requests_updated;
DO $$ BEGIN
 IF EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name = 'mcp_oauth_clients' AND column_name = 'source') THEN
  DELETE FROM mcp_oauth_clients WHERE source = 'metadata_document';
 END IF;
END $$;
ALTER TABLE mcp_oauth_clients DROP CONSTRAINT IF EXISTS mcp_oauth_clients_source_check;
ALTER TABLE mcp_oauth_clients DROP COLUMN IF EXISTS metadata_expires_at;
ALTER TABLE mcp_oauth_clients DROP COLUMN IF EXISTS metadata_fetched_at;
ALTER TABLE mcp_oauth_clients DROP COLUMN IF EXISTS source;
