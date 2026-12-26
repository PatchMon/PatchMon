CREATE TABLE IF NOT EXISTS hypervisors (
    host_id TEXT PRIMARY KEY REFERENCES hosts(id) ON DELETE CASCADE,
    platform TEXT NOT NULL,
    platform_name TEXT NOT NULL,
    version TEXT NOT NULL,
    id_label TEXT NOT NULL,
    node_name TEXT NOT NULL,
    cluster_key TEXT NOT NULL,
    cluster_name TEXT,
    clustered BOOLEAN NOT NULL DEFAULT false,
    inventory_allowed BOOLEAN NOT NULL DEFAULT false,
    snapshots_allowed BOOLEAN NOT NULL DEFAULT false,
    max_used_percent INTEGER,
    capabilities JSONB NOT NULL DEFAULT '{}',
    reported_at TIMESTAMPTZ NOT NULL,
    left_out INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS hypervisor_guests (
    id TEXT PRIMARY KEY,
    node_host_id TEXT NOT NULL REFERENCES hypervisors(host_id) ON DELETE CASCADE,
    external_id TEXT NOT NULL,
    name TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('vm', 'container')),
    state TEXT NOT NULL CHECK (state IN ('running', 'stopped', 'paused', 'unknown')),
    hardware_uuid TEXT,
    platform_uid TEXT,
    macs TEXT[] NOT NULL DEFAULT '{}',
    snapshot JSONB,
    first_seen_at TIMESTAMPTZ NOT NULL,
    last_seen_at TIMESTAMPTZ NOT NULL,
    gone_at TIMESTAMPTZ,
    UNIQUE (node_host_id, external_id)
);

CREATE INDEX IF NOT EXISTS hypervisor_guests_hardware_uuid ON hypervisor_guests (hardware_uuid);
CREATE INDEX IF NOT EXISTS hypervisor_guests_macs ON hypervisor_guests USING GIN (macs);
CREATE INDEX IF NOT EXISTS hypervisor_guests_external_id ON hypervisor_guests (external_id);

CREATE TABLE IF NOT EXISTS host_hypervisor_links (
    host_id TEXT PRIMARY KEY REFERENCES hosts(id) ON DELETE CASCADE,
    guest_id TEXT REFERENCES hypervisor_guests(id) ON DELETE SET NULL,
    method TEXT CHECK (method IN ('uuid', 'mac', 'manual')),
    trust TEXT NOT NULL DEFAULT 'linked' CHECK (trust IN ('linked', 'verified')),
    verified_by TEXT CHECK (verified_by IN ('proof', 'person')),
    verified_by_user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
    verified_at TIMESTAMPTZ,
    pinned_cluster_key TEXT,
    pinned_external_id TEXT,
    pinned_uuid TEXT,
    pinned_uid TEXT,
    unlinked BOOLEAN NOT NULL DEFAULT false,
    problem TEXT CHECK (problem IN ('ambiguous', 'changed', 'gone', 'mismatch')),
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS host_hypervisor_links_guest ON host_hypervisor_links (guest_id) WHERE guest_id IS NOT NULL;
