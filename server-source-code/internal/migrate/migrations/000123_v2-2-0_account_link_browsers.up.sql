ALTER TABLE account_link_users ADD COLUMN IF NOT EXISTS browser_key TEXT NOT NULL DEFAULT gen_random_uuid()::TEXT;
ALTER TABLE account_link_users ADD COLUMN IF NOT EXISTS contact_subject TEXT;

UPDATE account_link_users l SET contact_subject = u.portal_subject FROM users u WHERE u.id = l.user_id AND l.contact_subject IS NULL;

DROP TRIGGER IF EXISTS account_link_users_end ON users;
CREATE TRIGGER account_link_users_end AFTER UPDATE ON users
    FOR EACH ROW WHEN (LOWER(OLD.email) IS DISTINCT FROM LOWER(NEW.email) OR (OLD.is_active AND NOT NEW.is_active)
        OR OLD.portal_subject IS DISTINCT FROM NEW.portal_subject OR OLD.oidc_sub IS DISTINCT FROM NEW.oidc_sub
        OR (COALESCE(NEW.discord_id, '') <> '' AND OLD.discord_id IS DISTINCT FROM NEW.discord_id))
    EXECUTE FUNCTION public.account_link_users_end();
