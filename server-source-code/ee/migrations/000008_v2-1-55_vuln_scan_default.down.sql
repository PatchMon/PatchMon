DO $$
BEGIN
    IF to_regclass('host_policy_overrides') IS NOT NULL THEN
        UPDATE host_policy_overrides SET settings = settings #- '{integrations,vuln_scanning_enabled}'
        WHERE settings -> 'integrations' -> 'vuln_scanning_enabled' = 'true'::jsonb
          AND host_id IN (SELECT host_id FROM vuln_inventories);
    END IF;
END $$;
