DROP TRIGGER IF EXISTS users_truncate_identifiers ON users;
DROP TRIGGER IF EXISTS users_drop_identifiers ON users;
DROP TRIGGER IF EXISTS users_sync_identifiers ON users;
DROP FUNCTION IF EXISTS public.users_truncate_identifiers();
DROP FUNCTION IF EXISTS public.users_drop_identifiers();
DROP FUNCTION IF EXISTS public.users_sync_identifiers();
DROP TABLE IF EXISTS user_identifiers;
DROP INDEX IF EXISTS users_email_lower_key;
DROP INDEX IF EXISTS users_username_lower_key;
