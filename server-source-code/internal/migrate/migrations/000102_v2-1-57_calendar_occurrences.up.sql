CREATE TABLE IF NOT EXISTS calendar_window_sets (
    id TEXT PRIMARY KEY,
    policy_id TEXT NOT NULL,
    policy_name TEXT NOT NULL,
    timezone TEXT NOT NULL,
    timing JSONB NOT NULL DEFAULT '{}'::jsonb,
    first_host_id TEXT NOT NULL,
    host_count INTEGER NOT NULL,
    host_ids TEXT[] NOT NULL DEFAULT '{}',
    group_ids TEXT[] NOT NULL DEFAULT '{}'
);

CREATE INDEX IF NOT EXISTS calendar_window_sets_policy ON calendar_window_sets (policy_id);

CREATE TABLE IF NOT EXISTS calendar_window_set_hosts (
    set_id TEXT NOT NULL REFERENCES calendar_window_sets(id) ON DELETE CASCADE,
    host_id TEXT NOT NULL,
    PRIMARY KEY (set_id, host_id)
);

CREATE INDEX IF NOT EXISTS calendar_window_set_hosts_host ON calendar_window_set_hosts (host_id);

CREATE TABLE IF NOT EXISTS calendar_occurrences (
    kind TEXT NOT NULL CHECK (kind IN ('policy_window', 'scheduled_report')),
    source_id TEXT COLLATE "C" NOT NULL,
    set_id TEXT COLLATE "C" NOT NULL DEFAULT '',
    starts_at TIMESTAMP(3) NOT NULL,
    active_until TIMESTAMP(3) NOT NULL,
    ends_at TIMESTAMP(3) NOT NULL,
    capped BOOLEAN NOT NULL DEFAULT false,
    PRIMARY KEY (kind, starts_at, source_id, set_id)
) WITH (autovacuum_vacuum_scale_factor = 0.02, autovacuum_analyze_scale_factor = 0.02);

CREATE INDEX IF NOT EXISTS calendar_occurrences_report ON calendar_occurrences (source_id) WHERE kind = 'scheduled_report';

CREATE TABLE IF NOT EXISTS calendar_build_state (
    id BOOLEAN PRIMARY KEY DEFAULT true CHECK (id),
    built_from TIMESTAMP(3) NOT NULL,
    built_through TIMESTAMP(3) NOT NULL,
    max_window_minutes INTEGER NOT NULL DEFAULT 0,
    org_timezone TEXT NOT NULL,
    windows_capped BOOLEAN NOT NULL DEFAULT false,
    budget_at TIMESTAMP(3),
    budget_tokens BIGINT NOT NULL DEFAULT 0,
    version BIGINT NOT NULL DEFAULT 1,
    last_full_build_at TIMESTAMP(3) NOT NULL,
    updated_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS calendar_changes (
    id BIGSERIAL PRIMARY KEY,
    scope TEXT NOT NULL CHECK (scope IN ('windows', 'policy', 'report')),
    source_id TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE OR REPLACE FUNCTION public.calendar_note_windows() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    INSERT INTO public.calendar_changes (scope) VALUES ('windows');
    RETURN NULL;
END $$;

CREATE OR REPLACE FUNCTION public.calendar_note_windows_new_rows() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM calendar_new_rows) THEN
        INSERT INTO public.calendar_changes (scope) VALUES ('windows');
    END IF;
    RETURN NULL;
END $$;

CREATE OR REPLACE FUNCTION public.calendar_note_windows_old_rows() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM calendar_old_rows) THEN
        INSERT INTO public.calendar_changes (scope) VALUES ('windows');
    END IF;
    RETURN NULL;
END $$;

CREATE OR REPLACE FUNCTION public.calendar_note_memberships_new_rows() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM calendar_new_rows n JOIN public.hosts h ON h.id = n.host_id WHERE h.status <> 'pending') THEN
        INSERT INTO public.calendar_changes (scope) VALUES ('windows');
    END IF;
    RETURN NULL;
END $$;

CREATE OR REPLACE FUNCTION public.calendar_note_memberships_old_rows() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM calendar_old_rows o JOIN public.hosts h ON h.id = o.host_id WHERE h.status <> 'pending') THEN
        INSERT INTO public.calendar_changes (scope) VALUES ('windows');
    END IF;
    RETURN NULL;
