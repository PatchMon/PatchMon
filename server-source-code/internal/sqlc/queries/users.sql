-- name: GetUserByID :one
SELECT * FROM users WHERE id = $1;

-- name: GetUserByIDForUpdate :one
SELECT * FROM users WHERE id = $1 FOR UPDATE;

-- name: GetUserRoleForShare :one
SELECT role, is_active FROM users WHERE id = $1 FOR SHARE;

-- name: GetUserByUsername :one
SELECT * FROM users WHERE LOWER(username) = LOWER($1);

-- name: GetUserByEmail :one
SELECT * FROM users WHERE LOWER(email) = LOWER($1);

-- name: ListOtherUserEmails :many
SELECT email FROM users WHERE LOWER(email) = LOWER(sqlc.arg(email)) AND id <> sqlc.arg(user_id);

-- name: GetUserByOidcSub :one
SELECT * FROM users WHERE oidc_sub = $1;

-- name: GetUserByPortalSubject :one
SELECT * FROM users WHERE portal_subject = $1;

-- name: LinkUserPortalIfUnlinked :execrows
UPDATE users SET portal_subject = sqlc.arg('portal_subject'),
    portal_relink_allowed_until = NULL, portal_relink_email = NULL, updated_at = NOW()
WHERE id = sqlc.arg('id') AND portal_subject IS NULL
  AND oidc_sub IS NULL AND oidc_provider IS NULL AND discord_id IS NULL
  AND (oidc_relink_allowed_until IS NULL OR oidc_relink_allowed_until <= (NOW() AT TIME ZONE 'UTC'))
  AND (portal_relink_allowed_until IS NULL
       OR (portal_relink_allowed_until > (NOW() AT TIME ZONE 'UTC') AND email = portal_relink_email));

-- name: ClearUserPortalLinkAllowRelink :one
UPDATE users SET portal_subject = NULL,
    portal_relink_allowed_until = (NOW() AT TIME ZONE 'UTC') + make_interval(secs => sqlc.arg(allow_seconds)::int),
    portal_relink_email = email, updated_at = NOW()
WHERE id = sqlc.arg(id) AND portal_subject IS NOT NULL
RETURNING portal_relink_allowed_until;

-- name: ReopenUserPortalRelink :one
UPDATE users SET
    portal_relink_allowed_until = (NOW() AT TIME ZONE 'UTC') + make_interval(secs => sqlc.arg(allow_seconds)::int),
    portal_relink_email = email, updated_at = NOW()
WHERE id = sqlc.arg(id) AND portal_subject IS NULL AND portal_relink_allowed_until IS NOT NULL
RETURNING portal_relink_allowed_until;

-- name: SetFirstPassword :execrows
UPDATE users SET password_hash = sqlc.arg(password_hash), password_change_required = false, previous_password_hash = NULL, updated_at = NOW()
WHERE id = sqlc.arg(id) AND is_active AND password_hash IS NULL
  AND oidc_sub IS NULL AND oidc_provider IS NULL AND discord_id IS NULL;

-- name: ListActiveSuperadminSignIns :many
SELECT id, (password_hash IS NOT NULL)::BOOLEAN AS has_password, (portal_subject IS NOT NULL)::BOOLEAN AS has_portal, oidc_sub, oidc_provider
FROM users WHERE role = 'superadmin' AND is_active;

-- name: LinkUserPortalWithoutCredential :execrows
UPDATE users SET portal_subject = sqlc.arg('portal_subject'),
    portal_relink_allowed_until = NULL, portal_relink_email = NULL, updated_at = NOW()
WHERE id = sqlc.arg('id') AND portal_subject IS NULL AND is_active
  AND password_hash IS NULL AND NOT tfa_enabled
  AND oidc_sub IS NULL AND oidc_provider IS NULL AND discord_id IS NULL
  AND (oidc_relink_allowed_until IS NULL OR oidc_relink_allowed_until <= (NOW() AT TIME ZONE 'UTC'))
  AND (portal_relink_allowed_until IS NULL
       OR (portal_relink_allowed_until > (NOW() AT TIME ZONE 'UTC') AND email = portal_relink_email));

-- name: GetUserByDiscordID :one
SELECT * FROM users WHERE discord_id = $1;

-- name: GetUserByDiscordIDOrEmail :one
SELECT * FROM users
WHERE discord_id = $1 OR (LOWER(email) = LOWER($2) AND $2 != '')
ORDER BY CASE WHEN discord_id = $1 THEN 0 ELSE 1 END
LIMIT 1;

