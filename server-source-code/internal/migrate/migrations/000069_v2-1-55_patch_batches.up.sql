CREATE TABLE IF NOT EXISTS patch_batches (
    id TEXT PRIMARY KEY,
    created_by_user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
    max_concurrent INTEGER NOT NULL CHECK (max_concurrent BETWEEN 1 AND 50),
    stagger_seconds INTEGER NOT NULL DEFAULT 0 CHECK (stagger_seconds BETWEEN 0 AND 3600),
    reserved_slots INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
);

ALTER TABLE patch_runs ADD COLUMN IF NOT EXISTS batch_id TEXT REFERENCES patch_batches(id) ON DELETE SET NULL;

CREATE INDEX IF NOT EXISTS patch_runs_batch_status
    ON patch_runs (batch_id, status) WHERE batch_id IS NOT NULL;
