-- PatchMon database schema (mirrors Prisma schema)
-- Used by sqlc for type-safe query generation

-- role_permissions
CREATE TABLE IF NOT EXISTS role_permissions (
    id TEXT PRIMARY KEY,
    role TEXT NOT NULL UNIQUE,
    can_view_dashboard BOOLEAN NOT NULL DEFAULT true,
    can_view_hosts BOOLEAN NOT NULL DEFAULT true,
    can_manage_hosts BOOLEAN NOT NULL DEFAULT false,
    can_view_packages BOOLEAN NOT NULL DEFAULT true,
    can_manage_packages BOOLEAN NOT NULL DEFAULT false,
    can_view_users BOOLEAN NOT NULL DEFAULT false,
    can_manage_users BOOLEAN NOT NULL DEFAULT false,
    can_manage_superusers BOOLEAN NOT NULL DEFAULT false,
    can_view_reports BOOLEAN NOT NULL DEFAULT true,
    can_export_data BOOLEAN NOT NULL DEFAULT false,
    can_manage_settings BOOLEAN NOT NULL DEFAULT false,
    can_manage_notifications BOOLEAN NOT NULL DEFAULT false,
    can_view_notification_logs BOOLEAN NOT NULL DEFAULT false,
    can_manage_patching BOOLEAN NOT NULL DEFAULT false,
    can_manage_compliance BOOLEAN NOT NULL DEFAULT false,
    can_manage_docker BOOLEAN NOT NULL DEFAULT false,
    can_manage_alerts BOOLEAN NOT NULL DEFAULT false,
    can_manage_automation BOOLEAN NOT NULL DEFAULT false,
    can_use_remote_access BOOLEAN NOT NULL DEFAULT false,
    can_manage_billing BOOLEAN NOT NULL DEFAULT false,
    can_manage_license BOOLEAN NOT NULL DEFAULT false,
    can_reboot_hosts BOOLEAN NOT NULL DEFAULT false,
    can_manage_policies BOOLEAN NOT NULL DEFAULT false,
    can_manage_approval_rules BOOLEAN NOT NULL DEFAULT false,
    can_view_calendar BOOLEAN NOT NULL DEFAULT false,
    can_subscribe_calendar BOOLEAN NOT NULL DEFAULT false,
    can_use_support BOOLEAN NOT NULL DEFAULT true,
    can_view_fleet BOOLEAN NOT NULL DEFAULT false,
    can_manage_fleet BOOLEAN NOT NULL DEFAULT false,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP(3) NOT NULL
);

-- settings
CREATE TABLE IF NOT EXISTS settings (
    id TEXT PRIMARY KEY,
    server_url TEXT NOT NULL DEFAULT 'http://localhost:3001',
    server_protocol TEXT NOT NULL DEFAULT 'http',
    server_host TEXT NOT NULL DEFAULT 'localhost',
    server_port INTEGER NOT NULL DEFAULT 3001,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP(3) NOT NULL,
    update_interval INTEGER NOT NULL DEFAULT 60,
    auto_update BOOLEAN NOT NULL DEFAULT false,
    default_compliance_mode TEXT NOT NULL DEFAULT 'on-demand',
    compliance_scan_interval INTEGER NOT NULL DEFAULT 1440,
    package_cache_refresh_mode TEXT NOT NULL DEFAULT 'always',
    package_cache_refresh_max_age INTEGER NOT NULL DEFAULT 60,
    apt_disable_retries BOOLEAN NOT NULL DEFAULT true,
    calendar_feeds_enabled BOOLEAN NOT NULL DEFAULT true,
    calendar_feed_max_detail TEXT NOT NULL DEFAULT 'minimal' CHECK (calendar_feed_max_detail IN ('minimal', 'full')),
    github_repo_url TEXT NOT NULL DEFAULT 'https://github.com/PatchMon/PatchMon.git',
    ssh_key_path TEXT,
    repository_type TEXT NOT NULL DEFAULT 'public',
    last_update_check TIMESTAMP(3),
    latest_version TEXT,
    update_available BOOLEAN NOT NULL DEFAULT false,
    signup_enabled BOOLEAN NOT NULL DEFAULT false,
    default_user_role TEXT NOT NULL DEFAULT 'user',
    ignore_ssl_self_signed BOOLEAN NOT NULL DEFAULT false,
    logo_dark TEXT DEFAULT NULL,
    logo_light TEXT DEFAULT NULL,
    favicon TEXT DEFAULT NULL,
    logo_dark_data BYTEA,
    logo_light_data BYTEA,
    favicon_data BYTEA,
    logo_dark_content_type TEXT,
    logo_light_content_type TEXT,
    favicon_content_type TEXT,
    metrics_enabled BOOLEAN NOT NULL DEFAULT true,
    metrics_anonymous_id TEXT,
    metrics_last_sent TIMESTAMP(3),
    show_github_version_on_login BOOLEAN NOT NULL DEFAULT true,
    ai_enabled BOOLEAN NOT NULL DEFAULT false,
    ai_provider TEXT NOT NULL DEFAULT 'openrouter',
    ai_model TEXT,
    ai_api_key TEXT,
    alerts_enabled BOOLEAN NOT NULL DEFAULT true,
    discord_oauth_enabled BOOLEAN NOT NULL DEFAULT false,
    discord_client_id TEXT,
    discord_client_secret TEXT,
    discord_redirect_uri TEXT,
    discord_button_text TEXT DEFAULT 'Login with Discord',
    oidc_enabled BOOLEAN NOT NULL DEFAULT false,
    oidc_issuer_url TEXT,
    oidc_client_id TEXT,
    oidc_client_secret TEXT,
    oidc_redirect_uri TEXT,
    oidc_scopes TEXT,
    oidc_auto_create_users BOOLEAN NOT NULL DEFAULT false,
    oidc_default_role TEXT DEFAULT 'user',
    oidc_disable_local_auth BOOLEAN NOT NULL DEFAULT false,
    oidc_button_text TEXT DEFAULT 'Login with SSO',
    oidc_sync_roles BOOLEAN NOT NULL DEFAULT false,
    oidc_admin_group TEXT,
    oidc_superadmin_group TEXT,
    oidc_host_manager_group TEXT,
    oidc_readonly_group TEXT,
    oidc_user_group TEXT,
    oidc_enforce_https BOOLEAN NOT NULL DEFAULT true,
    oidc_trust_unverified_email BOOLEAN NOT NULL DEFAULT false,
    oidc_local_auth_fallback BOOLEAN NOT NULL DEFAULT false,
    portal_signin_enabled BOOLEAN NOT NULL DEFAULT true,
    max_login_attempts INTEGER,
    lockout_duration_minutes INTEGER,
    session_inactivity_timeout_minutes INTEGER,
    patch_run_stall_timeout_minutes INTEGER,
    agent_reports_retention_days INTEGER,
    tfa_max_remember_sessions INTEGER,
    password_min_length INTEGER,
    password_require_uppercase BOOLEAN,
    password_require_lowercase BOOLEAN,
    password_require_number BOOLEAN,
    password_require_special BOOLEAN,
    enable_hsts BOOLEAN,
    reboots_enabled BOOLEAN,
    json_body_limit TEXT,
    agent_update_body_limit TEXT,
    compliance_body_limit TEXT,
    agent_ping_body_limit TEXT,
    db_transaction_long_timeout INTEGER,
    cors_origin TEXT,
    enable_logging BOOLEAN,
    log_level TEXT,
    timezone TEXT,
    jwt_expires_in TEXT,
    max_tfa_attempts INTEGER,
    tfa_lockout_duration_minutes INTEGER,
    tfa_remember_me_expires_in TEXT,
    trust_proxy BOOLEAN,
    rate_limit_window_ms INTEGER,
    rate_limit_max INTEGER,
    auth_rate_limit_window_ms INTEGER,
    auth_rate_limit_max INTEGER,
    agent_rate_limit_window_ms INTEGER,
    agent_rate_limit_max INTEGER,
    password_rate_limit_window_ms INTEGER,
    password_rate_limit_max INTEGER,
    auth_browser_session_cookies BOOLEAN
);

-- host_groups
CREATE TABLE IF NOT EXISTS host_groups (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL UNIQUE,
    description TEXT,
    color TEXT DEFAULT '#3B82F6',
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP(3) NOT NULL
);

-- packages
CREATE TABLE IF NOT EXISTS packages (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL UNIQUE,
    description TEXT,
    category TEXT,
    latest_version TEXT,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP(3) NOT NULL
);

-- repositories
CREATE TABLE IF NOT EXISTS repositories (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    url TEXT NOT NULL,
    distribution TEXT NOT NULL,
    components TEXT NOT NULL,
    repo_type TEXT NOT NULL,
    is_active BOOLEAN NOT NULL DEFAULT true,
    is_secure BOOLEAN NOT NULL DEFAULT true,
    priority INTEGER,
    description TEXT,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP(3) NOT NULL,
    UNIQUE (url, distribution, components)
);

-- users
CREATE TABLE IF NOT EXISTS users (
    id TEXT PRIMARY KEY,
    username TEXT NOT NULL UNIQUE,
    email TEXT NOT NULL UNIQUE,
    password_hash TEXT,
    role TEXT NOT NULL DEFAULT 'admin',
    is_active BOOLEAN NOT NULL DEFAULT true,
    last_login TIMESTAMP(3),
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP(3) NOT NULL,
    tfa_backup_codes TEXT,
    tfa_enabled BOOLEAN NOT NULL DEFAULT false,
    tfa_secret TEXT,
    first_name TEXT,
    last_name TEXT,
    theme_preference TEXT DEFAULT 'dark',
    color_theme TEXT DEFAULT 'cyber_blue',
    ui_preferences JSONB,
    oidc_sub TEXT UNIQUE,
    oidc_provider TEXT,
    oidc_relink_allowed_until TIMESTAMP(3),
    oidc_relink_email TEXT,
    portal_subject TEXT,
    portal_relink_allowed_until TIMESTAMP(3),
    portal_relink_email TEXT,
    avatar_url TEXT,
    discord_id TEXT UNIQUE,
    discord_username TEXT,
    discord_avatar TEXT,
    discord_linked_at TIMESTAMP(3),
    newsletter_subscribed BOOLEAN NOT NULL DEFAULT false,
    newsletter_subscribed_at TIMESTAMP(3),
    tfa_enrolment_required BOOLEAN NOT NULL DEFAULT false,
    password_change_required BOOLEAN NOT NULL DEFAULT false,
    previous_password_hash TEXT,
    email_set_by TEXT CHECK (email_set_by IN ('admin', 'sso_verified', 'portal', 'self'))
);

CREATE UNIQUE INDEX IF NOT EXISTS users_username_lower_key ON users (LOWER(username));
CREATE UNIQUE INDEX IF NOT EXISTS users_email_lower_key ON users (LOWER(email));
CREATE UNIQUE INDEX IF NOT EXISTS users_portal_subject_key ON users (portal_subject) WHERE portal_subject IS NOT NULL;

