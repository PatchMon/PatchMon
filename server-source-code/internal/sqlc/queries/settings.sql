-- name: GetFirstSettings :one
SELECT * FROM settings LIMIT 1;

-- name: GetFirstSettingsForUpdate :one
SELECT * FROM settings LIMIT 1 FOR UPDATE;

-- name: UpdateSettings :exec
UPDATE settings SET
    server_url = $1,
    server_protocol = $2,
    server_host = $3,
    server_port = $4,
    updated_at = NOW(),
    update_interval = $5,
    auto_update = $6,
    default_compliance_mode = $7,
    github_repo_url = $8,
    ssh_key_path = $9,
    repository_type = $10,
    last_update_check = $11,
    latest_version = $12,
    update_available = $13,
    signup_enabled = $14,
    default_user_role = $15,
    ignore_ssl_self_signed = $16,
    logo_dark = $17,
    logo_light = $18,
    favicon = $19,
    metrics_enabled = $20,
    metrics_anonymous_id = $21,
    metrics_last_sent = $22,
    show_github_version_on_login = $23,
    ai_enabled = $24,
    ai_provider = $25,
    ai_model = $26,
    ai_api_key = $27,
    alerts_enabled = $28,
    logo_dark_data = $29,
    logo_light_data = $30,
    favicon_data = $31,
    logo_dark_content_type = $32,
    logo_light_content_type = $33,
    favicon_content_type = $34,
    compliance_scan_interval = $35,
    package_cache_refresh_mode = $36,
    package_cache_refresh_max_age = $37,
    apt_disable_retries = $38,
    calendar_feeds_enabled = $39,
    calendar_feed_max_detail = $40
WHERE id = $41;

-- name: UpdateDiscordSettings :exec
UPDATE settings SET
    updated_at = NOW(),
    discord_oauth_enabled = sqlc.arg(discord_oauth_enabled),
    discord_client_id = sqlc.arg(discord_client_id),
    discord_client_secret = sqlc.arg(discord_client_secret),
    discord_redirect_uri = sqlc.arg(discord_redirect_uri),
    discord_button_text = sqlc.arg(discord_button_text)
WHERE id = sqlc.arg(id);

-- name: UpdateOidcSettings :exec
UPDATE settings SET
    updated_at = NOW(),
    oidc_enabled = sqlc.arg(oidc_enabled),
    oidc_issuer_url = sqlc.arg(oidc_issuer_url),
    oidc_client_id = sqlc.arg(oidc_client_id),
    oidc_client_secret = sqlc.arg(oidc_client_secret),
    oidc_redirect_uri = sqlc.arg(oidc_redirect_uri),
    oidc_scopes = sqlc.arg(oidc_scopes),
    oidc_auto_create_users = sqlc.arg(oidc_auto_create_users),
    oidc_default_role = sqlc.arg(oidc_default_role),
    oidc_disable_local_auth = sqlc.arg(oidc_disable_local_auth),
    oidc_button_text = sqlc.arg(oidc_button_text),
    oidc_sync_roles = sqlc.arg(oidc_sync_roles),
    oidc_admin_group = sqlc.arg(oidc_admin_group),
    oidc_superadmin_group = sqlc.arg(oidc_superadmin_group),
    oidc_host_manager_group = sqlc.arg(oidc_host_manager_group),
    oidc_readonly_group = sqlc.arg(oidc_readonly_group),
    oidc_user_group = sqlc.arg(oidc_user_group),
    oidc_enforce_https = sqlc.arg(oidc_enforce_https),
    oidc_trust_unverified_email = sqlc.arg(oidc_trust_unverified_email),
    oidc_local_auth_fallback = sqlc.arg(oidc_local_auth_fallback)
WHERE id = sqlc.arg(id);

-- name: RecordSettingsVersionCheck :exec
UPDATE settings SET
    updated_at = NOW(),
    last_update_check = sqlc.arg(last_update_check),
    latest_version = COALESCE(sqlc.narg(latest_version), latest_version),
    update_available = COALESCE(sqlc.narg(update_available), update_available)
WHERE id = sqlc.arg(id);

-- name: RecordSettingsMetricsSent :exec
UPDATE settings SET updated_at = NOW(), metrics_last_sent = sqlc.arg(metrics_last_sent)
WHERE id = sqlc.arg(id);

-- name: UpdateSettingsConfig :exec
UPDATE settings SET
    updated_at = NOW(),
    max_login_attempts = COALESCE($1, max_login_attempts),
    lockout_duration_minutes = COALESCE($2, lockout_duration_minutes),
    session_inactivity_timeout_minutes = COALESCE($3, session_inactivity_timeout_minutes),
    tfa_max_remember_sessions = COALESCE($4, tfa_max_remember_sessions),
    password_min_length = COALESCE($5, password_min_length),
    password_require_uppercase = COALESCE($6, password_require_uppercase),
    password_require_lowercase = COALESCE($7, password_require_lowercase),
    password_require_number = COALESCE($8, password_require_number),
    password_require_special = COALESCE($9, password_require_special),
    enable_hsts = COALESCE($10, enable_hsts),
    json_body_limit = COALESCE($11, json_body_limit),
    agent_update_body_limit = COALESCE($12, agent_update_body_limit),
    db_transaction_long_timeout = COALESCE($13, db_transaction_long_timeout),
    cors_origin = COALESCE($14, cors_origin),
    enable_logging = COALESCE($15, enable_logging),
    log_level = COALESCE($16, log_level),
    timezone = COALESCE($17, timezone),
    jwt_expires_in = COALESCE($18, jwt_expires_in),
    max_tfa_attempts = COALESCE($19, max_tfa_attempts),
    tfa_lockout_duration_minutes = COALESCE($20, tfa_lockout_duration_minutes),
    tfa_remember_me_expires_in = COALESCE($21, tfa_remember_me_expires_in),
    default_user_role = COALESCE(NULLIF($22::text, ''), default_user_role),
    trust_proxy = COALESCE($23, trust_proxy),
    rate_limit_window_ms = COALESCE($24, rate_limit_window_ms),
    rate_limit_max = COALESCE($25, rate_limit_max),
    auth_rate_limit_window_ms = COALESCE($26, auth_rate_limit_window_ms),
    auth_rate_limit_max = COALESCE($27, auth_rate_limit_max),
    agent_rate_limit_window_ms = COALESCE($28, agent_rate_limit_window_ms),
    agent_rate_limit_max = COALESCE($29, agent_rate_limit_max),
    password_rate_limit_window_ms = COALESCE($30, password_rate_limit_window_ms),
    password_rate_limit_max = COALESCE($31, password_rate_limit_max),
    auth_browser_session_cookies = COALESCE($32, auth_browser_session_cookies),
    patch_run_stall_timeout_minutes = COALESCE($33, patch_run_stall_timeout_minutes),
    agent_reports_retention_days = COALESCE($34, agent_reports_retention_days),
    compliance_body_limit = COALESCE($35, compliance_body_limit),
    agent_ping_body_limit = COALESCE($36, agent_ping_body_limit),
    reboots_enabled = COALESCE($38, reboots_enabled)
WHERE id = $37;

-- name: SetPortalSigninEnabled :execrows
UPDATE settings SET portal_signin_enabled = sqlc.arg('enabled'), updated_at = NOW()
WHERE id = sqlc.arg('id');
