DO $$
DECLARE
    username_dupes TEXT;
    email_dupes TEXT;
    problems TEXT[] := ARRAY[]::TEXT[];
BEGIN
    SELECT string_agg(format('%s (%s rows: %s)', k, n, vals), '; ' ORDER BY k)
      INTO username_dupes
      FROM (
        SELECT LOWER(username) AS k, COUNT(*) AS n,
               string_agg(quote_literal(username), ', ' ORDER BY username) AS vals
          FROM users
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
          FROM users
         GROUP BY LOWER(email)
        HAVING COUNT(*) > 1
         ORDER BY LOWER(email)
         LIMIT 20
      ) d;

    IF username_dupes IS NOT NULL THEN
        problems := problems || ('users.username: ' || username_dupes);
    END IF;
    IF email_dupes IS NOT NULL THEN
        problems := problems || ('users.email: ' || email_dupes);
    END IF;

    IF array_length(problems, 1) > 0 THEN
        RAISE EXCEPTION 'PatchMon cannot make usernames and emails case-insensitively unique because the users table already holds values that differ only by letter case. %. No changes were made. Merge, rename or delete the duplicate accounts as described in the PatchMon operator guide, chapter "Server Troubleshooting", section "Fix: Duplicate Usernames or Emails Block Startup", then clear the dirty migration marker and restart the server.',
            array_to_string(problems, '. ');
    END IF;
END $$;

CREATE UNIQUE INDEX IF NOT EXISTS users_username_lower_key ON users (LOWER(username));
CREATE UNIQUE INDEX IF NOT EXISTS users_email_lower_key ON users (LOWER(email));
