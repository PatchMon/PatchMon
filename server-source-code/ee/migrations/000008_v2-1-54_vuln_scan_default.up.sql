INSERT INTO host_policy_overrides (host_id, vuln_scanning_enabled)
SELECT vi.host_id, true
FROM vuln_inventories vi
JOIN hosts h ON h.id = vi.host_id
ON CONFLICT (host_id) DO UPDATE SET vuln_scanning_enabled = true
WHERE host_policy_overrides.vuln_scanning_enabled IS NULL;
