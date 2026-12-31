-- No foreign key: a deleted group must stay in the list, or a limited credential would reach every host.
ALTER TABLE auto_enrollment_tokens ADD COLUMN IF NOT EXISTS allowed_host_group_ids TEXT[] CHECK (cardinality(allowed_host_group_ids) > 0);

ALTER TABLE patch_runs ADD COLUMN IF NOT EXISTS api_credential_id TEXT;
ALTER TABLE patch_runs ADD COLUMN IF NOT EXISTS api_credential_name TEXT;
ALTER TABLE host_reboots ADD COLUMN IF NOT EXISTS api_credential_id TEXT;
ALTER TABLE host_reboots ADD COLUMN IF NOT EXISTS api_credential_name TEXT;
ALTER TABLE compliance_scans ADD COLUMN IF NOT EXISTS api_credential_id TEXT;
ALTER TABLE compliance_scans ADD COLUMN IF NOT EXISTS api_credential_name TEXT;

-- Older versions stored any name as a scope. Names that meant nothing then must not start to mean something now.
WITH kept AS (
    SELECT t.id, CASE WHEN t.scopes ? 'host' THEN jsonb_build_object('host', COALESCE((
        SELECT jsonb_agg(to_jsonb(a.action) ORDER BY a.n)
        FROM jsonb_array_elements_text(CASE WHEN jsonb_typeof(t.scopes -> 'host') = 'array' THEN t.scopes -> 'host' ELSE '[]'::jsonb END) WITH ORDINALITY a(action, n)
        WHERE regexp_replace(a.action, '^[\s\u0085\u00a0]+|[\s\u0085\u00a0]+$', '', 'g') IN ('get', 'put', 'patch', 'update', 'delete')
    ), '[]'::jsonb)) ELSE '{}'::jsonb END AS scopes
    FROM auto_enrollment_tokens t
    WHERE jsonb_typeof(t.scopes) = 'object'
      AND NOT jsonb_path_exists(t.scopes, 'strict $.* ? (@.type() != "array" && @.type() != "null")', '{}', true)
      AND NOT jsonb_path_exists(t.scopes, 'lax $.*[*] ? (@.type() != "string" && @.type() != "null")', '{}', true)
)
UPDATE auto_enrollment_tokens t SET scopes = kept.scopes FROM kept WHERE kept.id = t.id AND t.scopes IS DISTINCT FROM kept.scopes;
