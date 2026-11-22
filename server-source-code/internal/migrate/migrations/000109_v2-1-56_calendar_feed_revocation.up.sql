CREATE OR REPLACE FUNCTION public.calendar_feeds_revoke_role() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    IF TG_OP = 'DELETE' OR OLD.role IS DISTINCT FROM NEW.role OR NOT (NEW.can_view_calendar AND NEW.can_subscribe_calendar) THEN
        DELETE FROM public.calendar_feeds f USING public.users u WHERE f.user_id = u.id AND u.role = OLD.role;
    END IF;
    RETURN NULL;
END $$;

CREATE OR REPLACE FUNCTION public.calendar_feeds_revoke_user() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    IF NOT NEW.is_active OR (OLD.role IS DISTINCT FROM NEW.role AND NOT EXISTS (
        SELECT 1 FROM public.role_permissions p WHERE p.role = NEW.role AND p.can_view_calendar AND p.can_subscribe_calendar)) THEN
        DELETE FROM public.calendar_feeds WHERE user_id = NEW.id;
    END IF;
    RETURN NULL;
END $$;

DROP TRIGGER IF EXISTS calendar_feeds_revoke_role ON role_permissions;
CREATE TRIGGER calendar_feeds_revoke_role AFTER UPDATE OR DELETE ON role_permissions
    FOR EACH ROW EXECUTE FUNCTION public.calendar_feeds_revoke_role();

DROP TRIGGER IF EXISTS calendar_feeds_revoke_user ON users;
CREATE TRIGGER calendar_feeds_revoke_user AFTER UPDATE OF is_active, role ON users
    FOR EACH ROW WHEN (OLD.is_active IS DISTINCT FROM NEW.is_active OR OLD.role IS DISTINCT FROM NEW.role)
    EXECUTE FUNCTION public.calendar_feeds_revoke_user();
