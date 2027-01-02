CREATE OR REPLACE FUNCTION public.account_link_users_end() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    DELETE FROM public.account_link_users WHERE user_id = NEW.id;
    RETURN NULL;
END $$;

DROP TABLE IF EXISTS account_link_enrolments;
DROP TABLE IF EXISTS account_link_enrolment_waits;
DROP FUNCTION IF EXISTS public.account_link_enrolments_queue_cancel();
DROP FUNCTION IF EXISTS public.account_link_enrolment_waits_queue_cancel();
DELETE FROM account_link_outbox WHERE kind = 'enrolment';

ALTER TABLE users DROP COLUMN IF EXISTS email_set_by;
