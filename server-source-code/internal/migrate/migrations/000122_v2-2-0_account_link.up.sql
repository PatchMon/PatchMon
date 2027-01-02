CREATE TABLE IF NOT EXISTS account_link_server (
    id INTEGER PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    revision BIGINT NOT NULL DEFAULT 0,
    status TEXT NOT NULL DEFAULT 'none' CHECK (status IN ('none', 'pending', 'active', 'reconnect', 'copied')),
    client_id TEXT,
    client_secret_enc TEXT,
    proof_serial_enc TEXT,
    portal_origin TEXT,
    return_origin TEXT,
    company TEXT,
    cluster_id TEXT,
    proof_due_at TIMESTAMP(3),
    registered_by_user_id TEXT,
    last_ok_at TIMESTAMP(3),
    last_error TEXT,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS account_link_users (
    user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    client_id TEXT NOT NULL,
    grant_id TEXT NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('linked', 'reconnect')),
    origin TEXT NOT NULL CHECK (origin IN ('consent', 'assertion', 'enrolment')),
    contact_email TEXT NOT NULL,
    linked_user_email TEXT NOT NULL,
    scopes TEXT NOT NULL,
    access_token_enc TEXT,
    access_expires_at TIMESTAMP(3),
    refresh_token_enc TEXT,
    refresh_expires_at TIMESTAMP(3),
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS account_link_outbox (
    id BIGSERIAL PRIMARY KEY,
    kind TEXT NOT NULL CHECK (kind IN ('grant', 'enrolment')),
    client_id TEXT NOT NULL,
    user_id TEXT,
    token_enc TEXT,
    enrolment_id TEXT,
    attempts INTEGER NOT NULL DEFAULT 0,
    next_attempt_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS account_link_outbox_due ON account_link_outbox (next_attempt_at);

CREATE OR REPLACE FUNCTION public.account_link_users_queue_revoke() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    IF OLD.refresh_token_enc IS NULL THEN
        RETURN NULL;
    END IF;
    INSERT INTO public.account_link_outbox (kind, client_id, user_id, token_enc)
    VALUES ('grant', OLD.client_id, OLD.user_id, OLD.refresh_token_enc);
    INSERT INTO public.audit_logs (event, user_id, target_user_id, details, success)
    VALUES ('account_link_user_unlinked', NULLIF(current_setting('patchmon.actor_id', true), ''), OLD.user_id,
            json_build_object('grant_id', OLD.grant_id, 'reason', 'access_ended')::TEXT, true);
    RETURN NULL;
END $$;

CREATE OR REPLACE FUNCTION public.account_link_users_end() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    DELETE FROM public.account_link_users WHERE user_id = NEW.id;
    RETURN NULL;
END $$;

DROP TRIGGER IF EXISTS account_link_users_queue_revoke ON account_link_users;
CREATE TRIGGER account_link_users_queue_revoke AFTER DELETE ON account_link_users
    FOR EACH ROW EXECUTE FUNCTION public.account_link_users_queue_revoke();

DROP TRIGGER IF EXISTS account_link_users_end ON users;
CREATE TRIGGER account_link_users_end AFTER UPDATE ON users
    FOR EACH ROW WHEN (LOWER(OLD.email) IS DISTINCT FROM LOWER(NEW.email) OR (OLD.is_active AND NOT NEW.is_active)
        OR OLD.portal_subject IS DISTINCT FROM NEW.portal_subject OR OLD.oidc_sub IS DISTINCT FROM NEW.oidc_sub)
    EXECUTE FUNCTION public.account_link_users_end();
