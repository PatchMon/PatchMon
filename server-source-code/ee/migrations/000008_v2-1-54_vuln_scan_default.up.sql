DO $$
BEGIN
    IF to_regclass('host_policy_overrides') IS NULL THEN
        RAISE NOTICE 'policies: host_policy_overrides does not exist yet, so the CVE scanning default was not copied; run the core migrations first';
        RETURN;
    END IF;
    INSERT INTO host_policy_overrides (host_id, vuln_scanning_enabled)
    SELECT vi.host_id, true
    FROM vuln_inventories vi
    JOIN hosts h ON h.id = vi.host_id
    ON CONFLICT (host_id) DO UPDATE SET vuln_scanning_enabled = true
    WHERE host_policy_overrides.vuln_scanning_enabled IS NULL;
END $$;
