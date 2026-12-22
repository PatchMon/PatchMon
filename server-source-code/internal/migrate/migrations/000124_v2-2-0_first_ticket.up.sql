ALTER TABLE users ADD COLUMN IF NOT EXISTS email_set_by TEXT CHECK (email_set_by IN ('admin', 'sso_verified', 'portal', 'self'));

CREATE TABLE IF NOT EXISTS account_link_enrolments (
    user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    client_id TEXT NOT NULL,
    enrolment_id TEXT NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('enrolling', 'awaiting_owner')),
    expires_at TIMESTAMP(3) NOT NULL,
    earlier_wait_id TEXT,
    earlier_wait_until TIMESTAMP(3),
    CHECK ((earlier_wait_id IS NULL) = (earlier_wait_until IS NULL))
);

CREATE OR REPLACE FUNCTION public.account_link_enrolments_queue_cancel() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    INSERT INTO public.account_link_outbox (kind, client_id, user_id, enrolment_id)
    VALUES ('enrolment', OLD.client_id, OLD.user_id, OLD.enrolment_id);
    IF OLD.earlier_wait_id IS NOT NULL THEN
        INSERT INTO public.account_link_outbox (kind, client_id, user_id, enrolment_id)
        VALUES ('enrolment', OLD.client_id, OLD.user_id, OLD.earlier_wait_id);
    END IF;
    RETURN NULL;
END $$;

DROP TRIGGER IF EXISTS account_link_enrolments_queue_cancel ON account_link_enrolments;
CREATE TRIGGER account_link_enrolments_queue_cancel AFTER DELETE ON account_link_enrolments
    FOR EACH ROW EXECUTE FUNCTION public.account_link_enrolments_queue_cancel();

CREATE OR REPLACE FUNCTION public.account_link_users_end() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    DELETE FROM public.account_link_users WHERE user_id = NEW.id;
    DELETE FROM public.account_link_enrolments WHERE user_id = NEW.id;
    RETURN NULL;
END $$;
