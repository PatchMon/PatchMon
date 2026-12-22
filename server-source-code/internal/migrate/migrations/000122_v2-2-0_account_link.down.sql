DROP TRIGGER IF EXISTS account_link_users_end ON users;
DROP TABLE IF EXISTS account_link_outbox;
DROP TABLE IF EXISTS account_link_users;
DROP TABLE IF EXISTS account_link_server;
DROP FUNCTION IF EXISTS public.account_link_users_end();
DROP FUNCTION IF EXISTS public.account_link_users_queue_revoke();
