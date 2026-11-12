-- Intents are retained independently of OAuth grant revocation for attribution.
-- A claimed intent is never automatically retried: queue delivery can be ambiguous.
CREATE TABLE mcp_patch_requests (
 id TEXT PRIMARY KEY,
 user_id TEXT NOT NULL,
 client_id TEXT NOT NULL,
 grant_id TEXT NOT NULL,
 host_id TEXT NOT NULL,
 package_names JSONB NOT NULL,
 snapshot JSONB NOT NULL,
 run_id TEXT NOT NULL UNIQUE,
 state TEXT NOT NULL DEFAULT 'preview' CHECK (state IN ('preview','submitting','submitted','failed')),
 result JSONB,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 expires_at TIMESTAMPTZ NOT NULL DEFAULT now()+interval '10 minutes',
 updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX mcp_patch_requests_owner ON mcp_patch_requests(user_id,client_id,created_at);
