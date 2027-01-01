-- The interval the agent has. Without a time it is what the old settings said, which the agent may never have been told.
ALTER TABLE hosts ADD COLUMN IF NOT EXISTS compliance_interval_sent INTEGER;
ALTER TABLE hosts ADD COLUMN IF NOT EXISTS compliance_interval_sent_at TIMESTAMPTZ;
-- Set while the agent is about to start again with a config that may not have the interval.
ALTER TABLE hosts ADD COLUMN IF NOT EXISTS compliance_interval_recheck_at TIMESTAMPTZ;
-- Set from before a message goes out until it is known to have gone.
ALTER TABLE hosts ADD COLUMN IF NOT EXISTS compliance_interval_sending_at TIMESTAMPTZ;
-- The interval that was sent a second time because the first message may have been lost. It is not sent a third time.
ALTER TABLE hosts ADD COLUMN IF NOT EXISTS compliance_interval_resent INTEGER;

CREATE TEMP TABLE policy_compliance_new ON COMMIT DROP AS
SELECT CASE s.default_compliance_mode WHEN 'disabled' THEN 'off' WHEN 'enabled' THEN 'scheduled' ELSE 'on_demand' END AS mode,
       CASE WHEN s.compliance_scan_interval BETWEEN 60 AND 10080 THEN s.compliance_scan_interval ELSE 1440 END AS minutes
FROM (SELECT 1) one LEFT JOIN (SELECT default_compliance_mode, compliance_scan_interval FROM settings LIMIT 1) s ON true;

UPDATE hosts SET compliance_interval_sent = n.minutes FROM policy_compliance_new n
WHERE hosts.compliance_enabled AND NOT hosts.compliance_on_demand_only AND hosts.compliance_interval_sent IS NULL;

-- A host no override or policy gives a mode keeps the one it has, unless Default gives the same. Keep the ORDER BY in step with GetAssignedPolicyForHost.
WITH kept AS (
    SELECT h.id, CASE WHEN NOT COALESCE(pc.compliance_enabled, h.compliance_enabled) THEN 'off'
                      WHEN COALESCE(pc.compliance_on_demand_only, h.compliance_on_demand_only) THEN 'on_demand' ELSE 'scheduled' END AS mode
    FROM hosts h
    LEFT JOIN host_pending_config pc ON pc.host_id = h.id
    LEFT JOIN host_policy_overrides o ON o.host_id = h.id
    LEFT JOIN LATERAL (
        SELECT p.settings
        FROM policy_assignments pa
        JOIN policies p ON p.id = pa.policy_id
        WHERE NOT p.is_default
          AND ((pa.target_type = 'host' AND pa.target_id = h.id)
               OR (pa.target_type = 'group' AND EXISTS (
                    SELECT 1 FROM host_group_memberships m WHERE m.host_id = h.id AND m.host_group_id = pa.target_id)))
        ORDER BY (pa.target_type = 'host') DESC, p.priority, p.created_at, p.id
        LIMIT 1
    ) w ON true
    WHERE o.settings -> 'integrations' ->> 'compliance_mode' IS NULL AND w.settings -> 'integrations' ->> 'compliance_mode' IS NULL
      AND EXISTS (SELECT 1 FROM policies d WHERE d.is_default AND d.settings -> 'integrations' ->> 'compliance_mode' IS NULL)
)
INSERT INTO host_policy_overrides AS o (host_id, settings, legacy_copy)
SELECT k.id, jsonb_build_object('version', 1, 'integrations', jsonb_build_object('compliance_mode', k.mode)), true
FROM kept k, policy_compliance_new n WHERE k.mode <> n.mode
ON CONFLICT (host_id) DO UPDATE SET settings = o.settings || jsonb_build_object('integrations',
    CASE jsonb_typeof(o.settings -> 'integrations') WHEN 'object' THEN o.settings -> 'integrations' ELSE '{}'::jsonb END || (EXCLUDED.settings -> 'integrations'));

UPDATE policies p SET settings = p.settings || jsonb_build_object('integrations',
    jsonb_build_object('compliance_mode', n.mode, 'compliance_scan_interval_minutes', n.minutes)
    || jsonb_strip_nulls(CASE jsonb_typeof(p.settings -> 'integrations') WHEN 'object' THEN p.settings -> 'integrations' ELSE '{}'::jsonb END))
FROM policy_compliance_new n WHERE p.is_default;

UPDATE settings s SET
    default_compliance_mode = CASE p.settings -> 'integrations' ->> 'compliance_mode' WHEN 'off' THEN 'disabled' WHEN 'scheduled' THEN 'enabled' ELSE 'on-demand' END,
    compliance_scan_interval = COALESCE((p.settings -> 'integrations' ->> 'compliance_scan_interval_minutes')::INTEGER, 1440)
FROM policies p WHERE p.is_default;