END $$;

CREATE OR REPLACE FUNCTION public.calendar_note_policy() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        IF NEW.is_default THEN
            INSERT INTO public.calendar_changes (scope) VALUES ('windows');
        ELSE
            INSERT INTO public.calendar_changes (scope, source_id) VALUES ('policy', NEW.id);
        END IF;
    ELSIF TG_OP = 'DELETE' THEN
        IF OLD.is_default THEN
            INSERT INTO public.calendar_changes (scope) VALUES ('windows');
        ELSE
            INSERT INTO public.calendar_changes (scope, source_id) VALUES ('policy', OLD.id);
        END IF;
    ELSIF OLD.is_default OR NEW.is_default OR OLD.priority <> NEW.priority OR OLD.created_at <> NEW.created_at OR OLD.id <> NEW.id THEN
        INSERT INTO public.calendar_changes (scope) VALUES ('windows');
    ELSE
        INSERT INTO public.calendar_changes (scope, source_id) VALUES ('policy', NEW.id);
    END IF;
    RETURN NULL;
END $$;

CREATE OR REPLACE FUNCTION public.calendar_note_report() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        INSERT INTO public.calendar_changes (scope, source_id) VALUES ('report', OLD.id);
    ELSE
        INSERT INTO public.calendar_changes (scope, source_id) VALUES ('report', NEW.id);
        IF TG_OP = 'UPDATE' AND OLD.id <> NEW.id THEN
            INSERT INTO public.calendar_changes (scope, source_id) VALUES ('report', OLD.id);
        END IF;
    END IF;
    RETURN NULL;
END $$;

DROP TRIGGER IF EXISTS calendar_policies_insert ON policies;
CREATE TRIGGER calendar_policies_insert AFTER INSERT ON policies FOR EACH ROW EXECUTE FUNCTION public.calendar_note_policy();

DROP TRIGGER IF EXISTS calendar_policies_delete ON policies;
CREATE TRIGGER calendar_policies_delete AFTER DELETE ON policies FOR EACH ROW EXECUTE FUNCTION public.calendar_note_policy();

DROP TRIGGER IF EXISTS calendar_policies_update ON policies;
CREATE TRIGGER calendar_policies_update AFTER UPDATE ON policies FOR EACH ROW
    WHEN (OLD.settings IS DISTINCT FROM NEW.settings OR OLD.name IS DISTINCT FROM NEW.name OR OLD.priority IS DISTINCT FROM NEW.priority
          OR OLD.is_default IS DISTINCT FROM NEW.is_default OR OLD.created_at IS DISTINCT FROM NEW.created_at OR OLD.id IS DISTINCT FROM NEW.id)
    EXECUTE FUNCTION public.calendar_note_policy();

DROP TRIGGER IF EXISTS calendar_policy_assignments_insert ON policy_assignments;
CREATE TRIGGER calendar_policy_assignments_insert AFTER INSERT ON policy_assignments
    REFERENCING NEW TABLE AS calendar_new_rows FOR EACH STATEMENT EXECUTE FUNCTION public.calendar_note_windows_new_rows();

DROP TRIGGER IF EXISTS calendar_policy_assignments_update ON policy_assignments;
CREATE TRIGGER calendar_policy_assignments_update AFTER UPDATE ON policy_assignments
    REFERENCING NEW TABLE AS calendar_new_rows FOR EACH STATEMENT EXECUTE FUNCTION public.calendar_note_windows_new_rows();

DROP TRIGGER IF EXISTS calendar_policy_assignments_delete ON policy_assignments;
CREATE TRIGGER calendar_policy_assignments_delete AFTER DELETE ON policy_assignments
    REFERENCING OLD TABLE AS calendar_old_rows FOR EACH STATEMENT EXECUTE FUNCTION public.calendar_note_windows_old_rows();

DROP TRIGGER IF EXISTS calendar_host_group_memberships_insert ON host_group_memberships;
CREATE TRIGGER calendar_host_group_memberships_insert AFTER INSERT ON host_group_memberships
    REFERENCING NEW TABLE AS calendar_new_rows FOR EACH STATEMENT EXECUTE FUNCTION public.calendar_note_memberships_new_rows();

