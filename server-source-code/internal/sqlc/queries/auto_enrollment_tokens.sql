-- name: ListAutoEnrollmentTokens :many
SELECT
    t.id, t.token_name, t.token_key, t.is_active,
    t.allowed_ip_ranges, t.max_hosts_per_day, t.hosts_created_today,
    t.last_used_at, t.expires_at, t.created_at, t.default_host_group_id,
    t.metadata, t.scopes, t.allowed_host_group_ids,
    hg.id   AS hg_id,   COALESCE(left(hg.name, 255), '')::text AS hg_name,   hg.color AS hg_color,
    u.id    AS u_id,     COALESCE(left(u.username, 255), '')::text AS u_username,
    COALESCE(left(u.first_name, 255), '')::text AS u_first_name, COALESCE(left(u.last_name, 255), '')::text AS u_last_name
FROM auto_enrollment_tokens t
LEFT JOIN host_groups hg ON hg.id = t.default_host_group_id
LEFT JOIN users u ON u.id = t.created_by_user_id
ORDER BY t.created_at DESC;

-- name: GetAutoEnrollmentTokenByID :one
SELECT
    t.id, t.token_name, t.token_key, t.is_active,
    t.allowed_ip_ranges, t.max_hosts_per_day, t.hosts_created_today,
    t.last_used_at, t.expires_at, t.created_at, t.updated_at,
    t.default_host_group_id, t.metadata, t.scopes, t.allowed_host_group_ids, t.created_by_user_id,
    hg.id   AS hg_id,   hg.name AS hg_name,   hg.color AS hg_color,
    u.id    AS u_id,     u.username AS u_username,
    u.first_name AS u_first_name, u.last_name AS u_last_name
FROM auto_enrollment_tokens t
LEFT JOIN host_groups hg ON hg.id = t.default_host_group_id
LEFT JOIN users u ON u.id = t.created_by_user_id
WHERE t.id = $1;

-- name: GetAutoEnrollmentTokenByKey :one
SELECT * FROM auto_enrollment_tokens WHERE token_key = $1;

-- name: CreateAutoEnrollmentToken :exec
INSERT INTO auto_enrollment_tokens (
    id, token_name, token_key, token_secret,
    created_by_user_id, is_active, allowed_ip_ranges,
    max_hosts_per_day, default_host_group_id,
    expires_at, metadata, scopes, updated_at, allowed_host_group_ids
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14);

-- name: UpdateAutoEnrollmentToken :exec
UPDATE auto_enrollment_tokens SET
    token_name = $1,
    is_active = $2,
    max_hosts_per_day = $3,
    allowed_ip_ranges = $4,
    expires_at = $5,
    default_host_group_id = $6,
    scopes = $7,
    updated_at = $8,
    allowed_host_group_ids = $10
WHERE id = $9;

-- name: DeleteAutoEnrollmentToken :exec
DELETE FROM auto_enrollment_tokens WHERE id = $1;

-- name: GetAutoEnrollmentTokenRaw :one
SELECT * FROM auto_enrollment_tokens WHERE id = $1;

-- name: GetAutoEnrollmentTokenForUpdate :one
SELECT * FROM auto_enrollment_tokens WHERE id = $1 FOR UPDATE;

-- name: UpdateAutoEnrollmentTokenLastUsedAt :exec
UPDATE auto_enrollment_tokens SET last_used_at = NOW() WHERE id = $1;

-- name: AutoEnrollmentDailyLimitReached :one
SELECT (max_hosts_per_day > 0 AND last_reset_date >= CURRENT_DATE AND hosts_created_today >= max_hosts_per_day)::BOOLEAN
FROM auto_enrollment_tokens WHERE id = $1;

-- name: AutoEnrollmentTokenUsable :one
SELECT EXISTS (SELECT 1 FROM auto_enrollment_tokens WHERE id = $1 AND is_active AND (expires_at IS NULL OR expires_at > NOW()));

-- name: ReserveAutoEnrollmentHost :execrows
UPDATE auto_enrollment_tokens SET
    hosts_created_today = CASE WHEN last_reset_date::date < CURRENT_DATE THEN 1 ELSE hosts_created_today + 1 END,
    last_reset_date = CASE WHEN last_reset_date::date < CURRENT_DATE THEN CURRENT_DATE ELSE last_reset_date END,
    last_used_at = NOW()
WHERE id = $1 AND is_active AND (expires_at IS NULL OR expires_at > NOW())
  AND (max_hosts_per_day <= 0 OR last_reset_date < CURRENT_DATE OR hosts_created_today < max_hosts_per_day);

-- name: ListActiveTokensCreatedByUser :many
SELECT id, token_name, metadata, expires_at
FROM auto_enrollment_tokens
WHERE created_by_user_id = $1 AND is_active AND (expires_at IS NULL OR expires_at > NOW())
ORDER BY created_at, id;

-- name: GroupHasEnrolmentToken :one
SELECT EXISTS (SELECT 1 FROM auto_enrollment_tokens WHERE default_host_group_id = @host_group_id::TEXT);
