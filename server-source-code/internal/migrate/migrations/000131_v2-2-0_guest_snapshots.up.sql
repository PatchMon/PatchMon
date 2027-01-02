CREATE TABLE IF NOT EXISTS guest_jobs (
    id TEXT PRIMARY KEY,
    node_host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    op TEXT NOT NULL CHECK (op IN ('read_proof', 'check', 'snapshot_create', 'snapshot_status', 'snapshot_delete')),
    request JSONB NOT NULL,
    proof TEXT,
    patch_run_id TEXT REFERENCES patch_runs(id) ON DELETE CASCADE,
    snapshot_id TEXT,
    guest_id TEXT,
    requested_by_user_id TEXT,
    status TEXT NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'sent', 'started', 'succeeded', 'failed', 'timed_out')),
    code TEXT,
    error TEXT,
    result JSONB,
    deadline_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    sent_at TIMESTAMPTZ,
    finished_at TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS guest_jobs_open ON guest_jobs (status, deadline_at) WHERE status IN ('queued', 'sent', 'started');
CREATE INDEX IF NOT EXISTS guest_jobs_host ON guest_jobs (host_id, created_at DESC);
CREATE UNIQUE INDEX IF NOT EXISTS guest_jobs_one_change_per_node ON guest_jobs (node_host_id)
    WHERE op IN ('snapshot_create', 'snapshot_delete') AND status IN ('sent', 'started');
CREATE UNIQUE INDEX IF NOT EXISTS guest_jobs_one_proof_per_host ON guest_jobs (host_id)
    WHERE op = 'read_proof' AND status IN ('queued', 'sent', 'started');

CREATE TABLE IF NOT EXISTS guest_snapshots (
    id TEXT PRIMARY KEY,
    host_id TEXT REFERENCES hosts(id) ON DELETE SET NULL,
    node_host_id TEXT REFERENCES hosts(id) ON DELETE SET NULL,
    patch_run_id TEXT REFERENCES patch_runs(id) ON DELETE SET NULL,
    run_id TEXT NOT NULL,
    host_name TEXT NOT NULL,
    node_name TEXT NOT NULL,
    external_id TEXT NOT NULL,
    kind TEXT NOT NULL,
    platform TEXT NOT NULL,
    id_label TEXT NOT NULL,
    identity JSONB NOT NULL,
    name TEXT NOT NULL,
    ref TEXT,
    state TEXT NOT NULL CHECK (state IN ('creating', 'present', 'deleting', 'deleted', 'failed', 'missing')),
    healthy BOOLEAN,
    frozen BOOLEAN,
    uncovered_mounts INTEGER,
    taken_at TIMESTAMPTZ,
    delete_after TIMESTAMPTZ NOT NULL,
    deleted_at TIMESTAMPTZ,
    attempts INTEGER NOT NULL DEFAULT 0,
    next_attempt_at TIMESTAMPTZ,
    last_code TEXT,
    last_error TEXT,
    ask_at TIMESTAMPTZ,
    stuck_code TEXT CHECK (stuck_code IN ('guest_locked', 'guest_paused', 'guest_frozen', 'task_hanging')),
    stuck_at TIMESTAMPTZ,
    stuck_answers INTEGER NOT NULL DEFAULT 0,
    thawed BOOLEAN,
    can_freeze BOOLEAN,
    thaw_needed BOOLEAN NOT NULL DEFAULT false,
    thaw_confirmed BOOLEAN NOT NULL DEFAULT false,
    created_at TIMESTAMPTZ NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS guest_snapshots_one_per_guest ON guest_snapshots (node_host_id, external_id)
    WHERE state IN ('creating', 'present', 'deleting');
CREATE INDEX IF NOT EXISTS guest_snapshots_due ON guest_snapshots (state, next_attempt_at);
CREATE INDEX IF NOT EXISTS guest_snapshots_host ON guest_snapshots (host_id, created_at DESC);

CREATE TABLE IF NOT EXISTS patch_run_steps (
    id TEXT PRIMARY KEY,
    patch_run_id TEXT NOT NULL REFERENCES patch_runs(id) ON DELETE CASCADE,
    ordinal INTEGER NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('guest_check', 'guest_snapshot', 'health_check')),
    status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'running', 'succeeded', 'warned', 'failed', 'skipped')),
    code TEXT,
    detail TEXT,
    params JSONB,
    job_id TEXT,
    snapshot_id TEXT,
    deadline_at TIMESTAMPTZ,
    started_at TIMESTAMPTZ,
    finished_at TIMESTAMPTZ,
    UNIQUE (patch_run_id, ordinal)
);

CREATE INDEX IF NOT EXISTS patch_run_steps_open ON patch_run_steps (patch_run_id) WHERE status IN ('pending', 'running');

ALTER TABLE host_hypervisor_links ADD COLUMN IF NOT EXISTS proved_guest_id TEXT;

ALTER TABLE patch_runs ADD COLUMN IF NOT EXISTS actions JSONB;
ALTER TABLE patch_runs ADD COLUMN IF NOT EXISTS phase TEXT CHECK (phase IN ('pre', 'patch', 'post'));

INSERT INTO alert_config (id, alert_type, is_enabled, default_severity, auto_assign_enabled, notification_enabled, cleanup_resolved_only, category, created_at, updated_at)
VALUES (gen_random_uuid()::TEXT, 'guest_snapshot_overdue', true, 'warning', false, true, true, 'patching', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP),
       (gen_random_uuid()::TEXT, 'guest_storage_high', true, 'warning', false, true, true, 'patching', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP),
       (gen_random_uuid()::TEXT, 'guest_snapshot_stuck', true, 'critical', false, true, true, 'patching', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)
ON CONFLICT (alert_type) DO NOTHING;

INSERT INTO notification_routes (id, destination_id, event_types, min_severity, host_group_ids, host_ids, match_rules, enabled, created_at, updated_at)
SELECT gen_random_uuid()::TEXT, 'internal-alerts', jsonb_build_array(e.event_type), 'informational', '[]'::jsonb, '[]'::jsonb, NULL, true, NOW(), NOW()
FROM (VALUES ('guest_snapshot_overdue'), ('guest_storage_high'), ('guest_snapshot_stuck')) AS e(event_type)
WHERE EXISTS (SELECT 1 FROM notification_destinations WHERE id = 'internal-alerts')
  AND NOT EXISTS (
    SELECT 1 FROM notification_routes r
    WHERE r.destination_id = 'internal-alerts'
      AND (r.event_types @> jsonb_build_array(e.event_type) OR r.event_types @> '["*"]'::jsonb)
  );
