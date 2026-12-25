DROP TRIGGER IF EXISTS auto_enrollment_tokens_refuse_msp_client ON auto_enrollment_tokens;
DROP TRIGGER IF EXISTS users_keep_msp_client_role ON users;
DROP TABLE IF EXISTS msp_client_users;
DROP TABLE IF EXISTS msp_client_groups;
DROP TABLE IF EXISTS msp_clients;
DROP FUNCTION IF EXISTS public.auto_enrollment_tokens_refuse_msp_client();
DROP FUNCTION IF EXISTS public.users_keep_msp_client_role();
DROP FUNCTION IF EXISTS public.msp_client_users_require_role();
ALTER TABLE role_permissions DROP CONSTRAINT IF EXISTS role_permissions_msp_client_reserved;
