SET LOCAL search_path = pg_catalog, pg_temp;
LOCK TABLE public.users IN SHARE ROW EXCLUSIVE MODE;

DO $$
DECLARE
    username_dupes TEXT;
    email_dupes TEXT;
    cross_dupes TEXT;
    problems TEXT[] := ARRAY[]::TEXT[];
BEGIN
    SELECT string_agg(format('%s (%s rows: %s)', k, n, vals), '; ' ORDER BY k)
      INTO username_dupes
      FROM (
        SELECT LOWER(username) AS k, COUNT(*) AS n,
               string_agg(quote_literal(username), ', ' ORDER BY username) AS vals
          FROM public.users
         GROUP BY LOWER(username)
        HAVING COUNT(*) > 1
         ORDER BY LOWER(username)
         LIMIT 20
      ) d;

    SELECT string_agg(format('%s (%s rows: %s)', k, n, vals), '; ' ORDER BY k)
      INTO email_dupes
      FROM (
        SELECT LOWER(email) AS k, COUNT(*) AS n,
               string_agg(quote_literal(email), ', ' ORDER BY email) AS vals
          FROM public.users
         GROUP BY LOWER(email)
        HAVING COUNT(*) > 1
         ORDER BY LOWER(email)
         LIMIT 20
      ) d;

    SELECT string_agg(format('%s (username %L of user %s, email %L of user %s)', k, uname, uid, email, eid), '; ' ORDER BY k, uid, eid)
      INTO cross_dupes
      FROM (
        SELECT LOWER(a.username) AS k, a.username AS uname, a.id AS uid, b.email, b.id AS eid
          FROM public.users a
          JOIN public.users b ON LOWER(b.email) = LOWER(a.username) AND b.id <> a.id
         ORDER BY 1, 3, 5
         LIMIT 20
      ) d;

    IF username_dupes IS NOT NULL THEN
        problems := problems || ('users.username: ' || username_dupes);
    END IF;
    IF email_dupes IS NOT NULL THEN
        problems := problems || ('users.email: ' || email_dupes);
    END IF;
    IF cross_dupes IS NOT NULL THEN
        problems := problems || ('username matching another account''s email: ' || cross_dupes);
    END IF;

    IF array_length(problems, 1) > 0 THEN
        RAISE EXCEPTION 'PatchMon cannot make usernames and emails unique regardless of letter case, because the users table already holds values that collide once case is ignored, or a username equal to another account''s email. %. No changes were made. Rename or delete the colliding accounts as described in the PatchMon operator guide, chapter "Server Troubleshooting", section "Fix: Duplicate Usernames or Emails Block Startup", then clear the dirty migration marker and restart the server.',
            array_to_string(problems, '. ');
    END IF;
END $$;

CREATE UNIQUE INDEX IF NOT EXISTS users_username_lower_key ON public.users (LOWER(username));
CREATE UNIQUE INDEX IF NOT EXISTS users_email_lower_key ON public.users (LOWER(email));

CREATE TABLE IF NOT EXISTS public.user_identifiers (
    identifier TEXT PRIMARY KEY,
    user_id TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_user_identifiers_user_id ON public.user_identifiers (user_id);

TRUNCATE public.user_identifiers;
INSERT INTO public.user_identifiers (identifier, user_id)
SELECT LOWER(username), id FROM public.users
UNION
SELECT LOWER(email), id FROM public.users;

CREATE OR REPLACE FUNCTION public.users_sync_identifiers() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    IF TG_OP = 'UPDATE' AND OLD.id IS DISTINCT FROM NEW.id THEN
        DELETE FROM public.user_identifiers WHERE user_id = OLD.id;
    END IF;
    DELETE FROM public.user_identifiers
     WHERE user_id = NEW.id
       AND identifier NOT IN (LOWER(NEW.username), LOWER(NEW.email));
    DELETE FROM public.user_identifiers ui
     WHERE ui.identifier IN (LOWER(NEW.username), LOWER(NEW.email))
       AND NOT EXISTS (SELECT 1 FROM public.users u WHERE u.id = ui.user_id);
    INSERT INTO public.user_identifiers (identifier, user_id)
    SELECT s.v, NEW.id
      FROM (SELECT DISTINCT t.v FROM (VALUES (LOWER(NEW.username)), (LOWER(NEW.email))) t(v)) s
     WHERE NOT EXISTS (SELECT 1 FROM public.user_identifiers ui WHERE ui.identifier = s.v AND ui.user_id = NEW.id);
    RETURN NULL;
END $$;

CREATE OR REPLACE FUNCTION public.users_drop_identifiers() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    DELETE FROM public.user_identifiers WHERE user_id = OLD.id;
    RETURN NULL;
END $$;

CREATE OR REPLACE FUNCTION public.users_truncate_identifiers() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    TRUNCATE public.user_identifiers;
    RETURN NULL;
END $$;

DROP TRIGGER IF EXISTS users_sync_identifiers ON public.users;
CREATE TRIGGER users_sync_identifiers AFTER INSERT OR UPDATE OF id, username, email ON public.users
    FOR EACH ROW EXECUTE FUNCTION public.users_sync_identifiers();

DROP TRIGGER IF EXISTS users_drop_identifiers ON public.users;
CREATE TRIGGER users_drop_identifiers AFTER DELETE ON public.users
    FOR EACH ROW EXECUTE FUNCTION public.users_drop_identifiers();

DROP TRIGGER IF EXISTS users_truncate_identifiers ON public.users;
CREATE TRIGGER users_truncate_identifiers AFTER TRUNCATE ON public.users
    FOR EACH STATEMENT EXECUTE FUNCTION public.users_truncate_identifiers();
