ALTER TABLE msp_fleet_clients ADD COLUMN IF NOT EXISTS provide_licence BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE msp_fleet_codes ADD COLUMN IF NOT EXISTS licence_included BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE msp_fleet_members ADD COLUMN IF NOT EXISTS licence_included BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE msp_fleet_members ADD COLUMN IF NOT EXISTS licence_secret_hash TEXT;
ALTER TABLE msp_fleet_homes ADD COLUMN IF NOT EXISTS cluster_id TEXT;
ALTER TABLE msp_fleet_homes ADD COLUMN IF NOT EXISTS new_cluster_id TEXT;
ALTER TABLE msp_fleet_homes ADD COLUMN IF NOT EXISTS new_cluster_since TIMESTAMP(3);
ALTER TABLE msp_fleet_homes ADD COLUMN IF NOT EXISTS home_told BOOLEAN NOT NULL DEFAULT true;
ALTER TABLE msp_fleet_homes ADD COLUMN IF NOT EXISTS share_clients BOOLEAN NOT NULL DEFAULT false;

-- No foreign key: a licence must still be ended after its member and client are gone.
CREATE TABLE IF NOT EXISTS msp_fleet_licences (
    membership_id TEXT PRIMARY KEY,
    client_id TEXT NOT NULL,
    install_id TEXT NOT NULL,
    secret_hash TEXT NOT NULL,
    want TEXT NOT NULL DEFAULT 'licence' CHECK (want IN ('licence', 'end')),
    end_reason TEXT CHECK (end_reason IN ('removed', 'left', 'own_licence', 'replaced')),
    state TEXT NOT NULL DEFAULT 'queued' CHECK (state IN ('queued', 'waiting', 'issued', 'ended')),
    reason TEXT,
    install_error TEXT,
    claim_code TEXT,
    claim_received_at TIMESTAMP(3),
    claim_wanted_at TIMESTAMP(3),
    no_claim_before TIMESTAMP(3),
    next_sync_at TIMESTAMP(3),
    failures INTEGER NOT NULL DEFAULT 0,
    hosts INTEGER,
    hosts_reported_at TIMESTAMP(3),
    suspended BOOLEAN NOT NULL DEFAULT false,
    synced_at TIMESTAMP(3),
    created_at TIMESTAMP(3) NOT NULL,
    CHECK ((want = 'end') = (end_reason IS NOT NULL)),
    CHECK ((claim_code IS NULL) = (claim_received_at IS NULL)),
    CHECK (claim_code IS NULL OR want = 'licence')
);

CREATE INDEX IF NOT EXISTS msp_fleet_licences_due ON msp_fleet_licences (next_sync_at) WHERE next_sync_at IS NOT NULL;

CREATE TABLE IF NOT EXISTS msp_fleet_family (
    id INTEGER PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    hosts INTEGER,
    home_hosts INTEGER,
    min_hosts INTEGER,
    billed_hosts INTEGER,
    pool INTEGER,
    read_at TIMESTAMP(3),
    family_due_at TIMESTAMP(3),
    not_before TIMESTAMP(3),
    asked_at TIMESTAMP(3),
    answered_at TIMESTAMP(3),
    page_opened BOOLEAN NOT NULL DEFAULT false,
    notice TEXT,
    failures INTEGER NOT NULL DEFAULT 0,
    cluster_id TEXT,
    activation_id TEXT
);

CREATE TABLE IF NOT EXISTS msp_fleet_licence_requests (
    home_id TEXT PRIMARY KEY REFERENCES msp_fleet_homes(id) ON DELETE CASCADE,
    secret_enc TEXT,
    secret_hash TEXT NOT NULL,
    licence_id TEXT,
    activation_id TEXT,
    last_error TEXT,
    refusals INTEGER NOT NULL DEFAULT 0,
    next_try_at TIMESTAMP(3),
    release_due BOOLEAN NOT NULL DEFAULT false,
    created_at TIMESTAMP(3) NOT NULL,
    CHECK ((licence_id IS NULL) = (activation_id IS NULL)),
    CHECK (NOT release_due OR (licence_id IS NOT NULL AND secret_enc IS NULL))
);
