DROP TRIGGER IF EXISTS account_link_users_end ON users;
CREATE TRIGGER account_link_users_end AFTER UPDATE ON users
    FOR EACH ROW WHEN (LOWER(OLD.email) IS DISTINCT FROM LOWER(NEW.email) OR (OLD.is_active AND NOT NEW.is_active)
        OR OLD.portal_subject IS DISTINCT FROM NEW.portal_subject OR OLD.oidc_sub IS DISTINCT FROM NEW.oidc_sub)
    EXECUTE FUNCTION public.account_link_users_end();

ALTER TABLE account_link_users DROP COLUMN IF EXISTS contact_subject;
ALTER TABLE account_link_users DROP COLUMN IF EXISTS browser_key;
