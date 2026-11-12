DO $$
BEGIN
    IF to_regclass('host_policy_overrides') IS NOT NULL THEN
        UPDATE host_policy_overrides SET vuln_scanning_enabled = NULL
        WHERE vuln_scanning_enabled AND host_id IN (SELECT host_id FROM vuln_inventories);
    END IF;
END $$;
