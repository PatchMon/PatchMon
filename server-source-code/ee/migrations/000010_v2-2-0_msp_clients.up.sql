CREATE TABLE IF NOT EXISTS msp_clients (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL CONSTRAINT msp_clients_name_not_blank CHECK (btrim(name) <> ''),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE UNIQUE INDEX IF NOT EXISTS msp_clients_name_key ON msp_clients (lower(btrim(name)));

CREATE TABLE IF NOT EXISTS msp_client_groups (
    host_group_id TEXT PRIMARY KEY REFERENCES host_groups(id) ON DELETE CASCADE,
    client_id TEXT NOT NULL REFERENCES msp_clients(id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS msp_client_groups_client_id_idx ON msp_client_groups (client_id);

CREATE TABLE IF NOT EXISTS msp_client_users (
    user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    client_id TEXT NOT NULL REFERENCES msp_clients(id) ON DELETE RESTRICT,
    role TEXT NOT NULL CONSTRAINT msp_client_users_role_allowed CHECK (btrim(role) <> '' AND role NOT IN ('admin', 'superadmin', 'patchmon_msp_client'))
        CONSTRAINT msp_client_users_role_fkey REFERENCES role_permissions(role) ON UPDATE CASCADE ON DELETE RESTRICT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS msp_client_users_client_id_idx ON msp_client_users (client_id);
CREATE INDEX IF NOT EXISTS msp_client_users_role_idx ON msp_client_users (role);

ALTER TABLE role_permissions DROP CONSTRAINT IF EXISTS role_permissions_msp_client_reserved;
ALTER TABLE role_permissions ADD CONSTRAINT role_permissions_msp_client_reserved CHECK (role <> 'patchmon_msp_client');

CREATE OR REPLACE FUNCTION public.msp_client_users_require_role() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
DECLARE
    stored TEXT;
BEGIN
    SELECT u.role INTO stored FROM public.users u WHERE u.id = NEW.user_id FOR UPDATE;
    IF stored IS DISTINCT FROM 'patchmon_msp_client' THEN
        RAISE EXCEPTION 'a client user must hold the reserved client role' USING ERRCODE = 'check_violation', CONSTRAINT = 'msp_client_users_reserved_role';
    END IF;
    RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS msp_client_users_require_role ON msp_client_users;
CREATE TRIGGER msp_client_users_require_role BEFORE INSERT OR UPDATE ON msp_client_users
    FOR EACH ROW EXECUTE FUNCTION public.msp_client_users_require_role();

CREATE OR REPLACE FUNCTION public.users_keep_msp_client_role() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM public.msp_client_users c WHERE c.user_id = NEW.id) THEN
        RAISE EXCEPTION 'a client user keeps the reserved client role' USING ERRCODE = 'check_violation', CONSTRAINT = 'msp_client_users_reserved_role';
    END IF;
    RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS users_keep_msp_client_role ON users;
CREATE TRIGGER users_keep_msp_client_role BEFORE UPDATE OF role ON users
    FOR EACH ROW WHEN (NEW.role IS DISTINCT FROM 'patchmon_msp_client')
    EXECUTE FUNCTION public.users_keep_msp_client_role();

CREATE OR REPLACE FUNCTION public.auto_enrollment_tokens_refuse_msp_client() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
DECLARE
    stored TEXT;
BEGIN
    -- FOR SHARE waits for a running staff-to-client conversion; without it the token is checked against the old role.
    SELECT u.role INTO stored FROM public.users u WHERE u.id = NEW.created_by_user_id FOR SHARE;
    IF stored = 'patchmon_msp_client' THEN
        RAISE EXCEPTION 'a client user cannot own an active API token' USING ERRCODE = 'check_violation', CONSTRAINT = 'auto_enrollment_tokens_msp_client';
    END IF;
    RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS auto_enrollment_tokens_refuse_msp_client ON auto_enrollment_tokens;
CREATE TRIGGER auto_enrollment_tokens_refuse_msp_client BEFORE INSERT ON auto_enrollment_tokens
    FOR EACH ROW WHEN (NEW.is_active AND NEW.created_by_user_id IS NOT NULL)
    EXECUTE FUNCTION public.auto_enrollment_tokens_refuse_msp_client();
DROP TRIGGER IF EXISTS auto_enrollment_tokens_refuse_msp_client_update ON auto_enrollment_tokens;
CREATE TRIGGER auto_enrollment_tokens_refuse_msp_client_update BEFORE UPDATE OF created_by_user_id, is_active, expires_at ON auto_enrollment_tokens
    FOR EACH ROW WHEN (NEW.is_active AND NEW.created_by_user_id IS NOT NULL
        AND (NOT OLD.is_active OR OLD.created_by_user_id IS DISTINCT FROM NEW.created_by_user_id OR OLD.expires_at IS DISTINCT FROM NEW.expires_at))
    EXECUTE FUNCTION public.auto_enrollment_tokens_refuse_msp_client();
