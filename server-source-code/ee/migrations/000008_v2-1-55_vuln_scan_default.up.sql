DO $$
BEGIN
    IF to_regclass('host_policy_overrides') IS NULL THEN
        RAISE NOTICE 'policies: host_policy_overrides does not exist yet, so the CVE scanning default was not copied; run the core migrations first';
        RETURN;
    END IF;
    INSERT INTO host_policy_overrides (host_id, settings)
    SELECT vi.host_id, '{"version": 1, "integrations": {"vuln_scanning_enabled": true}}'::jsonb
    FROM vuln_inventories vi
    JOIN hosts h ON h.id = vi.host_id
    ON CONFLICT (host_id) DO UPDATE SET
        settings = jsonb_set(
            jsonb_set(host_policy_overrides.settings, '{integrations}', COALESCE(host_policy_overrides.settings -> 'integrations', '{}'::jsonb)),
            '{integrations,vuln_scanning_enabled}', 'true'::jsonb),
        updated_at = CURRENT_TIMESTAMP
    WHERE host_policy_overrides.settings -> 'integrations' -> 'vuln_scanning_enabled' IS NULL;
END $$;