-- name: GetUserByOidcSubOrEmail :one
-- The "$2 != ''" guard mirrors GetUserByDiscordIDOrEmail. Without it an IdP
-- asserting an empty email participates in the email branch, which is junk
-- input rather than a takeover (the oidc_sub cross-check blocks a second such
-- login) but should not reach account matching at all.
SELECT * FROM users
WHERE oidc_sub = $1 OR (LOWER(email) = LOWER($2) AND $2 != '')
ORDER BY CASE WHEN oidc_sub = $1 THEN 0 ELSE 1 END
LIMIT 1;

-- name: GetUserByUsernameOrEmail :one
SELECT * FROM users
WHERE LOWER(username) = LOWER($1) OR LOWER(email) = LOWER($1)
ORDER BY CASE WHEN LOWER(username) = LOWER($1) THEN 0 ELSE 1 END
LIMIT 1;

-- name: ExistsByUsernameOrEmail :one
SELECT COUNT(*) > 0 FROM users
WHERE (LOWER(username) IN (LOWER(sqlc.arg('username')), LOWER(sqlc.arg('email')))
    OR LOWER(email) IN (LOWER(sqlc.arg('username')), LOWER(sqlc.arg('email'))))
AND (sqlc.narg('exclude_user_id')::text IS NULL OR id != sqlc.narg('exclude_user_id'));

-- name: CountUsers :one
SELECT COUNT(*) FROM users;

-- name: CountSuperadmins :one
SELECT COUNT(*) FROM users WHERE role = 'superadmin' AND is_active = true;

-- name: CountActiveAdmins :one
SELECT COUNT(*) FROM users WHERE role = 'admin' AND is_active = true;

-- name: CountAdmins :one
SELECT COUNT(*) FROM users WHERE role IN ('admin', 'superadmin') AND is_active = true;

-- name: ListUsers :many
SELECT * FROM users ORDER BY username LIMIT $1 OFFSET $2;

-- name: ListActiveUsers :many
SELECT * FROM users WHERE is_active = true ORDER BY username;

-- name: DeleteUser :exec
DELETE FROM users WHERE id = $1;

-- name: UpdatePassword :exec
UPDATE users SET password_hash = $1, password_change_required = false, previous_password_hash = NULL, updated_at = NOW() WHERE id = $2;

-- name: SetTemporaryPassword :exec
UPDATE users SET previous_password_hash = password_hash, password_hash = $2, password_change_required = true, updated_at = NOW() WHERE id = $1;

-- name: UpgradePasswordHash :execrows
UPDATE users SET password_hash = @new_hash, updated_at = NOW() WHERE id = @id AND password_hash = @old_hash;

-- name: UpdateLastLogin :exec
UPDATE users SET last_login = $1 WHERE id = $2;

-- name: CreateUser :exec
INSERT INTO users (
    id, username, email, password_hash, role, is_active, created_at, updated_at,
    tfa_enabled, first_name, last_name, theme_preference, color_theme, email_set_by
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8,
    $9, $10, $11, $12, $13, $14
);

-- name: CreateOidcUser :exec
INSERT INTO users (
    id, username, email, password_hash, role, is_active, created_at, updated_at,
    tfa_enabled, first_name, last_name, theme_preference, color_theme,
    oidc_sub, oidc_provider, avatar_url, email_set_by
) VALUES (
    $1, $2, $3, NULL, $4, true, $5, $6,
    false, $7, $8, 'dark', 'cyber_blue',
    $9, $10, $11, $12
);

-- name: UpdateUserAdminFields :one
UPDATE users SET
    username = COALESCE(sqlc.narg('username')::text, username),
    email = COALESCE(sqlc.narg('email')::text, email),
    email_set_by = CASE WHEN LOWER(sqlc.narg('email')::text) <> LOWER(email) THEN sqlc.arg('email_set_by')::text ELSE email_set_by END,
    first_name = COALESCE(sqlc.narg('first_name')::text, first_name),
    last_name = COALESCE(sqlc.narg('last_name')::text, last_name),
    role = COALESCE(sqlc.narg('role')::text, role),
    is_active = COALESCE(sqlc.narg('is_active')::boolean, is_active),
    updated_at = NOW()
WHERE id = sqlc.arg('id')
RETURNING *;

