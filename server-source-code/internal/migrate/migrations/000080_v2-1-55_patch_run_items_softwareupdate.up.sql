ALTER TABLE patch_run_items ADD COLUMN IF NOT EXISTS version TEXT;
ALTER TABLE patch_run_items DROP CONSTRAINT IF EXISTS patch_run_items_kind_check;
ALTER TABLE patch_run_items ADD CONSTRAINT patch_run_items_kind_check CHECK (kind IN ('wua', 'winget', 'softwareupdate'));
ALTER TABLE patch_run_items DROP CONSTRAINT IF EXISTS patch_run_items_status_check;
ALTER TABLE patch_run_items ADD CONSTRAINT patch_run_items_status_check CHECK (status IN ('pending', 'would_install', 'not_applicable', 'installed',
    'installed_with_errors', 'installed_pending_reboot', 'already_installed', 'failed', 'aborted', 'skipped', 'confirmed'));
