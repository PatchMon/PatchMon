CREATE TABLE IF NOT EXISTS msp_workspaces (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL CONSTRAINT msp_workspaces_name_not_blank CHECK (btrim(name) <> ''),
    address TEXT NOT NULL CONSTRAINT msp_workspaces_address_plain CHECK (address <> '' AND address = lower(btrim(address))),
    state TEXT NOT NULL CONSTRAINT msp_workspaces_state CHECK (state IN ('creating', 'active', 'suspended', 'deleting', 'deleted', 'released')),
    done TEXT[] NOT NULL DEFAULT '{}',
    database_name TEXT NOT NULL UNIQUE CONSTRAINT msp_workspaces_database_name CHECK (database_name ~ '^patchmon_ws_[0-9a-f]{16}$'),
    password_enc TEXT,
    admin_username TEXT NOT NULL,
    admin_email TEXT NOT NULL,
    admin_first_name TEXT NOT NULL,
    admin_last_name TEXT NOT NULL,
    admin_password_hash TEXT,
    last_error TEXT,
    created_by_user_id TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    active_at TIMESTAMPTZ,
    suspended_at TIMESTAMPTZ,
    deleted_at TIMESTAMPTZ,
    usage JSONB,
    counted_at TIMESTAMPTZ,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT msp_workspaces_served_has_password CHECK (state NOT IN ('active', 'suspended') OR password_enc IS NOT NULL),
    CONSTRAINT msp_workspaces_served_was_active CHECK (state NOT IN ('active', 'suspended') OR active_at IS NOT NULL)
);
CREATE UNIQUE INDEX IF NOT EXISTS msp_workspaces_address_key ON msp_workspaces (address) WHERE state <> 'released';
CREATE UNIQUE INDEX IF NOT EXISTS msp_workspaces_name_key ON msp_workspaces (lower(btrim(name))) WHERE state NOT IN ('deleted', 'released');

-- An address that is gone would send its queued jobs and its agents to this install's own database.
CREATE OR REPLACE FUNCTION public.msp_workspaces_keep_rows() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    RAISE EXCEPTION 'a workspace keeps its row and its address for ever' USING ERRCODE = 'check_violation', CONSTRAINT = 'msp_workspaces_keep_rows';
END $$;
DROP TRIGGER IF EXISTS msp_workspaces_keep_rows ON msp_workspaces;
CREATE TRIGGER msp_workspaces_keep_rows BEFORE DELETE ON msp_workspaces FOR EACH ROW EXECUTE FUNCTION public.msp_workspaces_keep_rows();
DROP TRIGGER IF EXISTS msp_workspaces_keep_address ON msp_workspaces;
CREATE TRIGGER msp_workspaces_keep_address BEFORE UPDATE ON msp_workspaces FOR EACH ROW
    WHEN (NEW.id IS DISTINCT FROM OLD.id OR NEW.address IS DISTINCT FROM OLD.address) EXECUTE FUNCTION public.msp_workspaces_keep_rows();