-- name: LinkUserOidcByEmail :execrows
UPDATE users SET
    oidc_sub = $1, oidc_provider = $2, avatar_url = $3,
    oidc_relink_allowed_until = NULL, oidc_relink_email = NULL, updated_at = NOW()
WHERE id = $4 AND oidc_sub IS NULL AND portal_subject IS NULL AND discord_id IS NULL
  AND password_hash IS NULL AND NOT tfa_enabled
  AND (portal_relink_allowed_until IS NULL OR portal_relink_allowed_until <= (NOW() AT TIME ZONE 'UTC'));

-- name: UpdateUserOidcProvider :exec
UPDATE users SET oidc_provider = $1, updated_at = NOW()
WHERE id = $2;

-- name: ClearUserOidcLinkAllowRelink :one
UPDATE users SET oidc_sub = NULL, oidc_provider = NULL,
    oidc_relink_allowed_until = (NOW() AT TIME ZONE 'UTC') + make_interval(secs => sqlc.arg(allow_seconds)::int),
    oidc_relink_email = email, updated_at = NOW()
WHERE id = sqlc.arg(id)
RETURNING oidc_relink_allowed_until;

-- name: UpdateUserOidcProfile :exec
UPDATE users SET
    avatar_url = COALESCE($1, avatar_url),
    first_name = COALESCE($2, first_name), last_name = COALESCE($3, last_name),
    role = $4, updated_at = NOW(),
    email_set_by = CASE WHEN LOWER(email) = LOWER(sqlc.arg(verified_email)::text) THEN 'sso_verified' ELSE email_set_by END
WHERE id = $5;

-- name: UpdateUserOidcProfileKeepRole :exec
UPDATE users SET
    avatar_url = COALESCE(sqlc.narg('avatar_url'), avatar_url),
    first_name = COALESCE(sqlc.narg('first_name'), first_name), last_name = COALESCE(sqlc.narg('last_name'), last_name),
    email_set_by = CASE WHEN LOWER(email) = LOWER(sqlc.arg('verified_email')::text) THEN 'sso_verified' ELSE email_set_by END,
    updated_at = NOW()
WHERE id = sqlc.arg('id');

-- name: UpdateUserProfile :execrows
UPDATE users SET
    username = COALESCE(sqlc.narg('username')::text, username),
    email = COALESCE(sqlc.narg('email')::text, email),
    email_set_by = CASE WHEN LOWER(sqlc.narg('email')::text) <> LOWER(email) THEN 'self' ELSE email_set_by END,
    first_name = CASE WHEN sqlc.arg('set_first_name')::boolean THEN sqlc.narg('first_name')::text ELSE first_name END,
    last_name = CASE WHEN sqlc.arg('set_last_name')::boolean THEN sqlc.narg('last_name')::text ELSE last_name END,
    updated_at = NOW()
WHERE id = sqlc.arg('id') AND oidc_sub IS NULL AND oidc_provider IS NULL;

-- name: UpdateUserPreferences :exec
UPDATE users SET
    theme_preference = COALESCE(sqlc.narg('theme_preference')::text, theme_preference),
    color_theme = COALESCE(sqlc.narg('color_theme')::text, color_theme),
    ui_preferences = CASE
        WHEN sqlc.narg('ui_preferences')::jsonb IS NULL THEN ui_preferences
        WHEN jsonb_typeof(ui_preferences) = 'object' THEN ui_preferences || sqlc.narg('ui_preferences')::jsonb
        ELSE sqlc.narg('ui_preferences')::jsonb
    END,
    updated_at = NOW()
WHERE id = sqlc.arg('id');

-- name: UpdateTfaSecret :exec
UPDATE users SET tfa_secret = $1, updated_at = NOW() WHERE id = $2;

-- name: UpdateTfaEnabled :exec
UPDATE users SET tfa_enabled = $1, tfa_backup_codes = $2, tfa_enrolment_required = false, updated_at = NOW() WHERE id = $3;

-- name: UpdateTfaBackupCodes :exec
UPDATE users SET tfa_backup_codes = $1, updated_at = NOW() WHERE id = $2;

-- name: DisableTfa :exec
UPDATE users SET tfa_enabled = false, tfa_secret = NULL, tfa_backup_codes = NULL, updated_at = NOW() WHERE id = $1;

