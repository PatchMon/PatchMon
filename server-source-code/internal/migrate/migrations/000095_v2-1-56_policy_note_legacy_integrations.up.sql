ALTER TABLE policy_upgrade_notes DROP CONSTRAINT IF EXISTS policy_upgrade_notes_kind_check;
ALTER TABLE policy_upgrade_notes ADD CONSTRAINT policy_upgrade_notes_kind_check CHECK (kind IN ('multi_group', 'legacy_integrations'));

INSERT INTO policy_upgrade_notes (host_id, policy_name, kind)
SELECT o.host_id, '', 'legacy_integrations'
FROM host_policy_overrides o
WHERE o.legacy_copy AND o.settings -> 'integrations' <> '{}'::jsonb
ON CONFLICT (host_id, kind) DO NOTHING;
