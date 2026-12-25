DELETE FROM notification_routes WHERE destination_id = 'internal-alerts' AND event_types IN ('["guest_snapshot_overdue"]'::jsonb, '["guest_storage_high"]'::jsonb, '["guest_snapshot_stuck"]'::jsonb);
DELETE FROM alert_config WHERE alert_type IN ('guest_snapshot_overdue', 'guest_storage_high', 'guest_snapshot_stuck');
ALTER TABLE patch_runs DROP COLUMN IF EXISTS phase;
ALTER TABLE patch_runs DROP COLUMN IF EXISTS actions;
ALTER TABLE host_hypervisor_links DROP COLUMN IF EXISTS proved_guest_id;
DROP TABLE IF EXISTS patch_run_steps;
DROP TABLE IF EXISTS guest_snapshots;
DROP TABLE IF EXISTS guest_jobs;
