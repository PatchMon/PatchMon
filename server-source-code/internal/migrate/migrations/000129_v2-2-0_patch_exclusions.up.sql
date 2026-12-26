ALTER TABLE policy_upgrade_notes DROP CONSTRAINT IF EXISTS policy_upgrade_notes_kind_check;
ALTER TABLE policy_upgrade_notes ADD CONSTRAINT policy_upgrade_notes_kind_check CHECK (kind IN ('multi_group', 'legacy_integrations', 'patch_exclusion'));

-- Keep the winner's ORDER BY in step with GetAssignedPolicyForHost. A host that sets its own trigger is left as it is.
WITH excluded AS (
    SELECT x.host_id, w.policy_id, w.policy_name
    FROM (SELECT DISTINCT host_id FROM patch_policy_exclusions) x
    CROSS JOIN LATERAL (
        SELECT p.id AS policy_id, p.name AS policy_name, pa.target_type
        FROM policy_assignments pa
        JOIN policies p ON p.id = pa.policy_id
        WHERE NOT p.is_default
          AND ((pa.target_type = 'host' AND pa.target_id = x.host_id)
               OR (pa.target_type = 'group' AND EXISTS (
                    SELECT 1 FROM host_group_memberships m WHERE m.host_id = x.host_id AND m.host_group_id = pa.target_id)))
        ORDER BY (pa.target_type = 'host') DESC, p.priority, p.created_at, p.id
        LIMIT 1
    ) w
    LEFT JOIN host_policy_overrides o ON o.host_id = x.host_id
    WHERE w.target_type = 'group'
      AND EXISTS (SELECT 1 FROM patch_policy_exclusions e WHERE e.host_id = x.host_id AND e.patch_policy_id = w.policy_id)
      AND (o.settings -> 'schedule' ->> 'trigger') IS NULL
), kept AS (
    INSERT INTO host_policy_overrides AS o (host_id, settings, legacy_copy)
    SELECT host_id, '{"version": 1, "schedule": {"trigger": "manual"}}'::jsonb, true FROM excluded
    ON CONFLICT (host_id) DO UPDATE
    SET settings = o.settings || jsonb_build_object('schedule',
            CASE jsonb_typeof(o.settings -> 'schedule') WHEN 'object' THEN o.settings -> 'schedule' ELSE '{}'::jsonb END || '{"trigger": "manual"}'::jsonb),
        updated_at = CURRENT_TIMESTAMP
)
INSERT INTO policy_upgrade_notes (host_id, policy_id, policy_name, kind)
SELECT host_id, policy_id, policy_name, 'patch_exclusion' FROM excluded
ON CONFLICT (host_id, kind) DO NOTHING;
