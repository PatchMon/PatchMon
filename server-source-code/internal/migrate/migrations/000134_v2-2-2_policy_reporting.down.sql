-- The previous version refuses to save a document with this section.
UPDATE policies SET settings = settings - 'reporting' WHERE settings ? 'reporting';

DELETE FROM host_policy_overrides WHERE legacy_copy AND settings ? 'reporting' AND settings - 'reporting' - 'version' = '{}'::jsonb;
UPDATE host_policy_overrides SET settings = settings - 'reporting' WHERE settings ? 'reporting';
