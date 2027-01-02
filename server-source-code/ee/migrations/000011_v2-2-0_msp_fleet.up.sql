CREATE TABLE IF NOT EXISTS msp_fleet_clients (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    created_by_user_id TEXT,
    created_at TIMESTAMP(3) NOT NULL,
    removed_at TIMESTAMP(3)
);

CREATE UNIQUE INDEX IF NOT EXISTS msp_fleet_clients_name ON msp_fleet_clients (LOWER(name)) WHERE removed_at IS NULL;

CREATE TABLE IF NOT EXISTS msp_fleet_codes (
    id TEXT PRIMARY KEY,
    client_id TEXT NOT NULL REFERENCES msp_fleet_clients(id) ON DELETE CASCADE,
    secret_hash TEXT NOT NULL UNIQUE,
    confirms_itself BOOLEAN NOT NULL,
    created_by_user_id TEXT,
    created_at TIMESTAMP(3) NOT NULL,
    expires_at TIMESTAMP(3) NOT NULL,
    used_at TIMESTAMP(3),
    cancelled_at TIMESTAMP(3)
);

CREATE UNIQUE INDEX IF NOT EXISTS msp_fleet_codes_open ON msp_fleet_codes (client_id) WHERE used_at IS NULL AND cancelled_at IS NULL;
CREATE INDEX IF NOT EXISTS msp_fleet_codes_client ON msp_fleet_codes (client_id, created_at DESC);

CREATE TABLE IF NOT EXISTS msp_fleet_members (
    id TEXT PRIMARY KEY,
    client_id TEXT NOT NULL REFERENCES msp_fleet_clients(id) ON DELETE CASCADE,
    code_id TEXT NOT NULL UNIQUE REFERENCES msp_fleet_codes(id) ON DELETE CASCADE,
    token_hash TEXT NOT NULL UNIQUE,
    install_id TEXT NOT NULL,
    joined_at TIMESTAMP(3) NOT NULL,
    address TEXT,
    new_address TEXT,
    confirmed_at TIMESTAMP(3),
    confirmed_by_user_id TEXT,
    confirmed_by_code BOOLEAN NOT NULL DEFAULT false,
    ended_at TIMESTAMP(3),
    ended_reason TEXT CHECK (ended_reason IN ('left', 'not_ours', 'removed', 'replaced')),
    report_number BIGINT NOT NULL DEFAULT 0,
    report_ids TEXT[] NOT NULL DEFAULT '{}',
    renumber BOOLEAN NOT NULL DEFAULT false,
    last_report_at TIMESTAMP(3) NOT NULL,
    last_ip TEXT NOT NULL,
    paused_at TIMESTAMP(3),
    paused_ip TEXT,
    product_version TEXT NOT NULL,
    licence_state TEXT NOT NULL,
    licence_owner TEXT NOT NULL,
    hosts_total INTEGER NOT NULL,
    hosts_active_30d INTEGER NOT NULL,
    hosts_outdated INTEGER NOT NULL,
    hosts_security INTEGER NOT NULL,
    security_updates INTEGER NOT NULL,
    labels JSONB,
    CHECK ((ended_at IS NULL) = (ended_reason IS NULL))
);

CREATE UNIQUE INDEX IF NOT EXISTS msp_fleet_members_current ON msp_fleet_members (client_id) WHERE ended_at IS NULL;
CREATE INDEX IF NOT EXISTS msp_fleet_members_client ON msp_fleet_members (client_id, joined_at DESC);
CREATE INDEX IF NOT EXISTS msp_fleet_members_install ON msp_fleet_members (install_id) WHERE ended_at IS NULL;

CREATE TABLE IF NOT EXISTS msp_fleet_homes (
    id TEXT PRIMARY KEY,
    state TEXT NOT NULL CHECK (state IN ('joining', 'joined', 'ended')),
    code_hash TEXT NOT NULL UNIQUE,
    home_host TEXT NOT NULL,
    home_name TEXT,
    token_enc TEXT,
    membership_id TEXT,
    joined_with TEXT NOT NULL CHECK (joined_with IN ('page', 'env')),
    started_by_user_id TEXT,
    started_at TIMESTAMP(3) NOT NULL,
    joined_at TIMESTAMP(3),
    ended_at TIMESTAMP(3),
    ended_reason TEXT CHECK (ended_reason IN ('left', 'removed', 'refused', 'unreachable', 'cancelled')),
    report_number BIGINT NOT NULL DEFAULT 0,
    report_id TEXT,
    next_at TIMESTAMP(3),
    last_ok_at TIMESTAMP(3),
    last_error TEXT,
    last_error_at TIMESTAMP(3),
    failures INTEGER NOT NULL DEFAULT 0,
    CHECK (state = 'ended' OR token_enc IS NOT NULL),
    CHECK ((state = 'ended') = (ended_at IS NOT NULL AND ended_reason IS NOT NULL)),
    CHECK (state <> 'joined' OR (joined_at IS NOT NULL AND membership_id IS NOT NULL))
);

CREATE UNIQUE INDEX IF NOT EXISTS msp_fleet_homes_current ON msp_fleet_homes ((true)) WHERE state <> 'ended';
