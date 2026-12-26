CREATE TABLE IF NOT EXISTS msp_clients (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL CONSTRAINT msp_clients_name_not_blank CHECK (btrim(name) <> ''),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE UNIQUE INDEX IF NOT EXISTS msp_clients_name_key ON msp_clients (lower(btrim(name)));

-- Its row stays when the last client goes: from then on nobody who makes their own account is staff.
CREATE TABLE IF NOT EXISTS msp_had_clients (
    singleton BOOLEAN PRIMARY KEY DEFAULT TRUE CONSTRAINT msp_had_clients_one_row CHECK (singleton),
    since TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE OR REPLACE FUNCTION public.msp_clients_remember() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    INSERT INTO public.msp_had_clients DEFAULT VALUES ON CONFLICT DO NOTHING;
    RETURN NULL;
END $$;
DROP TRIGGER IF EXISTS msp_clients_remember ON msp_clients;
CREATE TRIGGER msp_clients_remember AFTER INSERT ON msp_clients
    FOR EACH ROW EXECUTE FUNCTION public.msp_clients_remember();
INSERT INTO msp_had_clients (singleton) SELECT TRUE FROM msp_clients LIMIT 1 ON CONFLICT DO NOTHING;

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

CREATE OR REPLACE FUNCTION public.host_group_memberships_audit_client() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
DECLARE
    moved public.host_group_memberships;
    side TEXT := CASE TG_OP WHEN 'DELETE' THEN 'removed' ELSE 'added' END;
    other TEXT := CASE TG_OP WHEN 'DELETE' THEN 'added' ELSE 'removed' END;
    place JSONB;
    host TEXT;
    entry TEXT;
    seen JSONB;
    actor TEXT := NULLIF(current_setting('patchmon.actor_id', true), '');
    token TEXT := NULLIF(current_setting('patchmon.enrolment_token_id', true), '');
BEGIN
    IF TG_OP = 'DELETE' THEN moved := OLD; ELSE moved := NEW; END IF;
    IF NOT EXISTS (SELECT 1 FROM public.msp_client_groups g WHERE g.host_group_id = moved.host_group_id) THEN
        RETURN NULL;
    END IF;
    SELECT jsonb_build_object('client_id', c.id, 'client_name', c.name, 'host_group_id', hg.id, 'host_group_name', hg.name) INTO place
    FROM public.msp_client_groups g JOIN public.msp_clients c ON c.id = g.client_id JOIN public.host_groups hg ON hg.id = g.host_group_id
    WHERE g.host_group_id = moved.host_group_id;
    IF NOT FOUND THEN
        RETURN NULL;
    END IF;
    SELECT h.friendly_name INTO host FROM public.hosts h WHERE h.id = moved.host_id;
    IF NOT FOUND THEN
        RETURN NULL;
    END IF;
    -- One entry per host and transaction: a group that is taken away and given back cancels out.
    entry := md5(pg_current_xact_id()::TEXT || transaction_timestamp()::TEXT || moved.host_id)::UUID::TEXT;
    SELECT a.details::JSONB INTO seen FROM public.audit_logs a WHERE a.id = entry;
    IF NOT FOUND THEN
        INSERT INTO public.audit_logs (id, event, user_id, details, success)
        VALUES (entry, 'msp_client_hosts_changed', actor, (jsonb_build_object('host_id', moved.host_id, 'host_name', host, 'added', '[]'::JSONB, 'removed', '[]'::JSONB,
            'source', CASE WHEN actor IS NOT NULL THEN 'user' WHEN token IS NOT NULL THEN 'enrolment_token' ELSE 'unknown' END)
            || CASE WHEN actor IS NULL AND token IS NOT NULL THEN jsonb_build_object('enrolment_token_id', token) ELSE '{}'::JSONB END
            || jsonb_build_object(side, jsonb_build_array(place)))::TEXT, true);
        RETURN NULL;
    END IF;
    IF seen->other @> jsonb_build_array(jsonb_build_object('host_group_id', moved.host_group_id)) THEN
        seen := jsonb_set(seen, ARRAY[other], (SELECT COALESCE(jsonb_agg(e), '[]'::JSONB) FROM jsonb_array_elements(seen->other) e WHERE e->>'host_group_id' <> moved.host_group_id));
    ELSE
        seen := jsonb_set(seen, ARRAY[side], (seen->side) || jsonb_build_array(place));
    END IF;
    IF seen->'added' = '[]'::JSONB AND seen->'removed' = '[]'::JSONB THEN
        DELETE FROM public.audit_logs a WHERE a.id = entry;
    ELSE
        UPDATE public.audit_logs a SET details = seen::TEXT WHERE a.id = entry;
    END IF;
    RETURN NULL;
END $$;
DROP TRIGGER IF EXISTS host_group_memberships_audit_client ON host_group_memberships;
CREATE TRIGGER host_group_memberships_audit_client AFTER INSERT OR DELETE ON host_group_memberships
    FOR EACH ROW EXECUTE FUNCTION public.host_group_memberships_audit_client();

-- The hosts leave before the group goes: the cascades run in no fixed order, and the entry needs the group and its client.
CREATE OR REPLACE FUNCTION public.host_groups_empty_client_group() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    DELETE FROM public.host_group_memberships m USING public.msp_client_groups g WHERE g.host_group_id = OLD.id AND m.host_group_id = OLD.id;
    RETURN OLD;
END $$;
DROP TRIGGER IF EXISTS host_groups_empty_client_group ON host_groups;
CREATE TRIGGER host_groups_empty_client_group BEFORE DELETE ON host_groups
    FOR EACH ROW EXECUTE FUNCTION public.host_groups_empty_client_group();
