ALTER TABLE policy_fires ADD COLUMN IF NOT EXISTS batch_id TEXT REFERENCES patch_batches(id) ON DELETE SET NULL;

CREATE TABLE IF NOT EXISTS policy_fire_hosts (
    policy_id TEXT NOT NULL,
    fire_at TIMESTAMP(3) NOT NULL,
    host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    patch_run_id TEXT,
    refusal TEXT,
    claimed_at TIMESTAMP(3) NOT NULL,
    PRIMARY KEY (policy_id, fire_at, host_id),
    FOREIGN KEY (policy_id, fire_at) REFERENCES policy_fires(policy_id, fire_at) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS policy_host_triggers (
    host_id TEXT PRIMARY KEY REFERENCES hosts(id) ON DELETE CASCADE,
    policy_id TEXT NOT NULL,
    fingerprint TEXT NOT NULL,
    attempts INTEGER NOT NULL DEFAULT 1,
    attempted_at TIMESTAMP(3) NOT NULL,
    patch_run_id TEXT,
    refusal TEXT
);

CREATE TABLE IF NOT EXISTS policy_scheduler_leases (
    name TEXT PRIMARY KEY,
    holder TEXT NOT NULL,
    expires_at TIMESTAMP(3) NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS patch_runs_one_per_policy_fire
    ON patch_runs (host_id, (policy_snapshot ->> 'policy_id'), (policy_snapshot ->> 'fire_at'))
    WHERE policy_snapshot ->> 'source' = 'policy' AND policy_snapshot ->> 'fire_at' IS NOT NULL AND validation_run_id IS NULL;