CREATE TABLE IF NOT EXISTS user_identifiers (
    identifier TEXT PRIMARY KEY,
    user_id TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_user_identifiers_user_id ON user_identifiers (user_id);

CREATE OR REPLACE FUNCTION public.users_sync_identifiers() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    IF TG_OP = 'UPDATE' AND OLD.id IS DISTINCT FROM NEW.id THEN
        DELETE FROM public.user_identifiers WHERE user_id = OLD.id;
    END IF;
    DELETE FROM public.user_identifiers
     WHERE user_id = NEW.id
       AND identifier NOT IN (LOWER(NEW.username), LOWER(NEW.email));
    DELETE FROM public.user_identifiers ui
     WHERE ui.identifier IN (LOWER(NEW.username), LOWER(NEW.email))
       AND NOT EXISTS (SELECT 1 FROM public.users u WHERE u.id = ui.user_id);
    INSERT INTO public.user_identifiers (identifier, user_id)
    SELECT s.v, NEW.id
      FROM (SELECT DISTINCT t.v FROM (VALUES (LOWER(NEW.username)), (LOWER(NEW.email))) t(v)) s
     WHERE NOT EXISTS (SELECT 1 FROM public.user_identifiers ui WHERE ui.identifier = s.v AND ui.user_id = NEW.id);
    RETURN NULL;
END $$;

CREATE OR REPLACE FUNCTION public.users_drop_identifiers() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    DELETE FROM public.user_identifiers WHERE user_id = OLD.id;
    RETURN NULL;
END $$;

CREATE OR REPLACE FUNCTION public.users_truncate_identifiers() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    TRUNCATE public.user_identifiers;
    RETURN NULL;
END $$;

CREATE TRIGGER users_sync_identifiers AFTER INSERT OR UPDATE OF id, username, email ON users
    FOR EACH ROW EXECUTE FUNCTION public.users_sync_identifiers();

CREATE TRIGGER users_drop_identifiers AFTER DELETE ON users
    FOR EACH ROW EXECUTE FUNCTION public.users_drop_identifiers();

CREATE TRIGGER users_truncate_identifiers AFTER TRUNCATE ON users
    FOR EACH STATEMENT EXECUTE FUNCTION public.users_truncate_identifiers();

-- hosts
CREATE TABLE IF NOT EXISTS hosts (
    id TEXT PRIMARY KEY,
    machine_id TEXT,
    friendly_name TEXT NOT NULL,
    ip TEXT,
    os_type TEXT NOT NULL,
    os_version TEXT NOT NULL,
    architecture TEXT,
    last_update TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    status TEXT NOT NULL DEFAULT 'active',
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP(3) NOT NULL,
    api_id TEXT NOT NULL UNIQUE,
    api_key TEXT NOT NULL UNIQUE,
    agent_version TEXT,
    auto_update BOOLEAN NOT NULL DEFAULT true,
    cpu_cores INTEGER,
    cpu_model TEXT,
    disk_details JSONB,
    dns_servers JSONB,
    gateway_ip TEXT,
    hostname TEXT,
    kernel_version TEXT,
    installed_kernel_version TEXT,
    load_average JSONB,
    network_interfaces JSONB,
    ram_installed DOUBLE PRECISION,
    selinux_status TEXT,
    swap_size DOUBLE PRECISION,
    system_uptime TEXT,
    boot_time TIMESTAMPTZ,
    notes TEXT,
    needs_reboot BOOLEAN DEFAULT false,
    reboot_reason TEXT,
    patch_reboot_pending_boot_time TIMESTAMPTZ,
    docker_enabled BOOLEAN NOT NULL DEFAULT false,
    compliance_enabled BOOLEAN NOT NULL DEFAULT false,
    compliance_on_demand_only BOOLEAN NOT NULL DEFAULT true,
    compliance_openscap_enabled BOOLEAN NOT NULL DEFAULT true,
    compliance_docker_bench_enabled BOOLEAN NOT NULL DEFAULT false,
    compliance_scanner_status JSONB,
    compliance_scanner_updated_at TIMESTAMP(3),
    compliance_default_profile_id TEXT,
    compliance_interval_sent INTEGER,
    compliance_interval_sent_at TIMESTAMPTZ,
    compliance_interval_recheck_at TIMESTAMPTZ,
    compliance_interval_sending_at TIMESTAMPTZ,
    compliance_interval_resent INTEGER,
    host_down_alerts_enabled BOOLEAN,
    expected_platform TEXT,
    package_manager TEXT,
    primary_interface TEXT,
    awaiting_post_patch_report_run_id TEXT REFERENCES patch_runs(id) ON DELETE SET NULL,
    packages_hash TEXT,
    repos_hash TEXT,
    interfaces_hash TEXT,
    hostname_hash TEXT,
    docker_hash TEXT,
    compliance_hash TEXT,
    last_full_report_at TIMESTAMP(3),
    config_version TEXT,
    reported_host_id TEXT,
    enrolment_token_id TEXT REFERENCES auto_enrollment_tokens(id) ON DELETE SET NULL,
    credentials_reissued_at TIMESTAMP(3),
    identity_fingerprint TEXT,
    identity_prev_fingerprint TEXT,
    identity_fingerprint_changed_at TIMESTAMP(3),
    identity_conflict_at TIMESTAMP(3),
    enrolment_machine_id TEXT,
    install_warning TEXT,
    license_refused_platform TEXT,
    agent_permissions JSONB,
    agent_permissions_updated_at TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_hosts_machine_id
    ON hosts (machine_id);

CREATE INDEX IF NOT EXISTS idx_hosts_enrolment_token_id
    ON hosts (enrolment_token_id) WHERE enrolment_token_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_hosts_enrolment_machine_id_norm
    ON hosts (lower(replace(enrolment_machine_id, '-', ''))) WHERE enrolment_machine_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_hosts_machine_id_norm
    ON hosts (lower(replace(machine_id, '-', '')));

-- dashboard_preferences
CREATE TABLE IF NOT EXISTS dashboard_preferences (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    card_id TEXT NOT NULL,
    enabled BOOLEAN NOT NULL DEFAULT true,
    "order" INTEGER NOT NULL DEFAULT 0,
    col_span INTEGER NOT NULL DEFAULT 1,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP(3) NOT NULL,
    UNIQUE(user_id, card_id)
);

-- dashboard_layout
CREATE TABLE IF NOT EXISTS dashboard_layout (
    user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    stats_columns INTEGER NOT NULL DEFAULT 5,
    charts_columns INTEGER NOT NULL DEFAULT 3,
    updated_at TIMESTAMP(3) NOT NULL
);

-- host_pending_config
CREATE TABLE IF NOT EXISTS host_pending_config (
    host_id TEXT PRIMARY KEY REFERENCES hosts(id) ON DELETE CASCADE,
    docker_enabled BOOLEAN,
    compliance_enabled BOOLEAN,
    compliance_on_demand_only BOOLEAN,
    compliance_openscap_enabled BOOLEAN,
    compliance_docker_bench_enabled BOOLEAN,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- host_group_memberships
CREATE TABLE IF NOT EXISTS host_group_memberships (
    id TEXT PRIMARY KEY,
    host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    host_group_id TEXT NOT NULL REFERENCES host_groups(id) ON DELETE CASCADE,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE(host_id, host_group_id)
);

-- host_packages
CREATE TABLE IF NOT EXISTS host_packages (
    id TEXT PRIMARY KEY,
    host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    package_id TEXT NOT NULL REFERENCES packages(id) ON DELETE CASCADE,
    current_version TEXT NOT NULL,
    available_version TEXT,
    needs_update BOOLEAN NOT NULL DEFAULT false,
    is_security_update BOOLEAN NOT NULL DEFAULT false,
    last_checked TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    -- WUA (Windows Update Agent) metadata — populated for Category='Windows Update' entries only
    wua_guid            TEXT,
    wua_kb              TEXT,
    wua_severity        TEXT,
    wua_categories      JSONB,
    wua_description     TEXT,
    wua_support_url     TEXT,
    wua_revision_number INTEGER,
    wua_date_installed  TIMESTAMP(3),
    source_repository_id TEXT REFERENCES repositories(id) ON DELETE SET NULL,
    winget_id TEXT,
    winget_pinned BOOLEAN,
    winget_store_app BOOLEAN,
    wua_browse_only BOOLEAN,
    wua_update_type TEXT,
    installed_on_request BOOLEAN,
    homepage TEXT,
    deprecated BOOLEAN NOT NULL DEFAULT false,
    disabled BOOLEAN NOT NULL DEFAULT false,
    deprecation_reason TEXT,
    auto_updates BOOLEAN NOT NULL DEFAULT false,
    category TEXT,
    UNIQUE(host_id, package_id)
);

-- host_repositories
CREATE TABLE IF NOT EXISTS host_repositories (
    id TEXT PRIMARY KEY,
    host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    repository_id TEXT NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
    is_enabled BOOLEAN NOT NULL DEFAULT true,
    last_checked TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE(host_id, repository_id)
);

-- update_history
CREATE TABLE IF NOT EXISTS update_history (
    id TEXT PRIMARY KEY,
    host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    packages_count INTEGER NOT NULL,
    security_count INTEGER NOT NULL,
    total_packages INTEGER,
    payload_size_kb DOUBLE PRECISION,
    execution_time DOUBLE PRECISION,
    timestamp TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    status TEXT NOT NULL DEFAULT 'success',
    error_message TEXT,
    report_type TEXT NOT NULL DEFAULT 'full',
    sections_sent TEXT[] NOT NULL DEFAULT '{}',
    sections_unchanged TEXT[] NOT NULL DEFAULT '{}',
    agent_execution_ms INTEGER
);
-- The composite index serves the per-host Agent Activity feed. The retention
-- sweep uses idx_update_history_timestamp (created by the v1.5.0 init
-- migration) — do not add a second (timestamp) index here, update_history is
-- written on every ping and duplicate indexes cost write throughput.
CREATE INDEX IF NOT EXISTS idx_update_history_host_id_timestamp
    ON update_history (host_id, timestamp DESC);
CREATE INDEX IF NOT EXISTS idx_update_history_timestamp
    ON update_history (timestamp);

-- system_statistics
CREATE TABLE IF NOT EXISTS system_statistics (
    id TEXT PRIMARY KEY,
    unique_packages_count INTEGER NOT NULL,
    unique_security_count INTEGER NOT NULL,
    total_packages INTEGER NOT NULL,
    total_hosts INTEGER NOT NULL,
    hosts_needing_updates INTEGER NOT NULL,
    timestamp TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- user_sessions
CREATE TABLE IF NOT EXISTS user_sessions (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    refresh_token TEXT NOT NULL UNIQUE, -- SHA-256 hex of the token
    access_token_hash TEXT,
    ip_address TEXT,
    user_agent TEXT,
    device_fingerprint TEXT,
    device_id TEXT,
    last_activity TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    expires_at TIMESTAMP(3) NOT NULL,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    is_revoked BOOLEAN NOT NULL DEFAULT false,
    tfa_remember_me BOOLEAN NOT NULL DEFAULT false,
    tfa_bypass_until TIMESTAMP(3),
    login_count INTEGER NOT NULL DEFAULT 1,
    last_login_ip TEXT,
    authenticated_at TIMESTAMP(3)
);

-- user_trusted_devices: MFA "remember this device" trust tokens.
-- Decoupled from user_sessions. Server stores SHA-256(raw_token); raw token lives
-- only in the HttpOnly patchmon_device_trust cookie.
CREATE TABLE IF NOT EXISTS user_trusted_devices (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    token_hash TEXT NOT NULL UNIQUE,
    device_id TEXT,
    user_agent TEXT,
    ip_address TEXT,
    label TEXT,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    last_used_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    expires_at TIMESTAMP(3) NOT NULL,
    is_revoked BOOLEAN NOT NULL DEFAULT false
);

-- auto_enrollment_tokens
CREATE TABLE IF NOT EXISTS auto_enrollment_tokens (
    id TEXT PRIMARY KEY,
    token_name TEXT NOT NULL,
    token_key TEXT NOT NULL UNIQUE,
    token_secret TEXT NOT NULL,
    created_by_user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
    is_active BOOLEAN NOT NULL DEFAULT true,
    allowed_ip_ranges TEXT[] NOT NULL,
    max_hosts_per_day INTEGER NOT NULL DEFAULT 100,
    hosts_created_today INTEGER NOT NULL DEFAULT 0,
    last_reset_date DATE NOT NULL DEFAULT CURRENT_DATE,
    default_host_group_id TEXT REFERENCES host_groups(id) ON DELETE SET NULL,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP(3) NOT NULL,
    last_used_at TIMESTAMP(3),
    expires_at TIMESTAMP(3),
    metadata JSONB,
    scopes JSONB
);

-- docker_images
CREATE TABLE IF NOT EXISTS docker_images (
    id TEXT PRIMARY KEY,
    repository TEXT NOT NULL,
    tag TEXT NOT NULL DEFAULT 'latest',
    image_id TEXT NOT NULL,
    digest TEXT,
    size_bytes BIGINT,
    source TEXT NOT NULL DEFAULT 'docker-hub',
    created_at TIMESTAMP(3) NOT NULL,
    last_pulled TIMESTAMP(3),
    last_checked TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP(3) NOT NULL,
    UNIQUE(repository, tag, image_id)
);

-- docker_containers
CREATE TABLE IF NOT EXISTS docker_containers (
    id TEXT PRIMARY KEY,
    host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    container_id TEXT NOT NULL,
    name TEXT NOT NULL,
    image_id TEXT REFERENCES docker_images(id) ON DELETE SET NULL,
    image_name TEXT NOT NULL,
    image_tag TEXT NOT NULL DEFAULT 'latest',
    status TEXT NOT NULL,
    state TEXT,
    ports JSONB,
    labels JSONB,
    created_at TIMESTAMP(3) NOT NULL,
    started_at TIMESTAMP(3),
    updated_at TIMESTAMP(3) NOT NULL,
    last_checked TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    image_stale BOOLEAN NOT NULL DEFAULT false,
    restart_count INTEGER NOT NULL DEFAULT 0,
    image_digest TEXT,
    UNIQUE(host_id, container_id)
);

-- docker_host_images
CREATE TABLE IF NOT EXISTS docker_host_images (
    host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    image_id TEXT NOT NULL REFERENCES docker_images(id) ON DELETE CASCADE,
    last_seen TIMESTAMP(3) NOT NULL,
    PRIMARY KEY(host_id, image_id)
);

-- docker_image_checks
CREATE TABLE IF NOT EXISTS docker_image_checks (
    id TEXT PRIMARY KEY,
    host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    image_id TEXT NOT NULL REFERENCES docker_images(id) ON DELETE CASCADE,
    status TEXT NOT NULL,
    local_digest TEXT,
    remote_digest TEXT,
    registry TEXT,
    reason TEXT,
    checked_at TIMESTAMP(3) NOT NULL,
    first_seen_update_at TIMESTAMP(3),
    updated_at TIMESTAMP(3) NOT NULL,
    UNIQUE(host_id, image_id)
);

-- docker_image_updates
CREATE TABLE IF NOT EXISTS docker_image_updates (
    id TEXT PRIMARY KEY,
    image_id TEXT NOT NULL REFERENCES docker_images(id) ON DELETE CASCADE,
    current_tag TEXT NOT NULL,
    available_tag TEXT NOT NULL,
    is_security_update BOOLEAN NOT NULL DEFAULT false,
    severity TEXT,
    changelog_url TEXT,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP(3) NOT NULL,
    UNIQUE(image_id, available_tag)
);

-- docker_volumes
CREATE TABLE IF NOT EXISTS docker_volumes (
    id TEXT PRIMARY KEY,
    host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    volume_id TEXT NOT NULL,
    name TEXT NOT NULL,
    driver TEXT NOT NULL,
    mountpoint TEXT,
    renderer TEXT,
    scope TEXT NOT NULL DEFAULT 'local',
    labels JSONB,
    options JSONB,
    size_bytes BIGINT,
    ref_count INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMP(3) NOT NULL,
    updated_at TIMESTAMP(3) NOT NULL,
    last_checked TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE(host_id, volume_id)
);

-- docker_networks
CREATE TABLE IF NOT EXISTS docker_networks (
    id TEXT PRIMARY KEY,
    host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    network_id TEXT NOT NULL,
    name TEXT NOT NULL,
    driver TEXT NOT NULL,
    scope TEXT NOT NULL DEFAULT 'local',
    ipv6_enabled BOOLEAN NOT NULL DEFAULT false,
    internal BOOLEAN NOT NULL DEFAULT false,
    attachable BOOLEAN NOT NULL DEFAULT true,
    ingress BOOLEAN NOT NULL DEFAULT false,
    config_only BOOLEAN NOT NULL DEFAULT false,
    labels JSONB,
    ipam JSONB,
    container_count INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMP(3),
    updated_at TIMESTAMP(3) NOT NULL,
    last_checked TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE(host_id, network_id)
);

-- job_history
CREATE TABLE IF NOT EXISTS job_history (
    id TEXT PRIMARY KEY,
    job_id TEXT NOT NULL,
    queue_name TEXT NOT NULL,
    job_name TEXT NOT NULL,
    host_id TEXT REFERENCES hosts(id) ON DELETE SET NULL,
    api_id TEXT,
    status TEXT NOT NULL,
    attempt_number INTEGER NOT NULL DEFAULT 1,
    error_message TEXT,
    output JSONB,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP(3) NOT NULL,
    completed_at TIMESTAMP(3)
);
CREATE INDEX IF NOT EXISTS idx_job_history_host_id_created_at
    ON job_history (host_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_job_history_job_id_created_at
    ON job_history (job_id, created_at DESC);

-- release_notes_acceptances
CREATE TABLE IF NOT EXISTS release_notes_acceptances (
    id TEXT PRIMARY KEY DEFAULT gen_random_uuid()::TEXT,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    version TEXT NOT NULL,
    accepted_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE(user_id, version)
);

-- install_state
CREATE TABLE IF NOT EXISTS install_state (
    id INTEGER PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    setup_completed_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- install_identity
CREATE TABLE IF NOT EXISTS install_identity (
    id INTEGER PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    install_id UUID NOT NULL,
    first_seen_at TIMESTAMP(3) NOT NULL,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- license_state
CREATE TABLE IF NOT EXISTS license_state (
    id INTEGER PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    revision BIGINT NOT NULL DEFAULT 0,
    source TEXT NOT NULL DEFAULT 'none',
    token TEXT,
    doc_issued_at TIMESTAMP(3),
    high_water_at TIMESTAMP(3),
    clock_high_water_at TIMESTAMP(3),
    licence_key_enc TEXT,
    licence_key_hint TEXT,
    activation_id TEXT,
    activation_token_enc TEXT,
    next_refresh_at TIMESTAMP(3),
    last_refresh_attempt_at TIMESTAMP(3),
    last_refresh_ok_at TIMESTAMP(3),
    last_refresh_error TEXT,
    refresh_failures INTEGER NOT NULL DEFAULT 0,
    refresh_blocked_reason TEXT,
    server_notices JSONB,
    env_file_mtime TIMESTAMP(3),
    trial_request_id TEXT,
    trial_request_expires_at TIMESTAMP(3),
    trial_email TEXT,
    updated_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_by_user_id TEXT,
    support_tier TEXT
);

-- license_documents
CREATE TABLE IF NOT EXISTS license_documents (
    doc_id TEXT PRIMARY KEY,
    licence_id TEXT NOT NULL,
    kid TEXT NOT NULL,
    token TEXT NOT NULL,
    source TEXT NOT NULL,
    issued_at TIMESTAMP(3) NOT NULL,
    expires_at TIMESTAMP(3) NOT NULL,
    received_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- license_seat_ledger
CREATE TABLE IF NOT EXISTS license_seat_ledger (
    machine_key TEXT PRIMARY KEY,
    first_seen_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    last_seen_at TIMESTAMP(3) NOT NULL,
    last_host_id TEXT
);

-- license_pool_usage
CREATE TABLE IF NOT EXISTS license_pool_usage (
    limit_key TEXT PRIMARY KEY,
    included INTEGER,
    used INTEGER NOT NULL,
    reset_at TIMESTAMP(3),
    reported_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- audit_logs
CREATE TABLE IF NOT EXISTS audit_logs (
    id TEXT PRIMARY KEY DEFAULT gen_random_uuid()::TEXT,
    event TEXT NOT NULL,
    user_id TEXT,
    target_user_id TEXT,
    ip_address TEXT,
    user_agent TEXT,
    request_id TEXT,
    details TEXT,
    success BOOLEAN NOT NULL DEFAULT true,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- compliance_profiles
CREATE TABLE IF NOT EXISTS compliance_profiles (
    id TEXT PRIMARY KEY DEFAULT gen_random_uuid()::TEXT,
    name TEXT NOT NULL UNIQUE,
    type TEXT NOT NULL,
    os_family TEXT,
    version TEXT,
    description TEXT,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP(3) NOT NULL
);

-- compliance_scans
CREATE TABLE IF NOT EXISTS compliance_scans (
    id TEXT PRIMARY KEY DEFAULT gen_random_uuid()::TEXT,
    host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    profile_id TEXT NOT NULL REFERENCES compliance_profiles(id) ON DELETE CASCADE,
    started_at TIMESTAMP(3) NOT NULL,
    completed_at TIMESTAMP(3),
    status TEXT NOT NULL,
    total_rules INTEGER NOT NULL DEFAULT 0,
    passed INTEGER NOT NULL DEFAULT 0,
    failed INTEGER NOT NULL DEFAULT 0,
    warnings INTEGER NOT NULL DEFAULT 0,
    skipped INTEGER NOT NULL DEFAULT 0,
    not_applicable INTEGER NOT NULL DEFAULT 0,
    score DOUBLE PRECISION,
    error_message TEXT,
    raw_output TEXT,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP(3) NOT NULL
);

-- Only one completed scan per host+profile at a time (newer replaces older)
CREATE UNIQUE INDEX IF NOT EXISTS idx_compliance_scans_host_profile_completed
ON compliance_scans (host_id, profile_id)
WHERE status = 'completed';

-- Serves the stalled-scan sweep and its matching read paths (ListActiveComplianceScans,
-- ListStalledComplianceScansWithDetails). Predicate mirrors those queries' WHERE clause
-- exactly so the partial index is provably usable; see migration 000046.
CREATE INDEX IF NOT EXISTS idx_compliance_scans_stalled
ON compliance_scans (started_at)
WHERE status = 'running' OR (completed_at IS NULL AND status != 'failed');

-- compliance_queued_scans: run_scan tasks queued for a host and not yet started
CREATE TABLE IF NOT EXISTS compliance_queued_scans (
    host_id TEXT PRIMARY KEY REFERENCES hosts(id) ON DELETE CASCADE,
    profile_type TEXT NOT NULL,
    queued_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- compliance_rules
CREATE TABLE IF NOT EXISTS compliance_rules (
    id TEXT PRIMARY KEY DEFAULT gen_random_uuid()::TEXT,
    profile_id TEXT NOT NULL REFERENCES compliance_profiles(id) ON DELETE CASCADE,
    rule_ref TEXT NOT NULL,
    title TEXT NOT NULL,
    description TEXT,
    rationale TEXT,
    severity TEXT,
    section TEXT,
    remediation TEXT,
    UNIQUE(profile_id, rule_ref)
);

-- compliance_results
CREATE TABLE IF NOT EXISTS compliance_results (
    id TEXT PRIMARY KEY DEFAULT gen_random_uuid()::TEXT,
    scan_id TEXT NOT NULL REFERENCES compliance_scans(id) ON DELETE CASCADE,
    rule_id TEXT NOT NULL REFERENCES compliance_rules(id) ON DELETE CASCADE,
    status TEXT NOT NULL,
    finding TEXT,
    actual TEXT,
    expected TEXT,
    remediation TEXT,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE(scan_id, rule_id)
);

-- alerts
CREATE TABLE IF NOT EXISTS alerts (
    id TEXT PRIMARY KEY DEFAULT gen_random_uuid()::TEXT,
    type TEXT NOT NULL,
    severity TEXT NOT NULL,
    title TEXT NOT NULL,
    message TEXT NOT NULL,
    metadata JSONB,
    is_active BOOLEAN NOT NULL DEFAULT true,
    assigned_to_user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
    resolved_at TIMESTAMP(3),
    resolved_by_user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP(3) NOT NULL
);

-- alert_history
CREATE TABLE IF NOT EXISTS alert_history (
    id TEXT PRIMARY KEY DEFAULT gen_random_uuid()::TEXT,
    alert_id TEXT NOT NULL REFERENCES alerts(id) ON DELETE CASCADE,
    user_id TEXT REFERENCES users(id) ON DELETE CASCADE,
    action TEXT NOT NULL,
    metadata JSONB,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- alert_actions
CREATE TABLE IF NOT EXISTS alert_actions (
    id TEXT PRIMARY KEY DEFAULT gen_random_uuid()::TEXT,
    name TEXT NOT NULL UNIQUE,
    display_name TEXT NOT NULL,
    description TEXT,
    is_state_action BOOLEAN NOT NULL DEFAULT false,
    severity_override TEXT,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP(3) NOT NULL
);

-- patch_policies
CREATE TABLE IF NOT EXISTS patch_policies (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    description TEXT,
    patch_delay_type TEXT NOT NULL,
    delay_minutes INTEGER,
    fixed_time_utc TEXT,
    timezone TEXT,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP(3) NOT NULL
);

-- patch_policy_assignments
CREATE TABLE IF NOT EXISTS patch_policy_assignments (
    id TEXT PRIMARY KEY,
    patch_policy_id TEXT NOT NULL REFERENCES patch_policies(id) ON DELETE CASCADE,
    target_type TEXT NOT NULL,
    target_id TEXT NOT NULL,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP(3) NOT NULL
);

-- patch_policy_exclusions
CREATE TABLE IF NOT EXISTS patch_policy_exclusions (
    id TEXT PRIMARY KEY,
    patch_policy_id TEXT NOT NULL REFERENCES patch_policies(id) ON DELETE CASCADE,
    host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP(3) NOT NULL
);

-- patch_runs
CREATE TABLE IF NOT EXISTS patch_batches (
    id TEXT PRIMARY KEY,
    created_by_user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
    max_concurrent INTEGER NOT NULL CHECK (max_concurrent BETWEEN 1 AND 50),
    stagger_seconds INTEGER NOT NULL DEFAULT 0 CHECK (stagger_seconds BETWEEN 0 AND 3600),
    reserved_slots INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS patch_runs (
    id TEXT PRIMARY KEY,
    host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    job_id TEXT NOT NULL,
    patch_type TEXT NOT NULL,
    package_name TEXT,
    package_names JSONB,
    status TEXT NOT NULL,
    shell_output TEXT NOT NULL DEFAULT '',
    error_message TEXT,
    started_at TIMESTAMP(3),
    completed_at TIMESTAMP(3),
    scheduled_at TIMESTAMP(3),
    triggered_by_user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
    approved_by_user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
    dry_run BOOLEAN NOT NULL DEFAULT false,
    packages_affected JSONB,
    policy_id TEXT REFERENCES patch_policies(id) ON DELETE SET NULL,
    policy_name TEXT,
    policy_snapshot JSONB,
    validation_run_id TEXT REFERENCES patch_runs(id) ON DELETE SET NULL,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP(3) NOT NULL,
    reboot_required BOOLEAN,
    windows_include_updates BOOLEAN,
    windows_include_apps BOOLEAN,
    macos_scope JSONB,
    reboot_policy TEXT NOT NULL DEFAULT 'never' CHECK (reboot_policy IN ('never', 'if_required', 'always')),
    batch_id TEXT REFERENCES patch_batches(id) ON DELETE SET NULL,
    dispatch_deadline TIMESTAMP(3),
    run_options JSONB
);

CREATE INDEX IF NOT EXISTS patch_runs_batch_status
    ON patch_runs (batch_id, status) WHERE batch_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS patch_runs_validation_run_id
    ON patch_runs (validation_run_id, created_at DESC, id DESC) WHERE validation_run_id IS NOT NULL;

CREATE UNIQUE INDEX IF NOT EXISTS patch_runs_one_active_per_host
    ON patch_runs (host_id)
    WHERE status IN ('queued', 'pending_validation', 'running');

-- patch_run_items
CREATE TABLE IF NOT EXISTS patch_run_items (
    id TEXT PRIMARY KEY,
    patch_run_id TEXT NOT NULL REFERENCES patch_runs(id) ON DELETE CASCADE,
    host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    kind TEXT NOT NULL CHECK (kind IN ('wua', 'winget', 'softwareupdate')),
    identifier TEXT NOT NULL,
    revision_number INTEGER,
    title TEXT NOT NULL,
    kb TEXT,
    status TEXT NOT NULL CHECK (status IN ('pending', 'would_install', 'not_applicable', 'installed',
        'installed_with_errors', 'installed_pending_reboot', 'already_installed', 'failed', 'aborted', 'skipped', 'confirmed')),
    result_code INTEGER,
    hresult TEXT,
    exit_code BIGINT,
    reboot_required BOOLEAN NOT NULL DEFAULT false,
    download_bytes BIGINT,
    message TEXT,
    started_at TIMESTAMP(3),
    completed_at TIMESTAMP(3),
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE (patch_run_id, kind, identifier)
);
CREATE INDEX IF NOT EXISTS idx_patch_run_items_host_identifier ON patch_run_items (host_id, identifier);
ALTER TABLE patch_run_items ADD COLUMN IF NOT EXISTS version TEXT;

-- alert_config
CREATE TABLE IF NOT EXISTS alert_config (
    id TEXT PRIMARY KEY DEFAULT gen_random_uuid()::TEXT,
    alert_type TEXT NOT NULL UNIQUE,
    is_enabled BOOLEAN NOT NULL DEFAULT true,
    default_severity TEXT NOT NULL DEFAULT 'informational',
    auto_assign_enabled BOOLEAN NOT NULL DEFAULT false,
    auto_assign_user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
    auto_assign_rule TEXT,
    auto_assign_conditions JSONB,
    retention_days INTEGER,
    auto_resolve_after_days INTEGER,
    cleanup_resolved_only BOOLEAN NOT NULL DEFAULT true,
    notification_enabled BOOLEAN NOT NULL DEFAULT true,
    escalation_enabled BOOLEAN NOT NULL DEFAULT false,
    escalation_after_hours INTEGER,
    alert_delay_seconds INTEGER,
    metadata JSONB,
    category TEXT NOT NULL DEFAULT 'general',
    check_interval_minutes INTEGER,
    reminder_interval_hours INTEGER,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP(3) NOT NULL
);

-- notification_destinations
CREATE TABLE IF NOT EXISTS notification_destinations (
    id TEXT PRIMARY KEY DEFAULT gen_random_uuid()::TEXT,
    channel_type TEXT NOT NULL,
    display_name TEXT NOT NULL,
    config_encrypted TEXT NOT NULL DEFAULT '',
    enabled BOOLEAN NOT NULL DEFAULT true,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- notification_routes
CREATE TABLE IF NOT EXISTS notification_routes (
    id TEXT PRIMARY KEY DEFAULT gen_random_uuid()::TEXT,
    destination_id TEXT NOT NULL REFERENCES notification_destinations(id) ON DELETE CASCADE,
    event_types JSONB NOT NULL DEFAULT '["*"]'::jsonb,
    min_severity TEXT NOT NULL DEFAULT 'informational',
    host_group_ids JSONB NOT NULL DEFAULT '[]'::jsonb,
    host_ids JSONB NOT NULL DEFAULT '[]'::jsonb,
    match_rules JSONB,
    enabled BOOLEAN NOT NULL DEFAULT true,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- notification_delivery_log
CREATE TABLE IF NOT EXISTS notification_delivery_log (
    id TEXT PRIMARY KEY DEFAULT gen_random_uuid()::TEXT,
    event_fingerprint TEXT NOT NULL,
    reference_type TEXT NOT NULL DEFAULT '',
    reference_id TEXT NOT NULL DEFAULT '',
    destination_id TEXT NOT NULL REFERENCES notification_destinations(id) ON DELETE CASCADE,
    event_type TEXT NOT NULL,
    status TEXT NOT NULL,
    error_message TEXT,
    attempt_count INTEGER NOT NULL DEFAULT 1,
    provider_message_id TEXT,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- scheduled_reports
CREATE TABLE IF NOT EXISTS scheduled_reports (
    id TEXT PRIMARY KEY DEFAULT gen_random_uuid()::TEXT,
    name TEXT NOT NULL,
    cron_expr TEXT NOT NULL DEFAULT '0 8 * * *',
    enabled BOOLEAN NOT NULL DEFAULT true,
    definition JSONB NOT NULL DEFAULT '{}'::jsonb,
    destination_ids JSONB NOT NULL DEFAULT '[]'::jsonb,
    timezone TEXT NOT NULL DEFAULT 'UTC',
    next_run_at TIMESTAMP(3),
    last_run_at TIMESTAMP(3),
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- scheduled_report_runs
CREATE TABLE IF NOT EXISTS scheduled_report_runs (
    id TEXT PRIMARY KEY DEFAULT gen_random_uuid()::TEXT,
    scheduled_report_id TEXT NOT NULL REFERENCES scheduled_reports(id) ON DELETE CASCADE,
    run_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    status TEXT NOT NULL,
    error_message TEXT,
    summary_hash TEXT,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- mv_package_stats — materialised view of per-package install / update /
-- security counters. Refreshed CONCURRENTLY by the asynq scheduler every
-- couple of minutes (see TypePackageStatsRefresh). Declared here so sqlc
-- can resolve column references in queries that join against it; the
-- authoritative definition lives in
-- migrations/000041_v2-1-0_release.up.sql.
CREATE MATERIALIZED VIEW IF NOT EXISTS mv_package_stats AS
SELECT
    hp.package_id,
    COUNT(*)::int                                                                  AS total_installs,
    COUNT(*) FILTER (WHERE hp.needs_update)::int                                   AS updates_needed,
    COUNT(*) FILTER (WHERE hp.needs_update AND hp.is_security_update)::int         AS security_updates
FROM host_packages hp
GROUP BY hp.package_id;
CREATE UNIQUE INDEX IF NOT EXISTS mv_package_stats_pkey ON mv_package_stats (package_id);

-- MCP (migrations 000089-000093)
CREATE TABLE IF NOT EXISTS mcp_oauth_grants (
 id TEXT PRIMARY KEY,
 user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 client_id TEXT NOT NULL,
 resource TEXT NOT NULL,
 scopes JSONB NOT NULL,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 expires_at TIMESTAMPTZ NOT NULL,
 revoked_at TIMESTAMPTZ,
 last_used_at TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS mcp_oauth_grants_user ON mcp_oauth_grants(user_id);
CREATE INDEX IF NOT EXISTS mcp_oauth_grants_expiry ON mcp_oauth_grants(expires_at);
CREATE TABLE IF NOT EXISTS mcp_oauth_sessions (
 kind TEXT NOT NULL CONSTRAINT mcp_oauth_sessions_kind_check CHECK (kind IN ('code','pkce','access','refresh')),
 signature TEXT NOT NULL,
 grant_id TEXT NOT NULL REFERENCES mcp_oauth_grants(id) ON DELETE CASCADE,
 request JSONB NOT NULL,
 active BOOLEAN NOT NULL DEFAULT true,
 expires_at TIMESTAMPTZ NOT NULL,
 PRIMARY KEY(kind,signature)
);
CREATE INDEX IF NOT EXISTS mcp_oauth_sessions_grant ON mcp_oauth_sessions(grant_id);
CREATE TABLE IF NOT EXISTS mcp_oauth_consents (
 id TEXT PRIMARY KEY,
 user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 session_id TEXT NOT NULL,
 request_query TEXT NOT NULL,
 expires_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS mcp_oauth_consents_expiry ON mcp_oauth_consents(expires_at);
CREATE TABLE IF NOT EXISTS mcp_oauth_clients (
 id TEXT PRIMARY KEY,
 name TEXT NOT NULL,
 redirect_uris JSONB NOT NULL,
 enabled BOOLEAN NOT NULL DEFAULT true,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 source TEXT NOT NULL DEFAULT 'database' CONSTRAINT mcp_oauth_clients_source_check CHECK (source IN ('database','metadata_document')),
 metadata_fetched_at TIMESTAMPTZ,
 metadata_expires_at TIMESTAMPTZ
);
CREATE TABLE IF NOT EXISTS mcp_oauth_activity (
 id BIGSERIAL PRIMARY KEY,
 user_id TEXT NOT NULL,
 client_id TEXT NOT NULL,
 tool TEXT NOT NULL,
 allowed BOOLEAN NOT NULL,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS mcp_oauth_activity_time ON mcp_oauth_activity(created_at);
CREATE TABLE IF NOT EXISTS mcp_patch_requests (
 id TEXT PRIMARY KEY,
 user_id TEXT NOT NULL,
 client_id TEXT NOT NULL,
 grant_id TEXT NOT NULL,
 host_id TEXT NOT NULL,
 package_names JSONB NOT NULL,
 snapshot JSONB NOT NULL,
 run_id TEXT NOT NULL UNIQUE,
 state TEXT NOT NULL DEFAULT 'preview' CHECK (state IN ('preview','submitting','submitted','failed')),
 result JSONB,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 expires_at TIMESTAMPTZ NOT NULL DEFAULT now()+interval '10 minutes',
 updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS mcp_patch_requests_owner ON mcp_patch_requests(user_id,client_id,created_at);
CREATE INDEX IF NOT EXISTS mcp_patch_requests_updated ON mcp_patch_requests(updated_at);
CREATE TABLE IF NOT EXISTS mcp_settings (
 id SMALLINT PRIMARY KEY DEFAULT 1 CONSTRAINT mcp_settings_single_row CHECK (id = 1),
 enabled BOOLEAN NOT NULL DEFAULT false,
 patching_write_enabled BOOLEAN NOT NULL DEFAULT false,
 updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 updated_by TEXT
);
CREATE TABLE IF NOT EXISTS mcp_oauth_audit (
 id BIGSERIAL PRIMARY KEY,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 user_id TEXT,
 actor_id TEXT,
 client_id TEXT,
 event TEXT NOT NULL,
 detail TEXT NOT NULL DEFAULT '',
 ip TEXT
);
CREATE INDEX IF NOT EXISTS mcp_oauth_audit_time ON mcp_oauth_audit(created_at);

-- CVE threat map (EE migration 000005)
CREATE TABLE IF NOT EXISTS vuln_inventories (
    host_id TEXT PRIMARY KEY REFERENCES hosts(id) ON DELETE CASCADE,
    collected_at TIMESTAMPTZ NOT NULL,
    received_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    agent_version TEXT NOT NULL DEFAULT '',
    inventory JSONB NOT NULL
);

CREATE TABLE IF NOT EXISTS vuln_scans (
    id TEXT PRIMARY KEY,
    host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    trigger TEXT NOT NULL DEFAULT 'agent',
    status TEXT NOT NULL,
    started_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    finished_at TIMESTAMPTZ,
    items_total INTEGER NOT NULL DEFAULT 0,
    items_sent INTEGER NOT NULL DEFAULT 0,
    cache_hits INTEGER NOT NULL DEFAULT 0,
    cves_found INTEGER NOT NULL DEFAULT 0,
    error TEXT
);
CREATE INDEX IF NOT EXISTS vuln_scans_host_started_idx ON vuln_scans (host_id, started_at DESC);
CREATE INDEX IF NOT EXISTS vuln_scans_started_idx ON vuln_scans (started_at DESC);

CREATE TABLE IF NOT EXISTS vuln_scan_requests (
    host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    day DATE NOT NULL,
    count INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (host_id, day)
);

CREATE TABLE IF NOT EXISTS vuln_match_cache (
    item_key TEXT PRIMARY KEY,
    kind TEXT NOT NULL,
    status TEXT NOT NULL,
    hits JSONB NOT NULL,
    total INTEGER NOT NULL DEFAULT 0,
    fetched_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS vuln_match_cache_fetched_idx ON vuln_match_cache (fetched_at);

CREATE TABLE IF NOT EXISTS vuln_cves (
    id TEXT PRIMARY KEY,
    severity TEXT NOT NULL DEFAULT 'unknown',
    cvss REAL,
    cvss_vector TEXT,
    epss REAL,
    epss_percentile REAL,
    kev BOOLEAN NOT NULL DEFAULT FALSE,
    kev_ransomware BOOLEAN NOT NULL DEFAULT FALSE,
    has_exploit BOOLEAN NOT NULL DEFAULT FALSE,
    remote BOOLEAN NOT NULL DEFAULT FALSE,
    published TIMESTAMPTZ,
    summary TEXT,
    doc JSONB NOT NULL,
    full_doc JSONB,
    full_fetched_at TIMESTAMPTZ,
    fetched_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    rejected BOOLEAN NOT NULL DEFAULT FALSE,
    exploit_sources TEXT[],
    fixed_in_count INTEGER,
    windows_fixes_count INTEGER
);

CREATE TABLE IF NOT EXISTS host_vulnerabilities (
    host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    cve_id TEXT NOT NULL,
    package_name TEXT NOT NULL,
    source_package TEXT NOT NULL DEFAULT '',
    installed_version TEXT NOT NULL DEFAULT '',
    fixed_version TEXT,
    candidate_version TEXT,
    source TEXT NOT NULL,
    status TEXT NOT NULL,
    exposed BOOLEAN NOT NULL DEFAULT FALSE,
    first_seen TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_seen TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (host_id, cve_id, package_name)
);
CREATE INDEX IF NOT EXISTS host_vulnerabilities_cve_idx ON host_vulnerabilities (cve_id);

CREATE TABLE IF NOT EXISTS host_security_findings (
    host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    kind TEXT NOT NULL,
    ref TEXT NOT NULL,
    severity TEXT NOT NULL,
    title TEXT NOT NULL,
    detail TEXT NOT NULL DEFAULT '',
    data JSONB,
    first_seen TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_seen TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (host_id, kind, ref)
);
CREATE INDEX IF NOT EXISTS host_security_findings_kind_idx ON host_security_findings (kind);

CREATE TABLE IF NOT EXISTS vuln_host_state (
    host_id TEXT PRIMARY KEY REFERENCES hosts(id) ON DELETE CASCADE,
    risk REAL NOT NULL DEFAULT 0,
    cves INTEGER NOT NULL DEFAULT 0,
    critical INTEGER NOT NULL DEFAULT 0,
    high INTEGER NOT NULL DEFAULT 0,
    medium INTEGER NOT NULL DEFAULT 0,
    low INTEGER NOT NULL DEFAULT 0,
    kev INTEGER NOT NULL DEFAULT 0,
    fixable INTEGER NOT NULL DEFAULT 0,
    no_fix INTEGER NOT NULL DEFAULT 0,
    reboot INTEGER NOT NULL DEFAULT 0,
    exposed BOOLEAN NOT NULL DEFAULT FALSE,
    firewall_backend TEXT NOT NULL DEFAULT 'none',
    firewall_active BOOLEAN NOT NULL DEFAULT FALSE,
    reboot_required BOOLEAN NOT NULL DEFAULT FALSE,
    findings INTEGER NOT NULL DEFAULT 0,
    kernel_running TEXT NOT NULL DEFAULT '',
    kernel_candidate TEXT NOT NULL DEFAULT '',
    kernel_cves_running INTEGER NOT NULL DEFAULT 0,
    kernel_cves_candidate INTEGER NOT NULL DEFAULT 0,
    last_scan_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS vuln_risk_history (
    day DATE NOT NULL,
    host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    risk REAL NOT NULL,
    critical INTEGER NOT NULL DEFAULT 0,
    high INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (day, host_id)
);

-- CVE threat map (EE migration 000006)
ALTER TABLE vuln_host_state ADD COLUMN IF NOT EXISTS unconfirmed INTEGER NOT NULL DEFAULT 0;
ALTER TABLE vuln_match_cache ADD COLUMN IF NOT EXISTS truncated BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE vuln_scans ADD COLUMN IF NOT EXISTS items_unanswered INTEGER NOT NULL DEFAULT 0;

CREATE TABLE IF NOT EXISTS vuln_manual_requests (
    host_id TEXT PRIMARY KEY REFERENCES hosts(id) ON DELETE CASCADE,
    requested_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- CVE threat map (EE migration 000007)
ALTER TABLE vuln_scans ADD COLUMN IF NOT EXISTS touched_at TIMESTAMPTZ;
ALTER TABLE vuln_scans ADD COLUMN IF NOT EXISTS running_since TIMESTAMPTZ;
ALTER TABLE vuln_host_state ADD COLUMN IF NOT EXISTS matched_at TIMESTAMPTZ;

CREATE TABLE IF NOT EXISTS vuln_lookup_log (
    id BIGSERIAL PRIMARY KEY,
    cve_id TEXT NOT NULL,
    fetched_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS vuln_lookup_log_fetched_idx ON vuln_lookup_log (fetched_at);

CREATE TABLE IF NOT EXISTS vuln_feed_state (
    id SMALLINT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    cursor TEXT,
    next_poll_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    status TEXT NOT NULL DEFAULT 'new',
    stopped_licence TEXT,
    failures INTEGER NOT NULL DEFAULT 0,
    last_error TEXT,
    last_polled_at TIMESTAMPTZ,
    last_success_at TIMESTAMPTZ,
    resync_active BOOLEAN NOT NULL DEFAULT FALSE,
    resync_after TEXT NOT NULL DEFAULT '',
    resync_cursor TEXT,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
ALTER TABLE host_vulnerabilities DROP CONSTRAINT IF EXISTS host_vulnerabilities_pkey;
ALTER TABLE host_vulnerabilities ADD CONSTRAINT host_vulnerabilities_pkey PRIMARY KEY (host_id, cve_id, package_name, source_package);

CREATE TABLE IF NOT EXISTS host_reboots (
    id TEXT PRIMARY KEY,
    host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    status TEXT NOT NULL CHECK (status IN ('queued', 'sent', 'rebooting', 'completed', 'failed', 'refused', 'timed_out', 'cancelled')),
    source TEXT NOT NULL CHECK (source IN ('manual', 'patch_run', 'policy')),
    patch_run_id TEXT REFERENCES patch_runs(id) ON DELETE SET NULL,
    requested_by_user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
    delay_seconds INTEGER NOT NULL DEFAULT 0 CHECK (delay_seconds BETWEEN 0 AND 3600),
    scheduled_at TIMESTAMP(3),
    sent_at TIMESTAMP(3),
    rebooting_at TIMESTAMP(3),
    completed_at TIMESTAMP(3),
    boot_time_before TIMESTAMPTZ,
    boot_time_after TIMESTAMPTZ,
    error_message TEXT,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE UNIQUE INDEX IF NOT EXISTS host_reboots_one_active_per_host
    ON host_reboots (host_id) WHERE status IN ('queued', 'sent', 'rebooting');

CREATE INDEX IF NOT EXISTS host_reboots_host_created
    ON host_reboots (host_id, created_at DESC);

CREATE TABLE IF NOT EXISTS policies (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    description TEXT,
    priority INTEGER NOT NULL DEFAULT 100,
    is_default BOOLEAN NOT NULL DEFAULT false,
    settings JSONB NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(settings) = 'object'),
    CONSTRAINT policies_vuln_scanning_boolean CHECK (jsonb_typeof(settings -> 'integrations' -> 'vuln_scanning_enabled') IS NULL
        OR jsonb_typeof(settings -> 'integrations' -> 'vuln_scanning_enabled') = 'boolean'),
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE UNIQUE INDEX IF NOT EXISTS policies_one_default ON policies ((true)) WHERE is_default;
CREATE INDEX IF NOT EXISTS policies_priority_created ON policies (priority, created_at, id);

CREATE TABLE IF NOT EXISTS policy_assignments (
    id TEXT PRIMARY KEY DEFAULT gen_random_uuid()::TEXT,
    policy_id TEXT NOT NULL REFERENCES policies(id) ON DELETE CASCADE,
    target_type TEXT NOT NULL CHECK (target_type IN ('group', 'host')),
    target_id TEXT NOT NULL,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE (target_type, target_id, policy_id)
);

CREATE INDEX IF NOT EXISTS policy_assignments_policy ON policy_assignments (policy_id);

CREATE TABLE IF NOT EXISTS host_policy_overrides (
    host_id TEXT PRIMARY KEY REFERENCES hosts(id) ON DELETE CASCADE,
    settings JSONB NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(settings) = 'object'),
    CONSTRAINT host_policy_overrides_vuln_scanning_boolean CHECK (jsonb_typeof(settings -> 'integrations' -> 'vuln_scanning_enabled') IS NULL
        OR jsonb_typeof(settings -> 'integrations' -> 'vuln_scanning_enabled') = 'boolean'),
    legacy_copy BOOLEAN NOT NULL DEFAULT false,
    updated_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS coordination_rules (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('max_concurrent', 'mutually_exclusive', 'after')),
    limit_count INTEGER CHECK (limit_count >= 1),
    reboots_only BOOLEAN NOT NULL DEFAULT false,
    wait_minutes INTEGER CHECK (wait_minutes >= 0),
    enabled BOOLEAN NOT NULL DEFAULT true,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS coordination_rule_targets (
    id TEXT PRIMARY KEY DEFAULT gen_random_uuid()::TEXT,
    rule_id TEXT NOT NULL REFERENCES coordination_rules(id) ON DELETE CASCADE,
    target_type TEXT NOT NULL CHECK (target_type IN ('group', 'host')),
    target_id TEXT NOT NULL,
    role TEXT NOT NULL DEFAULT 'member' CHECK (role IN ('member', 'predecessor')),
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE (rule_id, target_type, target_id, role)
);

CREATE INDEX IF NOT EXISTS coordination_rule_targets_target ON coordination_rule_targets (target_type, target_id);

CREATE TABLE IF NOT EXISTS rollout_rings (
    id TEXT PRIMARY KEY,
    policy_id TEXT NOT NULL REFERENCES policies(id) ON DELETE CASCADE,
    ordinal INTEGER NOT NULL CHECK (ordinal >= 1),
    soak_minutes INTEGER NOT NULL DEFAULT 0 CHECK (soak_minutes >= 0),
    wait_minutes INTEGER CHECK (wait_minutes >= 0),
    targets JSONB NOT NULL DEFAULT '[]'::jsonb,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE (policy_id, ordinal)
);

CREATE TABLE IF NOT EXISTS rollouts (
    id TEXT PRIMARY KEY,
    policy_id TEXT REFERENCES policies(id) ON DELETE SET NULL,
    policy_name TEXT NOT NULL DEFAULT '',
    trigger_ref TEXT,
    status TEXT NOT NULL CHECK (status IN ('running', 'soaking', 'halted', 'completed', 'cancelled')),
    current_ring INTEGER NOT NULL DEFAULT 1,
    package_set JSONB,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    completed_at TIMESTAMP(3)
);

CREATE INDEX IF NOT EXISTS rollouts_policy_created ON rollouts (policy_id, created_at DESC);
CREATE INDEX IF NOT EXISTS rollouts_active ON rollouts (status) WHERE status IN ('running', 'soaking', 'halted');

CREATE TABLE IF NOT EXISTS rollout_ring_hosts (
    id TEXT PRIMARY KEY,
    rollout_id TEXT NOT NULL REFERENCES rollouts(id) ON DELETE CASCADE,
    ring_ordinal INTEGER NOT NULL,
    ring_id TEXT REFERENCES rollout_rings(id) ON DELETE SET NULL,
    host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    status TEXT NOT NULL CHECK (status IN ('pending', 'running', 'succeeded', 'failed', 'skipped')),
    patch_run_id TEXT,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE (rollout_id, host_id)
);

CREATE INDEX IF NOT EXISTS rollout_ring_hosts_ring ON rollout_ring_hosts (rollout_id, ring_ordinal, status);
CREATE INDEX IF NOT EXISTS rollout_ring_hosts_patch_run ON rollout_ring_hosts (patch_run_id) WHERE patch_run_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS rollout_events (
    id TEXT PRIMARY KEY,
    rollout_id TEXT NOT NULL REFERENCES rollouts(id) ON DELETE CASCADE,
    event TEXT NOT NULL,
    host_id TEXT REFERENCES hosts(id) ON DELETE SET NULL,
    user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
    detail JSONB,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS rollout_events_rollout_created ON rollout_events (rollout_id, created_at);

ALTER TABLE rollouts ADD COLUMN IF NOT EXISTS trigger TEXT;
ALTER TABLE rollouts ADD COLUMN IF NOT EXISTS fire_at TIMESTAMP(3);
ALTER TABLE rollouts ADD COLUMN IF NOT EXISTS ring_started_at TIMESTAMP(3);
ALTER TABLE rollouts ADD COLUMN IF NOT EXISTS soak_until TIMESTAMP(3);
ALTER TABLE rollouts ADD COLUMN IF NOT EXISTS halted_reason TEXT;
CREATE UNIQUE INDEX IF NOT EXISTS rollouts_one_active_per_policy ON rollouts (policy_id) WHERE status IN ('running', 'soaking', 'halted');
ALTER TABLE rollout_ring_hosts ADD COLUMN IF NOT EXISTS claimed_at TIMESTAMP(3);
ALTER TABLE rollout_ring_hosts ADD COLUMN IF NOT EXISTS platform TEXT;
ALTER TABLE rollout_ring_hosts ADD COLUMN IF NOT EXISTS planned JSONB;
ALTER TABLE rollout_ring_hosts ADD COLUMN IF NOT EXISTS detail TEXT;
ALTER TABLE rollout_ring_hosts ADD COLUMN IF NOT EXISTS waiting_reason TEXT;
ALTER TABLE patch_runs ADD COLUMN IF NOT EXISTS package_versions JSONB;
ALTER TABLE rollouts ADD COLUMN IF NOT EXISTS rings JSONB;
ALTER TABLE rollouts ADD COLUMN IF NOT EXISTS ring_window_at TIMESTAMP(3);
ALTER TABLE hosts ADD COLUMN IF NOT EXISTS vuln_scan_enabled_at TIMESTAMPTZ;
ALTER TABLE host_pending_config ADD COLUMN IF NOT EXISTS apply_requested_at TIMESTAMPTZ;
ALTER TABLE host_pending_config ADD COLUMN IF NOT EXISTS apply_snapshot JSONB;
ALTER TABLE hosts ADD COLUMN IF NOT EXISTS integrations_reapply_at TIMESTAMPTZ;
CREATE INDEX IF NOT EXISTS patch_runs_completed_recent ON patch_runs (completed_at, host_id) WHERE status = 'completed' AND NOT dry_run;
CREATE INDEX IF NOT EXISTS patch_runs_host_last_completed ON patch_runs (host_id, completed_at DESC) WHERE status = 'completed' AND NOT dry_run;
ALTER TABLE patch_runs ADD COLUMN IF NOT EXISTS approval_required_by_policy BOOLEAN;
ALTER TABLE patch_runs ADD COLUMN IF NOT EXISTS requested_by_user_id_snapshot TEXT;
ALTER TABLE patch_runs ADD COLUMN IF NOT EXISTS requested_by_username_snapshot TEXT;
ALTER TABLE coordination_rules ADD COLUMN IF NOT EXISTS cycle_warning BOOLEAN;
ALTER TABLE rollouts ADD COLUMN IF NOT EXISTS ring_requested_by TEXT REFERENCES users(id) ON DELETE SET NULL;
ALTER TABLE host_reboots ADD COLUMN IF NOT EXISTS reason TEXT;
ALTER TABLE host_reboots ADD COLUMN IF NOT EXISTS cancel_requested_at TIMESTAMPTZ;
ALTER TABLE hosts ADD COLUMN IF NOT EXISTS report_rejected_at TIMESTAMP(3);
ALTER TABLE hosts ADD COLUMN IF NOT EXISTS report_rejected_reason TEXT;
ALTER TABLE hosts ADD COLUMN IF NOT EXISTS report_rejected_message TEXT;
ALTER TABLE patch_runs ADD COLUMN IF NOT EXISTS failure_cause TEXT;
ALTER TABLE patch_runs ADD COLUMN IF NOT EXISTS failure_evidence TEXT;
ALTER TABLE patch_runs ADD COLUMN IF NOT EXISTS declined_by_user_id TEXT REFERENCES users(id) ON DELETE SET NULL;
ALTER TABLE patch_runs ADD COLUMN IF NOT EXISTS declined_at TIMESTAMP(3);
ALTER TABLE patch_runs ADD COLUMN IF NOT EXISTS decline_reason TEXT;
ALTER TABLE patch_runs ADD COLUMN IF NOT EXISTS retried_as_run_id TEXT REFERENCES patch_runs(id) ON DELETE SET NULL;
CREATE INDEX IF NOT EXISTS patch_runs_retried_as_run_id
    ON patch_runs (retried_as_run_id) WHERE retried_as_run_id IS NOT NULL;
ALTER TABLE patch_runs ADD COLUMN IF NOT EXISTS agent_end_pending BOOLEAN NOT NULL DEFAULT false;
CREATE INDEX IF NOT EXISTS patch_runs_agent_end_pending ON patch_runs (host_id) WHERE agent_end_pending;

CREATE TABLE IF NOT EXISTS policy_fires (
    policy_id TEXT NOT NULL REFERENCES policies(id) ON DELETE CASCADE,
    fire_at TIMESTAMP(3) NOT NULL,
    rollout_id TEXT REFERENCES rollouts(id) ON DELETE SET NULL,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    batch_id TEXT REFERENCES patch_batches(id) ON DELETE SET NULL,
    PRIMARY KEY (policy_id, fire_at)
);

CREATE TABLE IF NOT EXISTS policy_fire_hosts (
    policy_id TEXT NOT NULL,
    fire_at TIMESTAMP(3) NOT NULL,
    host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    patch_run_id TEXT,
    refusal TEXT,
    claimed_at TIMESTAMP(3) NOT NULL,
    PRIMARY KEY (policy_id, fire_at, host_id),
    FOREIGN KEY (policy_id, fire_at) REFERENCES policy_fires(policy_id, fire_at) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS policy_host_triggers (
    host_id TEXT PRIMARY KEY REFERENCES hosts(id) ON DELETE CASCADE,
    policy_id TEXT NOT NULL,
    fingerprint TEXT NOT NULL,
    attempts INTEGER NOT NULL DEFAULT 1,
    attempted_at TIMESTAMP(3) NOT NULL,
    patch_run_id TEXT,
    refusal TEXT
);

CREATE UNIQUE INDEX IF NOT EXISTS patch_runs_one_per_policy_fire
    ON patch_runs (host_id, (policy_snapshot ->> 'policy_id'), (policy_snapshot ->> 'fire_at'))
    WHERE policy_snapshot ->> 'source' = 'policy' AND policy_snapshot ->> 'fire_at' IS NOT NULL AND validation_run_id IS NULL;

CREATE TABLE IF NOT EXISTS policy_scheduler_leases (
    name TEXT PRIMARY KEY,
    holder TEXT NOT NULL,
    expires_at TIMESTAMP(3) NOT NULL
);

CREATE TABLE IF NOT EXISTS policy_upgrade_notes (
    id TEXT PRIMARY KEY DEFAULT gen_random_uuid()::TEXT,
    host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    policy_id TEXT REFERENCES policies(id) ON DELETE SET NULL,
    policy_name TEXT NOT NULL,
    legacy_timing_kept BOOLEAN NOT NULL DEFAULT false,
    kind TEXT NOT NULL CHECK (kind IN ('multi_group', 'legacy_integrations', 'patch_exclusion', 'delay_missing', 'start_changed')),
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    acknowledged_at TIMESTAMP(3),
    outcome TEXT,
    old_start JSONB,
    new_start JSONB,
    UNIQUE (host_id, kind)
);

CREATE INDEX IF NOT EXISTS policy_upgrade_notes_open ON policy_upgrade_notes (created_at) WHERE acknowledged_at IS NULL;

CREATE TABLE IF NOT EXISTS calendar_feeds (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    secret_hash BYTEA NOT NULL,
    filter JSONB NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(filter) = 'object'),
    detail_level TEXT NOT NULL DEFAULT 'minimal' CHECK (detail_level IN ('minimal', 'full')),
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    last_fetched_at TIMESTAMP(3),
    fetch_count BIGINT NOT NULL DEFAULT 0,
    last_user_agent TEXT
);

CREATE INDEX IF NOT EXISTS calendar_feeds_user_id ON calendar_feeds (user_id);

CREATE OR REPLACE FUNCTION public.calendar_feeds_revoke_role() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
DECLARE
    op TEXT;
BEGIN
    IF TG_OP = 'DELETE' THEN
        op := 'role_deleted';
    ELSIF OLD.role IS DISTINCT FROM NEW.role THEN
        op := 'role_renamed';
    ELSIF NOT (NEW.can_view_calendar AND NEW.can_subscribe_calendar) THEN
        op := 'role_permissions_updated';
    ELSE
        RETURN NULL;
    END IF;
    WITH gone AS (
        DELETE FROM public.calendar_feeds f USING public.users u
        WHERE f.user_id = u.id AND u.role = OLD.role
        RETURNING f.id, f.user_id
    )
    INSERT INTO public.audit_logs (event, user_id, target_user_id, details, success)
    SELECT 'calendar_feed_deleted', NULLIF(current_setting('patchmon.actor_id', true), ''), gone.user_id,
           json_build_object('feed_id', gone.id, 'reason', 'access_revoked', 'op', op, 'role', OLD.role)::TEXT, true
    FROM gone;
    RETURN NULL;
END $$;

CREATE OR REPLACE FUNCTION public.calendar_feeds_revoke_user() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
DECLARE
    op TEXT;
BEGIN
    IF NOT NEW.is_active THEN
        op := 'user_deactivated';
    ELSIF OLD.role IS DISTINCT FROM NEW.role AND NOT EXISTS (
        SELECT 1 FROM public.role_permissions p WHERE p.role = NEW.role AND p.can_view_calendar AND p.can_subscribe_calendar) THEN
        op := 'user_role_changed';
    ELSE
        RETURN NULL;
    END IF;
    WITH gone AS (
        DELETE FROM public.calendar_feeds WHERE user_id = NEW.id RETURNING id, user_id
    )
    INSERT INTO public.audit_logs (event, user_id, target_user_id, details, success)
    SELECT 'calendar_feed_deleted', NULLIF(current_setting('patchmon.actor_id', true), ''), gone.user_id,
           json_build_object('feed_id', gone.id, 'reason', 'access_revoked', 'op', op, 'role', NEW.role)::TEXT, true
    FROM gone;
    RETURN NULL;
END $$;

CREATE TRIGGER calendar_feeds_revoke_role AFTER UPDATE OR DELETE ON role_permissions
    FOR EACH ROW EXECUTE FUNCTION public.calendar_feeds_revoke_role();

CREATE TRIGGER calendar_feeds_revoke_user AFTER UPDATE OF is_active, role ON users
    FOR EACH ROW WHEN (OLD.is_active IS DISTINCT FROM NEW.is_active OR OLD.role IS DISTINCT FROM NEW.role)
    EXECUTE FUNCTION public.calendar_feeds_revoke_user();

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
    tz_exempt_at TIMESTAMP(3),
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

CREATE INDEX CONCURRENTLY IF NOT EXISTS job_history_created_at ON job_history (created_at);
CREATE INDEX CONCURRENTLY IF NOT EXISTS host_reboots_created_at ON host_reboots (created_at);
CREATE INDEX CONCURRENTLY IF NOT EXISTS patch_runs_dispatch_deadline ON patch_runs (dispatch_deadline) WHERE dispatch_deadline IS NOT NULL AND NOT dry_run;

ALTER TABLE hosts ADD COLUMN IF NOT EXISTS read_only_at TIMESTAMP(3);
ALTER TABLE hosts ADD COLUMN IF NOT EXISTS read_only_released_at TIMESTAMP(3);

CREATE INDEX IF NOT EXISTS idx_hosts_read_only_at ON hosts (read_only_at) WHERE read_only_at IS NOT NULL;

-- account link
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
    updated_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    browser_key TEXT NOT NULL DEFAULT gen_random_uuid()::TEXT,
    contact_subject TEXT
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

CREATE TABLE IF NOT EXISTS account_link_enrolments (
    user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    client_id TEXT NOT NULL,
    enrolment_id TEXT NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('enrolling', 'awaiting_owner')),
    expires_at TIMESTAMP(3) NOT NULL,
    unresolved BOOLEAN NOT NULL DEFAULT false
);

CREATE TABLE IF NOT EXISTS account_link_enrolment_waits (
    enrolment_id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    client_id TEXT NOT NULL,
    open_until TIMESTAMP(3) NOT NULL,
    known BOOLEAN NOT NULL
);

CREATE INDEX IF NOT EXISTS account_link_enrolment_waits_user ON account_link_enrolment_waits (user_id);

CREATE OR REPLACE FUNCTION public.account_link_enrolments_queue_cancel() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM public.account_link_enrolment_waits w WHERE w.enrolment_id = OLD.enrolment_id AND w.open_until > (NOW() AT TIME ZONE 'UTC')) THEN
        RETURN NULL;
    END IF;
    INSERT INTO public.account_link_outbox (kind, client_id, user_id, enrolment_id)
    VALUES ('enrolment', OLD.client_id, OLD.user_id, OLD.enrolment_id);
    RETURN NULL;
END $$;

CREATE OR REPLACE FUNCTION public.account_link_enrolment_waits_queue_cancel() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    IF OLD.open_until > (NOW() AT TIME ZONE 'UTC') THEN
        INSERT INTO public.account_link_outbox (kind, client_id, user_id, enrolment_id)
        VALUES ('enrolment', OLD.client_id, OLD.user_id, OLD.enrolment_id);
    END IF;
    RETURN NULL;
END $$;

CREATE TRIGGER account_link_enrolments_queue_cancel AFTER DELETE ON account_link_enrolments
    FOR EACH ROW EXECUTE FUNCTION public.account_link_enrolments_queue_cancel();

CREATE TRIGGER account_link_enrolment_waits_queue_cancel AFTER DELETE ON account_link_enrolment_waits
    FOR EACH ROW EXECUTE FUNCTION public.account_link_enrolment_waits_queue_cancel();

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
    DELETE FROM public.account_link_enrolments WHERE user_id = NEW.id;
    DELETE FROM public.account_link_enrolment_waits WHERE user_id = NEW.id;
    RETURN NULL;
END $$;

CREATE TRIGGER account_link_users_queue_revoke AFTER DELETE ON account_link_users
    FOR EACH ROW EXECUTE FUNCTION public.account_link_users_queue_revoke();

CREATE TRIGGER account_link_users_end AFTER UPDATE ON users
    FOR EACH ROW WHEN (LOWER(OLD.email) IS DISTINCT FROM LOWER(NEW.email) OR (OLD.is_active AND NOT NEW.is_active)
        OR OLD.portal_subject IS DISTINCT FROM NEW.portal_subject OR OLD.oidc_sub IS DISTINCT FROM NEW.oidc_sub
        OR (COALESCE(NEW.discord_id, '') <> '' AND OLD.discord_id IS DISTINCT FROM NEW.discord_id))
    EXECUTE FUNCTION public.account_link_users_end();

CREATE TABLE IF NOT EXISTS hypervisors (
    host_id TEXT PRIMARY KEY REFERENCES hosts(id) ON DELETE CASCADE,
    platform TEXT NOT NULL,
    platform_name TEXT NOT NULL,
    version TEXT NOT NULL,
    id_label TEXT NOT NULL,
    node_name TEXT NOT NULL,
    cluster_key TEXT NOT NULL,
    cluster_name TEXT,
    clustered BOOLEAN NOT NULL DEFAULT false,
    inventory_allowed BOOLEAN NOT NULL DEFAULT false,
    snapshots_allowed BOOLEAN NOT NULL DEFAULT false,
    max_used_percent INTEGER,
    capabilities JSONB NOT NULL DEFAULT '{}',
    reported_at TIMESTAMPTZ NOT NULL,
    left_out INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS hypervisor_guests (
    id TEXT PRIMARY KEY,
    node_host_id TEXT NOT NULL REFERENCES hypervisors(host_id) ON DELETE CASCADE,
    external_id TEXT NOT NULL,
    name TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('vm', 'container')),
    state TEXT NOT NULL CHECK (state IN ('running', 'stopped', 'paused', 'unknown')),
    hardware_uuid TEXT,
    platform_uid TEXT,
    macs TEXT[] NOT NULL DEFAULT '{}',
    snapshot JSONB,
    first_seen_at TIMESTAMPTZ NOT NULL,
    last_seen_at TIMESTAMPTZ NOT NULL,
    gone_at TIMESTAMPTZ,
    UNIQUE (node_host_id, external_id)
);

CREATE INDEX IF NOT EXISTS hypervisor_guests_hardware_uuid ON hypervisor_guests (hardware_uuid);
CREATE INDEX IF NOT EXISTS hypervisor_guests_macs ON hypervisor_guests USING GIN (macs);
CREATE INDEX IF NOT EXISTS hypervisor_guests_external_id ON hypervisor_guests (external_id);

CREATE TABLE IF NOT EXISTS host_hypervisor_links (
    host_id TEXT PRIMARY KEY REFERENCES hosts(id) ON DELETE CASCADE,
    guest_id TEXT REFERENCES hypervisor_guests(id) ON DELETE SET NULL,
    method TEXT CHECK (method IN ('uuid', 'mac', 'manual')),
    trust TEXT NOT NULL DEFAULT 'linked' CHECK (trust IN ('linked', 'verified')),
    verified_by TEXT CHECK (verified_by IN ('proof', 'person')),
    verified_by_user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
    verified_at TIMESTAMPTZ,
    pinned_cluster_key TEXT,
    pinned_external_id TEXT,
    pinned_uuid TEXT,
    pinned_uid TEXT,
    unlinked BOOLEAN NOT NULL DEFAULT false,
    problem TEXT CHECK (problem IN ('ambiguous', 'changed', 'gone', 'mismatch')),
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    proved_guest_id TEXT
);

CREATE UNIQUE INDEX IF NOT EXISTS host_hypervisor_links_guest ON host_hypervisor_links (guest_id) WHERE guest_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS msp_clients (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL CONSTRAINT msp_clients_name_not_blank CHECK (btrim(name) <> ''),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    act_outside_window BOOLEAN NOT NULL DEFAULT false
);

CREATE UNIQUE INDEX IF NOT EXISTS msp_clients_name_key ON msp_clients (lower(btrim(name)));

-- Its row stays when the last client goes: from then on nobody who makes their own account is staff.
CREATE TABLE IF NOT EXISTS msp_had_clients (
    singleton BOOLEAN PRIMARY KEY DEFAULT TRUE CONSTRAINT msp_had_clients_one_row CHECK (singleton),
    since TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE OR REPLACE FUNCTION public.msp_clients_remember() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    INSERT INTO public.msp_had_clients DEFAULT VALUES ON CONFLICT DO NOTHING;
    RETURN NULL;
END $$;

CREATE TRIGGER msp_clients_remember AFTER INSERT ON msp_clients
    FOR EACH ROW EXECUTE FUNCTION public.msp_clients_remember();

CREATE TABLE IF NOT EXISTS msp_client_groups (
    host_group_id TEXT PRIMARY KEY REFERENCES host_groups(id) ON DELETE CASCADE,
    client_id TEXT NOT NULL REFERENCES msp_clients(id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS msp_client_groups_client_id_idx ON msp_client_groups (client_id);

CREATE TABLE IF NOT EXISTS msp_client_users (
    user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    client_id TEXT NOT NULL REFERENCES msp_clients(id) ON DELETE RESTRICT,
    role TEXT NOT NULL CONSTRAINT msp_client_users_role_allowed CHECK (btrim(role) <> '' AND role NOT IN ('admin', 'superadmin', 'patchmon_msp_client'))
        CONSTRAINT msp_client_users_role_fkey REFERENCES role_permissions(role) ON UPDATE CASCADE ON DELETE RESTRICT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    may_act BOOLEAN NOT NULL DEFAULT false
);

CREATE INDEX IF NOT EXISTS msp_client_users_client_id_idx ON msp_client_users (client_id);

CREATE INDEX IF NOT EXISTS msp_client_users_role_idx ON msp_client_users (role);

ALTER TABLE role_permissions ADD CONSTRAINT role_permissions_msp_client_reserved CHECK (role <> 'patchmon_msp_client');

CREATE OR REPLACE FUNCTION public.msp_client_users_require_role() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
DECLARE
    stored TEXT;
BEGIN
    SELECT u.role INTO stored FROM public.users u WHERE u.id = NEW.user_id FOR UPDATE;
    IF stored IS DISTINCT FROM 'patchmon_msp_client' THEN
        RAISE EXCEPTION 'a client user must hold the reserved client role' USING ERRCODE = 'check_violation', CONSTRAINT = 'msp_client_users_reserved_role';
    END IF;
    RETURN NEW;
END $$;

CREATE TRIGGER msp_client_users_require_role BEFORE INSERT OR UPDATE ON msp_client_users
    FOR EACH ROW EXECUTE FUNCTION public.msp_client_users_require_role();

CREATE OR REPLACE FUNCTION public.users_keep_msp_client_role() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM public.msp_client_users c WHERE c.user_id = NEW.id) THEN
        RAISE EXCEPTION 'a client user keeps the reserved client role' USING ERRCODE = 'check_violation', CONSTRAINT = 'msp_client_users_reserved_role';
    END IF;
    RETURN NEW;
END $$;

CREATE TRIGGER users_keep_msp_client_role BEFORE UPDATE OF role ON users
    FOR EACH ROW WHEN (NEW.role IS DISTINCT FROM 'patchmon_msp_client')
    EXECUTE FUNCTION public.users_keep_msp_client_role();

CREATE OR REPLACE FUNCTION public.auto_enrollment_tokens_refuse_msp_client() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
DECLARE
    stored TEXT;
BEGIN
    -- FOR SHARE waits for a running staff-to-client conversion; without it the token is checked against the old role.
    SELECT u.role INTO stored FROM public.users u WHERE u.id = NEW.created_by_user_id FOR SHARE;
    IF stored = 'patchmon_msp_client' THEN
        RAISE EXCEPTION 'a client user cannot own an active API token' USING ERRCODE = 'check_violation', CONSTRAINT = 'auto_enrollment_tokens_msp_client';
    END IF;
    RETURN NEW;
END $$;

CREATE TRIGGER auto_enrollment_tokens_refuse_msp_client BEFORE INSERT ON auto_enrollment_tokens
    FOR EACH ROW WHEN (NEW.is_active AND NEW.created_by_user_id IS NOT NULL)
    EXECUTE FUNCTION public.auto_enrollment_tokens_refuse_msp_client();

CREATE TRIGGER auto_enrollment_tokens_refuse_msp_client_update BEFORE UPDATE OF created_by_user_id, is_active, expires_at ON auto_enrollment_tokens
    FOR EACH ROW WHEN (NEW.is_active AND NEW.created_by_user_id IS NOT NULL
        AND (NOT OLD.is_active OR OLD.created_by_user_id IS DISTINCT FROM NEW.created_by_user_id OR OLD.expires_at IS DISTINCT FROM NEW.expires_at))
    EXECUTE FUNCTION public.auto_enrollment_tokens_refuse_msp_client();
-- msp_fleet (EE)
CREATE TABLE IF NOT EXISTS msp_fleet_clients (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    created_by_user_id TEXT,
    created_at TIMESTAMP(3) NOT NULL,
    removed_at TIMESTAMP(3),
    provide_licence BOOLEAN NOT NULL DEFAULT false
);

CREATE UNIQUE INDEX IF NOT EXISTS msp_fleet_clients_name ON msp_fleet_clients (LOWER(name)) WHERE removed_at IS NULL;

CREATE TABLE IF NOT EXISTS msp_fleet_codes (
    id TEXT PRIMARY KEY,
    client_id TEXT NOT NULL REFERENCES msp_fleet_clients(id) ON DELETE CASCADE,
    secret_hash TEXT NOT NULL UNIQUE,
    confirms_itself BOOLEAN NOT NULL,
    created_by_user_id TEXT,
    created_at TIMESTAMP(3) NOT NULL,
    expires_at TIMESTAMP(3) NOT NULL,
    used_at TIMESTAMP(3),
    cancelled_at TIMESTAMP(3),
    licence_included BOOLEAN NOT NULL DEFAULT false
);

CREATE UNIQUE INDEX IF NOT EXISTS msp_fleet_codes_open ON msp_fleet_codes (client_id) WHERE used_at IS NULL AND cancelled_at IS NULL;
CREATE INDEX IF NOT EXISTS msp_fleet_codes_client ON msp_fleet_codes (client_id, created_at DESC);

CREATE TABLE IF NOT EXISTS msp_fleet_members (
    id TEXT PRIMARY KEY,
    client_id TEXT NOT NULL REFERENCES msp_fleet_clients(id) ON DELETE CASCADE,
    code_id TEXT NOT NULL UNIQUE REFERENCES msp_fleet_codes(id) ON DELETE CASCADE,
    token_hash TEXT NOT NULL UNIQUE,
    install_id TEXT NOT NULL,
    joined_at TIMESTAMP(3) NOT NULL,
    address TEXT,
    new_address TEXT,
    confirmed_at TIMESTAMP(3),
    confirmed_by_user_id TEXT,
    confirmed_by_code BOOLEAN NOT NULL DEFAULT false,
    ended_at TIMESTAMP(3),
    ended_reason TEXT CHECK (ended_reason IN ('left', 'not_ours', 'removed', 'replaced')),
    report_number BIGINT NOT NULL DEFAULT 0,
    report_ids TEXT[] NOT NULL DEFAULT '{}',
    renumber BOOLEAN NOT NULL DEFAULT false,
    last_report_at TIMESTAMP(3) NOT NULL,
    last_ip TEXT NOT NULL,
    paused_at TIMESTAMP(3),
    paused_ip TEXT,
    product_version TEXT NOT NULL,
    licence_state TEXT NOT NULL,
    licence_owner TEXT NOT NULL,
    hosts_total INTEGER NOT NULL,
    hosts_active_30d INTEGER NOT NULL,
    hosts_outdated INTEGER NOT NULL,
    hosts_security INTEGER NOT NULL,
    security_updates INTEGER NOT NULL,
    labels JSONB,
    licence_included BOOLEAN NOT NULL DEFAULT false,
    licence_secret_hash TEXT,
    CHECK ((ended_at IS NULL) = (ended_reason IS NULL))
);

CREATE UNIQUE INDEX IF NOT EXISTS msp_fleet_members_current ON msp_fleet_members (client_id) WHERE ended_at IS NULL;
CREATE INDEX IF NOT EXISTS msp_fleet_members_client ON msp_fleet_members (client_id, joined_at DESC);
CREATE INDEX IF NOT EXISTS msp_fleet_members_install ON msp_fleet_members (install_id) WHERE ended_at IS NULL;

CREATE TABLE IF NOT EXISTS msp_fleet_homes (
    id TEXT PRIMARY KEY,
    state TEXT NOT NULL CHECK (state IN ('joining', 'joined', 'ended')),
    code_hash TEXT NOT NULL UNIQUE,
    home_host TEXT NOT NULL,
    home_name TEXT,
    token_enc TEXT,
    membership_id TEXT,
    joined_with TEXT NOT NULL CHECK (joined_with IN ('page', 'env')),
    started_by_user_id TEXT,
    started_at TIMESTAMP(3) NOT NULL,
    joined_at TIMESTAMP(3),
    ended_at TIMESTAMP(3),
    ended_reason TEXT CHECK (ended_reason IN ('left', 'removed', 'refused', 'unreachable', 'cancelled')),
    report_number BIGINT NOT NULL DEFAULT 0,
    report_id TEXT,
    next_at TIMESTAMP(3),
    last_ok_at TIMESTAMP(3),
    last_error TEXT,
    last_error_at TIMESTAMP(3),
    failures INTEGER NOT NULL DEFAULT 0,
    cluster_id TEXT,
    new_cluster_id TEXT,
    new_cluster_since TIMESTAMP(3),
    home_told BOOLEAN NOT NULL DEFAULT true,
    share_clients BOOLEAN NOT NULL DEFAULT false,
    CHECK (state = 'ended' OR token_enc IS NOT NULL),
    CHECK ((state = 'ended') = (ended_at IS NOT NULL AND ended_reason IS NOT NULL)),
    CHECK (state <> 'joined' OR (joined_at IS NOT NULL AND membership_id IS NOT NULL))
);

CREATE UNIQUE INDEX IF NOT EXISTS msp_fleet_homes_current ON msp_fleet_homes ((true)) WHERE state <> 'ended';

CREATE TABLE IF NOT EXISTS msp_fleet_licences (
    membership_id TEXT PRIMARY KEY,
    client_id TEXT NOT NULL,
    install_id TEXT NOT NULL,
    secret_hash TEXT NOT NULL,
    want TEXT NOT NULL DEFAULT 'licence' CHECK (want IN ('licence', 'end')),
    end_reason TEXT CHECK (end_reason IN ('removed', 'left', 'own_licence', 'replaced')),
    state TEXT NOT NULL DEFAULT 'queued' CHECK (state IN ('queued', 'waiting', 'issued', 'ended')),
    reason TEXT,
    install_error TEXT,
    claim_code TEXT,
    claim_received_at TIMESTAMP(3),
    claim_wanted_at TIMESTAMP(3),
    no_claim_before TIMESTAMP(3),
    next_sync_at TIMESTAMP(3),
    failures INTEGER NOT NULL DEFAULT 0,
    hosts INTEGER,
    hosts_reported_at TIMESTAMP(3),
    suspended BOOLEAN NOT NULL DEFAULT false,
    synced_at TIMESTAMP(3),
    created_at TIMESTAMP(3) NOT NULL,
    CHECK ((want = 'end') = (end_reason IS NOT NULL)),
    CHECK ((claim_code IS NULL) = (claim_received_at IS NULL)),
    CHECK (claim_code IS NULL OR want = 'licence')
);

CREATE INDEX IF NOT EXISTS msp_fleet_licences_due ON msp_fleet_licences (next_sync_at) WHERE next_sync_at IS NOT NULL;

CREATE TABLE IF NOT EXISTS msp_fleet_family (
    id INTEGER PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    hosts INTEGER,
    home_hosts INTEGER,
    min_hosts INTEGER,
    billed_hosts INTEGER,
    pool INTEGER,
    read_at TIMESTAMP(3),
    family_due_at TIMESTAMP(3),
    not_before TIMESTAMP(3),
    asked_at TIMESTAMP(3),
    answered_at TIMESTAMP(3),
    page_opened BOOLEAN NOT NULL DEFAULT false,
    notice TEXT,
    failures INTEGER NOT NULL DEFAULT 0,
    cluster_id TEXT,
    activation_id TEXT
);

CREATE TABLE IF NOT EXISTS msp_fleet_licence_requests (
    home_id TEXT PRIMARY KEY REFERENCES msp_fleet_homes(id) ON DELETE CASCADE,
    secret_enc TEXT,
    secret_hash TEXT NOT NULL,
    licence_id TEXT,
    activation_id TEXT,
    last_error TEXT,
    refusals INTEGER NOT NULL DEFAULT 0,
    next_try_at TIMESTAMP(3),
    release_due BOOLEAN NOT NULL DEFAULT false,
    created_at TIMESTAMP(3) NOT NULL,
    CHECK ((licence_id IS NULL) = (activation_id IS NULL)),
    CHECK (NOT release_due OR (licence_id IS NOT NULL AND secret_enc IS NULL))
);
CREATE OR REPLACE FUNCTION public.host_group_memberships_audit_client() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
DECLARE
    moved public.host_group_memberships;
    side TEXT := CASE TG_OP WHEN 'DELETE' THEN 'removed' ELSE 'added' END;
    other TEXT := CASE TG_OP WHEN 'DELETE' THEN 'added' ELSE 'removed' END;
    place JSONB;
    host TEXT;
    entry TEXT;
    seen JSONB;
    actor TEXT := NULLIF(current_setting('patchmon.actor_id', true), '');
    token TEXT := NULLIF(current_setting('patchmon.enrolment_token_id', true), '');
BEGIN
    IF TG_OP = 'DELETE' THEN moved := OLD; ELSE moved := NEW; END IF;
    IF NOT EXISTS (SELECT 1 FROM public.msp_client_groups g WHERE g.host_group_id = moved.host_group_id) THEN
        RETURN NULL;
    END IF;
    SELECT jsonb_build_object('client_id', c.id, 'client_name', c.name, 'host_group_id', hg.id, 'host_group_name', hg.name) INTO place
    FROM public.msp_client_groups g JOIN public.msp_clients c ON c.id = g.client_id JOIN public.host_groups hg ON hg.id = g.host_group_id
    WHERE g.host_group_id = moved.host_group_id;
    IF NOT FOUND THEN
        RETURN NULL;
    END IF;
    SELECT h.friendly_name INTO host FROM public.hosts h WHERE h.id = moved.host_id;
    IF NOT FOUND THEN
        RETURN NULL;
    END IF;
    -- One entry per host and transaction: a group that is taken away and given back cancels out.
    entry := md5(pg_current_xact_id()::TEXT || transaction_timestamp()::TEXT || moved.host_id)::UUID::TEXT;
    SELECT a.details::JSONB INTO seen FROM public.audit_logs a WHERE a.id = entry;
    IF NOT FOUND THEN
        INSERT INTO public.audit_logs (id, event, user_id, details, success)
        VALUES (entry, 'msp_client_hosts_changed', actor, (jsonb_build_object('host_id', moved.host_id, 'host_name', host, 'added', '[]'::JSONB, 'removed', '[]'::JSONB,
            'source', CASE WHEN actor IS NOT NULL THEN 'user' WHEN token IS NOT NULL THEN 'enrolment_token' ELSE 'unknown' END)
            || CASE WHEN actor IS NULL AND token IS NOT NULL THEN jsonb_build_object('enrolment_token_id', token) ELSE '{}'::JSONB END
            || jsonb_build_object(side, jsonb_build_array(place)))::TEXT, true);
        RETURN NULL;
    END IF;
    IF seen->other @> jsonb_build_array(jsonb_build_object('host_group_id', moved.host_group_id)) THEN
        seen := jsonb_set(seen, ARRAY[other], (SELECT COALESCE(jsonb_agg(e), '[]'::JSONB) FROM jsonb_array_elements(seen->other) e WHERE e->>'host_group_id' <> moved.host_group_id));
    ELSE
        seen := jsonb_set(seen, ARRAY[side], (seen->side) || jsonb_build_array(place));
    END IF;
    IF seen->'added' = '[]'::JSONB AND seen->'removed' = '[]'::JSONB THEN
        DELETE FROM public.audit_logs a WHERE a.id = entry;
    ELSE
        UPDATE public.audit_logs a SET details = seen::TEXT WHERE a.id = entry;
    END IF;
    RETURN NULL;
END $$;

CREATE TRIGGER host_group_memberships_audit_client AFTER INSERT OR DELETE ON host_group_memberships
    FOR EACH ROW EXECUTE FUNCTION public.host_group_memberships_audit_client();

-- The hosts leave before the group goes: once the delete has cascaded, the entry finds neither the group nor its client.
CREATE OR REPLACE FUNCTION public.host_groups_empty_client_group() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    DELETE FROM public.host_group_memberships m USING public.msp_client_groups g WHERE g.host_group_id = OLD.id AND m.host_group_id = OLD.id;
    RETURN OLD;
END $$;

CREATE TRIGGER host_groups_empty_client_group BEFORE DELETE ON host_groups
    FOR EACH ROW EXECUTE FUNCTION public.host_groups_empty_client_group();

CREATE TABLE IF NOT EXISTS msp_workspaces (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    address TEXT NOT NULL,
    state TEXT NOT NULL CHECK (state IN ('creating', 'active', 'suspended', 'deleting', 'deleted', 'released')),
    done TEXT[] NOT NULL DEFAULT '{}',
    database_name TEXT NOT NULL UNIQUE,
    password_enc TEXT,
    admin_username TEXT NOT NULL,
    admin_email TEXT NOT NULL,
    admin_first_name TEXT NOT NULL,
    admin_last_name TEXT NOT NULL,
    admin_password_hash TEXT,
    last_error TEXT,
    created_by_user_id TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    active_at TIMESTAMPTZ,
    suspended_at TIMESTAMPTZ,
    deleted_at TIMESTAMPTZ,
    usage JSONB,
    counted_at TIMESTAMPTZ,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE UNIQUE INDEX IF NOT EXISTS msp_workspaces_address_key ON msp_workspaces (address) WHERE state <> 'released';
CREATE UNIQUE INDEX IF NOT EXISTS msp_workspaces_name_key ON msp_workspaces (lower(btrim(name))) WHERE state NOT IN ('deleted', 'released');

CREATE TABLE IF NOT EXISTS guest_jobs (
    id TEXT PRIMARY KEY,
    node_host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    op TEXT NOT NULL CHECK (op IN ('read_proof', 'check', 'snapshot_create', 'snapshot_status', 'snapshot_delete')),
    request JSONB NOT NULL,
    proof TEXT,
    patch_run_id TEXT REFERENCES patch_runs(id) ON DELETE CASCADE,
    snapshot_id TEXT,
    guest_id TEXT,
    requested_by_user_id TEXT,
    status TEXT NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'sent', 'started', 'succeeded', 'failed', 'timed_out')),
    code TEXT,
    error TEXT,
    result JSONB,
    deadline_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    sent_at TIMESTAMPTZ,
    finished_at TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS guest_jobs_open ON guest_jobs (status, deadline_at) WHERE status IN ('queued', 'sent', 'started');
CREATE INDEX IF NOT EXISTS guest_jobs_host ON guest_jobs (host_id, created_at DESC);
CREATE UNIQUE INDEX IF NOT EXISTS guest_jobs_one_change_per_node ON guest_jobs (node_host_id)
    WHERE op IN ('snapshot_create', 'snapshot_delete') AND status IN ('sent', 'started');
CREATE UNIQUE INDEX IF NOT EXISTS guest_jobs_one_proof_per_host ON guest_jobs (host_id)
    WHERE op = 'read_proof' AND status IN ('queued', 'sent', 'started');

CREATE TABLE IF NOT EXISTS guest_snapshots (
    id TEXT PRIMARY KEY,
    host_id TEXT REFERENCES hosts(id) ON DELETE SET NULL,
    node_host_id TEXT REFERENCES hosts(id) ON DELETE SET NULL,
    patch_run_id TEXT REFERENCES patch_runs(id) ON DELETE SET NULL,
    run_id TEXT NOT NULL,
    host_name TEXT NOT NULL,
    node_name TEXT NOT NULL,
    external_id TEXT NOT NULL,
    kind TEXT NOT NULL,
    platform TEXT NOT NULL,
    id_label TEXT NOT NULL,
    identity JSONB NOT NULL,
    name TEXT NOT NULL,
    ref TEXT,
    state TEXT NOT NULL CHECK (state IN ('creating', 'present', 'deleting', 'deleted', 'failed', 'missing')),
    healthy BOOLEAN,
    frozen BOOLEAN,
    uncovered_mounts INTEGER,
    taken_at TIMESTAMPTZ,
    delete_after TIMESTAMPTZ NOT NULL,
    deleted_at TIMESTAMPTZ,
    attempts INTEGER NOT NULL DEFAULT 0,
    next_attempt_at TIMESTAMPTZ,
    last_code TEXT,
    last_error TEXT,
    ask_at TIMESTAMPTZ,
    stuck_code TEXT CHECK (stuck_code IN ('guest_locked', 'guest_paused', 'guest_frozen', 'task_hanging')),
    stuck_at TIMESTAMPTZ,
    stuck_answers INTEGER NOT NULL DEFAULT 0,
    thawed BOOLEAN,
    can_freeze BOOLEAN,
    thaw_needed BOOLEAN NOT NULL DEFAULT false,
    thaw_confirmed BOOLEAN NOT NULL DEFAULT false,
    created_at TIMESTAMPTZ NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS guest_snapshots_one_per_guest ON guest_snapshots (node_host_id, external_id)
    WHERE state IN ('creating', 'present', 'deleting');
CREATE INDEX IF NOT EXISTS guest_snapshots_due ON guest_snapshots (state, next_attempt_at);
CREATE INDEX IF NOT EXISTS guest_snapshots_host ON guest_snapshots (host_id, created_at DESC);

CREATE TABLE IF NOT EXISTS patch_run_steps (
    id TEXT PRIMARY KEY,
    patch_run_id TEXT NOT NULL REFERENCES patch_runs(id) ON DELETE CASCADE,
    ordinal INTEGER NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('guest_check', 'guest_snapshot', 'health_check')),
    status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'running', 'succeeded', 'warned', 'failed', 'skipped')),
    code TEXT,
    detail TEXT,
    params JSONB,
    job_id TEXT,
    snapshot_id TEXT,
    deadline_at TIMESTAMPTZ,
    started_at TIMESTAMPTZ,
    finished_at TIMESTAMPTZ,
    UNIQUE (patch_run_id, ordinal)
);

CREATE INDEX IF NOT EXISTS patch_run_steps_open ON patch_run_steps (patch_run_id) WHERE status IN ('pending', 'running');

ALTER TABLE patch_runs ADD COLUMN IF NOT EXISTS actions JSONB;
ALTER TABLE patch_runs ADD COLUMN IF NOT EXISTS phase TEXT CHECK (phase IN ('pre', 'patch', 'post'));


-- Scoped API credentials: no foreign keys, so that a deleted group or credential stays on record.
ALTER TABLE auto_enrollment_tokens ADD COLUMN IF NOT EXISTS allowed_host_group_ids TEXT[] CHECK (cardinality(allowed_host_group_ids) > 0);
ALTER TABLE patch_runs ADD COLUMN IF NOT EXISTS api_credential_id TEXT;
ALTER TABLE patch_runs ADD COLUMN IF NOT EXISTS api_credential_name TEXT;
ALTER TABLE host_reboots ADD COLUMN IF NOT EXISTS api_credential_id TEXT;
ALTER TABLE host_reboots ADD COLUMN IF NOT EXISTS api_credential_name TEXT;
ALTER TABLE compliance_scans ADD COLUMN IF NOT EXISTS api_credential_id TEXT;
ALTER TABLE compliance_scans ADD COLUMN IF NOT EXISTS api_credential_name TEXT;
