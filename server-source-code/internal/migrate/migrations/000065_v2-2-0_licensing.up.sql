CREATE TABLE IF NOT EXISTS install_identity (
    id INTEGER PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    install_id UUID NOT NULL,
    first_seen_at TIMESTAMP(3) NOT NULL,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
);

INSERT INTO install_identity (id, install_id, first_seen_at)
SELECT 1, gen_random_uuid(), COALESCE((SELECT MIN(created_at) FROM users), CURRENT_TIMESTAMP)
ON CONFLICT (id) DO NOTHING;

CREATE OR REPLACE FUNCTION install_identity_immutable() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'install_identity is immutable';
END $$;

DROP TRIGGER IF EXISTS install_identity_no_update ON install_identity;
CREATE TRIGGER install_identity_no_update BEFORE UPDATE OR DELETE ON install_identity
    FOR EACH ROW EXECUTE FUNCTION install_identity_immutable();

DROP TRIGGER IF EXISTS install_identity_no_truncate ON install_identity;
CREATE TRIGGER install_identity_no_truncate BEFORE TRUNCATE ON install_identity
    FOR EACH STATEMENT EXECUTE FUNCTION install_identity_immutable();

CREATE TABLE IF NOT EXISTS license_state (
    id INTEGER PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    revision BIGINT NOT NULL DEFAULT 0,
    source TEXT NOT NULL DEFAULT 'none'
        CHECK (source IN ('none', 'online', 'file', 'env_file', 'provisioned')),
    token TEXT,
    doc_issued_at TIMESTAMP(3),
    high_water_at TIMESTAMP(3),
    clock_high_water_at TIMESTAMP(3),
    licence_key_enc TEXT,
    licence_key_hint TEXT,
    activation_id TEXT,
    activation_token_enc TEXT,
    next_refresh_at TIMESTAMP(3),
    last_refresh_attempt_at TIMESTAMP(3),
    last_refresh_ok_at TIMESTAMP(3),
    last_refresh_error TEXT,
    refresh_failures INTEGER NOT NULL DEFAULT 0,
    refresh_blocked_reason TEXT,
    server_notices JSONB,
    env_file_mtime TIMESTAMP(3),
    trial_request_id TEXT,
    trial_request_expires_at TIMESTAMP(3),
    trial_email TEXT,
    updated_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_by_user_id TEXT
);

INSERT INTO license_state (id) VALUES (1) ON CONFLICT (id) DO NOTHING;

CREATE TABLE IF NOT EXISTS license_documents (
    doc_id TEXT PRIMARY KEY,
    licence_id TEXT NOT NULL,
    kid TEXT NOT NULL,
    token TEXT NOT NULL,
    source TEXT NOT NULL,
    issued_at TIMESTAMP(3) NOT NULL,
    expires_at TIMESTAMP(3) NOT NULL,
    received_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_license_documents_received ON license_documents (received_at);

CREATE TABLE IF NOT EXISTS license_seat_ledger (
    machine_key TEXT PRIMARY KEY,
    first_seen_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    last_seen_at TIMESTAMP(3) NOT NULL,
    last_host_id TEXT
);

CREATE INDEX IF NOT EXISTS idx_license_seat_ledger_last_seen ON license_seat_ledger (last_seen_at);

INSERT INTO license_seat_ledger (machine_key, first_seen_at, last_seen_at, last_host_id)
SELECT DISTINCT ON (lower(replace(machine_id, '-', '')))
       lower(replace(machine_id, '-', '')), last_update, last_update, id
FROM hosts
WHERE status <> 'pending'
  AND machine_id IS NOT NULL
  AND machine_id <> ''
  AND machine_id NOT LIKE 'pending%'
ORDER BY lower(replace(machine_id, '-', '')), last_update DESC
ON CONFLICT (machine_key) DO NOTHING;

ALTER TABLE role_permissions ADD COLUMN IF NOT EXISTS can_manage_license BOOLEAN NOT NULL DEFAULT false;

UPDATE role_permissions SET can_manage_license = true WHERE role IN ('superadmin', 'admin');
