DELETE FROM patch_run_items WHERE kind = 'softwareupdate' OR status = 'confirmed';
ALTER TABLE patch_run_items DROP CONSTRAINT IF EXISTS patch_run_items_status_check;
ALTER TABLE patch_run_items ADD CONSTRAINT patch_run_items_status_check CHECK (status IN ('pending', 'would_install', 'not_applicable', 'installed',
    'installed_with_errors', 'installed_pending_reboot', 'already_installed', 'failed', 'aborted', 'skipped'));
ALTER TABLE patch_run_items DROP CONSTRAINT IF EXISTS patch_run_items_kind_check;
ALTER TABLE patch_run_items ADD CONSTRAINT patch_run_items_kind_check CHECK (kind IN ('wua', 'winget'));
ALTER TABLE patch_run_items DROP COLUMN IF EXISTS version;