-- name: CreateDiscordUser :exec
INSERT INTO users (
    id, username, email, password_hash, role, is_active, created_at, updated_at,
    tfa_enabled, first_name, last_name, theme_preference, color_theme,
    discord_id, discord_username, discord_avatar, discord_linked_at, email_set_by
) VALUES (
    $1, $2, $3, NULL, $4, true, $5, $6,
    false, $7, $8, 'dark', 'cyber_blue',
    $9, $10, $11, $12, 'self'
);

-- name: LinkUserDiscordIfUnlinked :execrows
UPDATE users SET
    discord_id = $1, discord_username = $2, discord_avatar = $3,
    discord_linked_at = $4, updated_at = NOW()
WHERE id = $5 AND COALESCE(discord_id, '') = '';

-- name: AdoptUserDiscordByEmail :execrows
UPDATE users SET
    discord_id = sqlc.arg(discord_id), discord_username = sqlc.arg(discord_username), discord_avatar = sqlc.narg(discord_avatar),
    discord_linked_at = sqlc.arg(discord_linked_at), updated_at = NOW()
WHERE id = sqlc.arg(id) AND discord_id IS NULL AND portal_subject IS NULL
  AND oidc_sub IS NULL AND oidc_provider IS NULL AND password_hash IS NULL AND NOT tfa_enabled
  AND email_set_by IS DISTINCT FROM 'sso_verified'
  AND (portal_relink_allowed_until IS NULL OR portal_relink_allowed_until <= (NOW() AT TIME ZONE 'UTC'))
  AND (oidc_relink_allowed_until IS NULL OR oidc_relink_allowed_until <= (NOW() AT TIME ZONE 'UTC'));

-- name: UpdateUserDiscordUnlink :exec
UPDATE users SET
    discord_id = NULL, discord_username = NULL, discord_avatar = NULL,
    discord_linked_at = NULL, updated_at = NOW()
WHERE id = $1;

-- name: UpdateUserDiscordProfile :exec
UPDATE users SET
    discord_username = $1, discord_avatar = $2, updated_at = NOW()
WHERE id = $3 AND discord_id = $4;

-- name: SetNewsletterSubscribed :exec
UPDATE users SET newsletter_subscribed = true, newsletter_subscribed_at = NOW(), updated_at = NOW() WHERE id = $1;

-- name: ResetUserTfa :one
UPDATE users SET tfa_enabled = false, tfa_secret = NULL, tfa_backup_codes = NULL,
    tfa_enrolment_required = (password_hash IS NOT NULL AND oidc_sub IS NULL AND oidc_provider IS NULL), updated_at = NOW()
WHERE id = $1 AND tfa_enabled = true
RETURNING tfa_enrolment_required;

-- name: ConsumeTfaBackupCode :execrows
UPDATE users SET tfa_backup_codes = sqlc.arg(new_codes), updated_at = NOW()
WHERE id = sqlc.arg(id) AND tfa_backup_codes = sqlc.arg(old_codes)::TEXT;

-- name: LinkUserOidcIfUnlinked :execrows
UPDATE users SET
    oidc_sub = $1, oidc_provider = $2, avatar_url = COALESCE($3, avatar_url),
    oidc_relink_allowed_until = NULL, oidc_relink_email = NULL, updated_at = NOW()
WHERE id = $4 AND oidc_sub IS NULL AND portal_subject IS NULL;

-- name: LinkUserOidcByRelinkAllowance :execrows
UPDATE users SET
    oidc_sub = $1, oidc_provider = $2, avatar_url = COALESCE($3, avatar_url),
    oidc_relink_allowed_until = NULL, oidc_relink_email = NULL, updated_at = NOW()
WHERE id = $4 AND oidc_sub IS NULL AND portal_subject IS NULL AND is_active
  AND oidc_relink_allowed_until > (NOW() AT TIME ZONE 'UTC')
  AND COALESCE(email_set_by, 'sso_verified') = 'sso_verified'
  AND LOWER(email) = LOWER(oidc_relink_email)
  AND LOWER(oidc_relink_email) = LOWER(sqlc.arg(claim_email)::text);

-- name: ClearUserOidcRelinkAllowance :exec
UPDATE users SET oidc_relink_allowed_until = NULL, oidc_relink_email = NULL
WHERE id = $1 AND oidc_relink_allowed_until IS NOT NULL;

-- name: ConfirmUserEmail :execrows
UPDATE users SET email_set_by = 'admin', updated_at = NOW()
WHERE id = sqlc.arg(id) AND email = sqlc.arg(email) AND is_active AND email_set_by IS NULL;