DROP TRIGGER IF EXISTS calendar_host_group_memberships_update ON host_group_memberships;
CREATE TRIGGER calendar_host_group_memberships_update AFTER UPDATE ON host_group_memberships
    REFERENCING NEW TABLE AS calendar_new_rows FOR EACH STATEMENT EXECUTE FUNCTION public.calendar_note_memberships_new_rows();

DROP TRIGGER IF EXISTS calendar_host_group_memberships_delete ON host_group_memberships;
CREATE TRIGGER calendar_host_group_memberships_delete AFTER DELETE ON host_group_memberships
    REFERENCING OLD TABLE AS calendar_old_rows FOR EACH STATEMENT EXECUTE FUNCTION public.calendar_note_memberships_old_rows();

DROP TRIGGER IF EXISTS calendar_host_policy_overrides_insert ON host_policy_overrides;
CREATE TRIGGER calendar_host_policy_overrides_insert AFTER INSERT ON host_policy_overrides FOR EACH ROW
    WHEN (NEW.settings ? 'schedule')
    EXECUTE FUNCTION public.calendar_note_windows();

DROP TRIGGER IF EXISTS calendar_host_policy_overrides_update ON host_policy_overrides;
CREATE TRIGGER calendar_host_policy_overrides_update AFTER UPDATE ON host_policy_overrides FOR EACH ROW
    WHEN (OLD.settings -> 'schedule' IS DISTINCT FROM NEW.settings -> 'schedule' OR OLD.host_id IS DISTINCT FROM NEW.host_id)
    EXECUTE FUNCTION public.calendar_note_windows();

DROP TRIGGER IF EXISTS calendar_host_policy_overrides_delete ON host_policy_overrides;
CREATE TRIGGER calendar_host_policy_overrides_delete AFTER DELETE ON host_policy_overrides FOR EACH ROW
    WHEN (OLD.settings ? 'schedule')
    EXECUTE FUNCTION public.calendar_note_windows();

DROP TRIGGER IF EXISTS calendar_hosts_insert ON hosts;
CREATE TRIGGER calendar_hosts_insert AFTER INSERT ON hosts FOR EACH ROW
    WHEN (NEW.status <> 'pending')
    EXECUTE FUNCTION public.calendar_note_windows();

DROP TRIGGER IF EXISTS calendar_hosts_delete ON hosts;
CREATE TRIGGER calendar_hosts_delete AFTER DELETE ON hosts FOR EACH ROW
    WHEN (OLD.status <> 'pending')
    EXECUTE FUNCTION public.calendar_note_windows();

DROP TRIGGER IF EXISTS calendar_hosts_update ON hosts;
CREATE TRIGGER calendar_hosts_update AFTER UPDATE ON hosts FOR EACH ROW
    WHEN ((OLD.status = 'pending') IS DISTINCT FROM (NEW.status = 'pending') OR OLD.id IS DISTINCT FROM NEW.id)
    EXECUTE FUNCTION public.calendar_note_windows();

DROP TRIGGER IF EXISTS calendar_settings_timezone ON settings;
CREATE TRIGGER calendar_settings_timezone AFTER UPDATE ON settings FOR EACH ROW
    WHEN (OLD.timezone IS DISTINCT FROM NEW.timezone)
    EXECUTE FUNCTION public.calendar_note_windows();

DROP TRIGGER IF EXISTS calendar_scheduled_reports_rows ON scheduled_reports;
CREATE TRIGGER calendar_scheduled_reports_rows AFTER INSERT OR DELETE ON scheduled_reports
    FOR EACH ROW EXECUTE FUNCTION public.calendar_note_report();

DROP TRIGGER IF EXISTS calendar_scheduled_reports_update ON scheduled_reports;
CREATE TRIGGER calendar_scheduled_reports_update AFTER UPDATE ON scheduled_reports FOR EACH ROW
    WHEN (OLD.cron_expr IS DISTINCT FROM NEW.cron_expr OR OLD.timezone IS DISTINCT FROM NEW.timezone
          OR OLD.enabled IS DISTINCT FROM NEW.enabled OR OLD.id IS DISTINCT FROM NEW.id)
    EXECUTE FUNCTION public.calendar_note_report();
