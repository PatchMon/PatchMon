DROP TRIGGER IF EXISTS calendar_feeds_revoke_user ON users;
DROP TRIGGER IF EXISTS calendar_feeds_revoke_role ON role_permissions;
DROP FUNCTION IF EXISTS public.calendar_feeds_revoke_user();
DROP FUNCTION IF EXISTS public.calendar_feeds_revoke_role();
