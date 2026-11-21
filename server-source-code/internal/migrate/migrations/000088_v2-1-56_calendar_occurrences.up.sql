CREATE TABLE IF NOT EXISTS calendar_window_sets (
    id TEXT PRIMARY KEY,
    policy_id TEXT NOT NULL,
    policy_name TEXT NOT NULL,
    timezone TEXT NOT NULL,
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
    PRIMARY KEY (kind, source_id, set_id, starts_at)
);

CREATE INDEX IF NOT EXISTS calendar_occurrences_kind_start ON calendar_occurrences (kind, starts_at, source_id, set_id);

CREATE TABLE IF NOT EXISTS calendar_build_state (
    id BOOLEAN PRIMARY KEY DEFAULT true CHECK (id),
    built_from TIMESTAMP(3) NOT NULL,
    built_through TIMESTAMP(3) NOT NULL,
    max_window_minutes INTEGER NOT NULL DEFAULT 0,
    org_timezone TEXT NOT NULL,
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

CREATE INDEX IF NOT EXISTS job_history_created_at ON job_history (created_at);
CREATE INDEX IF NOT EXISTS host_reboots_created_at ON host_reboots (created_at);
CREATE INDEX IF NOT EXISTS patch_runs_dispatch_deadline ON patch_runs (dispatch_deadline) WHERE dispatch_deadline IS NOT NULL AND NOT dry_run;

CREATE OR REPLACE FUNCTION calendar_note_windows() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO calendar_changes (scope) VALUES ('windows');
    RETURN NULL;
END $$;

CREATE OR REPLACE FUNCTION calendar_note_policy() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.is_default OR NEW.is_default OR OLD.priority <> NEW.priority OR OLD.created_at <> NEW.created_at OR OLD.id <> NEW.id THEN
        INSERT INTO calendar_changes (scope) VALUES ('windows');
    ELSE
        INSERT INTO calendar_changes (scope, source_id) VALUES ('policy', NEW.id);
    END IF;
    RETURN NULL;
END $$;

CREATE OR REPLACE FUNCTION calendar_note_report() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        INSERT INTO calendar_changes (scope, source_id) VALUES ('report', OLD.id);
    ELSE
        INSERT INTO calendar_changes (scope, source_id) VALUES ('report', NEW.id);
        IF TG_OP = 'UPDATE' AND OLD.id <> NEW.id THEN
            INSERT INTO calendar_changes (scope, source_id) VALUES ('report', OLD.id);
        END IF;
    END IF;
    RETURN NULL;
END $$;

DROP TRIGGER IF EXISTS calendar_policies_rows ON policies;
CREATE TRIGGER calendar_policies_rows AFTER INSERT OR DELETE ON policies
    FOR EACH STATEMENT EXECUTE FUNCTION calendar_note_windows();

DROP TRIGGER IF EXISTS calendar_policies_update ON policies;
CREATE TRIGGER calendar_policies_update AFTER UPDATE ON policies FOR EACH ROW
    WHEN (OLD.settings IS DISTINCT FROM NEW.settings OR OLD.name IS DISTINCT FROM NEW.name OR OLD.priority IS DISTINCT FROM NEW.priority
          OR OLD.is_default IS DISTINCT FROM NEW.is_default OR OLD.created_at IS DISTINCT FROM NEW.created_at OR OLD.id IS DISTINCT FROM NEW.id)
    EXECUTE FUNCTION calendar_note_policy();

DROP TRIGGER IF EXISTS calendar_policy_assignments ON policy_assignments;
CREATE TRIGGER calendar_policy_assignments AFTER INSERT OR UPDATE OR DELETE ON policy_assignments
    FOR EACH STATEMENT EXECUTE FUNCTION calendar_note_windows();

DROP TRIGGER IF EXISTS calendar_host_policy_overrides ON host_policy_overrides;
CREATE TRIGGER calendar_host_policy_overrides AFTER INSERT OR UPDATE OR DELETE ON host_policy_overrides
    FOR EACH STATEMENT EXECUTE FUNCTION calendar_note_windows();

DROP TRIGGER IF EXISTS calendar_host_group_memberships ON host_group_memberships;
CREATE TRIGGER calendar_host_group_memberships AFTER INSERT OR UPDATE OR DELETE ON host_group_memberships
    FOR EACH STATEMENT EXECUTE FUNCTION calendar_note_windows();

DROP TRIGGER IF EXISTS calendar_hosts_rows ON hosts;
CREATE TRIGGER calendar_hosts_rows AFTER INSERT OR DELETE ON hosts
    FOR EACH STATEMENT EXECUTE FUNCTION calendar_note_windows();

DROP TRIGGER IF EXISTS calendar_hosts_update ON hosts;
CREATE TRIGGER calendar_hosts_update AFTER UPDATE ON hosts FOR EACH ROW
    WHEN ((OLD.status = 'pending') IS DISTINCT FROM (NEW.status = 'pending') OR OLD.agent_permissions IS DISTINCT FROM NEW.agent_permissions
          OR OLD.id IS DISTINCT FROM NEW.id)
    EXECUTE FUNCTION calendar_note_windows();

DROP TRIGGER IF EXISTS calendar_settings_timezone ON settings;
CREATE TRIGGER calendar_settings_timezone AFTER UPDATE ON settings FOR EACH ROW
    WHEN (OLD.timezone IS DISTINCT FROM NEW.timezone)
    EXECUTE FUNCTION calendar_note_windows();

DROP TRIGGER IF EXISTS calendar_scheduled_reports_rows ON scheduled_reports;
CREATE TRIGGER calendar_scheduled_reports_rows AFTER INSERT OR DELETE ON scheduled_reports
    FOR EACH ROW EXECUTE FUNCTION calendar_note_report();

DROP TRIGGER IF EXISTS calendar_scheduled_reports_update ON scheduled_reports;
CREATE TRIGGER calendar_scheduled_reports_update AFTER UPDATE ON scheduled_reports FOR EACH ROW
    WHEN (OLD.cron_expr IS DISTINCT FROM NEW.cron_expr OR OLD.timezone IS DISTINCT FROM NEW.timezone
          OR OLD.enabled IS DISTINCT FROM NEW.enabled OR OLD.id IS DISTINCT FROM NEW.id)
    EXECUTE FUNCTION calendar_note_report();
