-- name: CreateSession :exec
INSERT INTO user_sessions (
    id, user_id, refresh_token, access_token_hash, ip_address, user_agent,
    device_fingerprint, device_id, last_activity, expires_at, created_at, is_revoked,
    tfa_remember_me, tfa_bypass_until, login_count, last_login_ip, authenticated_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, false, $12, $13, 1, $14, $11);

-- name: FindSessionWithTfaBypass :one
SELECT id, user_id, refresh_token, access_token_hash, ip_address, user_agent,
    device_fingerprint, last_activity, expires_at, created_at, is_revoked,
    tfa_remember_me, tfa_bypass_until, login_count, last_login_ip, authenticated_at
FROM user_sessions
WHERE user_id = $1 AND device_fingerprint = $2 AND tfa_remember_me = true
  AND tfa_bypass_until > NOW() AND is_revoked = false AND expires_at > NOW()
ORDER BY last_activity DESC
LIMIT 1;

-- name: FindSessionByUserAndDevice :one
SELECT id, user_id, refresh_token, access_token_hash, ip_address, user_agent,
    device_fingerprint, device_id, last_activity, expires_at, created_at, is_revoked,
    tfa_remember_me, tfa_bypass_until, login_count, last_login_ip, authenticated_at
FROM user_sessions
WHERE user_id = $1 AND device_fingerprint = $2 AND is_revoked = false AND expires_at > NOW()
ORDER BY last_activity DESC
LIMIT 1;

-- name: FindSessionByUserAndDeviceID :one
SELECT id, user_id, refresh_token, access_token_hash, ip_address, user_agent,
    device_fingerprint, device_id, last_activity, expires_at, created_at, is_revoked,
    tfa_remember_me, tfa_bypass_until, login_count, last_login_ip, authenticated_at
FROM user_sessions
WHERE user_id = $1 AND device_id = $2 AND device_id IS NOT NULL
  AND is_revoked = false AND expires_at > NOW()
ORDER BY last_activity DESC
LIMIT 1;

-- name: UpdateSessionOnLogin :exec
UPDATE user_sessions SET
    refresh_token = $2,
    last_activity = $3,
    expires_at = $4,
    ip_address = $5,
    user_agent = $6,
    last_login_ip = $7,
    tfa_remember_me = $8,
    tfa_bypass_until = $9,
    device_id = COALESCE($10, device_id),
    login_count = login_count + 1,
    authenticated_at = $3
WHERE id = $1 AND user_id = $11;

-- name: GetSessionByRefreshToken :one
SELECT id, user_id, refresh_token, access_token_hash, ip_address, user_agent,
    device_fingerprint, device_id, last_activity, expires_at, created_at, is_revoked,
    tfa_remember_me, tfa_bypass_until, login_count, last_login_ip, authenticated_at
FROM user_sessions
WHERE (refresh_token = sqlc.arg(refresh_token_hash)::text OR (refresh_token = sqlc.arg(refresh_token)::text AND refresh_token !~ '^[0-9a-f]{64}$'))
  AND is_revoked = false AND expires_at > NOW();

-- name: HashSessionRefreshToken :exec
UPDATE user_sessions SET refresh_token = sqlc.arg(refresh_token_hash)::text WHERE id = sqlc.arg(id) AND refresh_token = sqlc.arg(refresh_token)::text;

-- name: HashStoredRefreshTokens :exec
UPDATE user_sessions SET refresh_token = encode(sha256(convert_to(refresh_token, 'UTF8')), 'hex')
WHERE refresh_token !~ '^[0-9a-f]{64}$';

-- name: GetSessionByID :one
SELECT id, user_id, refresh_token, access_token_hash, ip_address, user_agent,
    device_fingerprint, device_id, last_activity, expires_at, created_at, is_revoked,
    tfa_remember_me, tfa_bypass_until, login_count, last_login_ip, authenticated_at
FROM user_sessions WHERE id = $1 AND user_id = $2 AND is_revoked = false AND expires_at > NOW();

-- name: ListSessionsByUserID :many
SELECT id, user_id, refresh_token, access_token_hash, ip_address, user_agent,
    device_fingerprint, device_id, last_activity, expires_at, created_at, is_revoked,
    tfa_remember_me, tfa_bypass_until, login_count, last_login_ip, authenticated_at
FROM user_sessions WHERE user_id = $1 AND is_revoked = false AND expires_at > NOW() ORDER BY last_activity DESC;

-- name: RevokeSessionByID :exec
UPDATE user_sessions SET is_revoked = true WHERE id = $1 AND user_id = $2;

-- name: RevokeAllSessionsForUserExcept :exec
UPDATE user_sessions SET is_revoked = true WHERE user_id = $1 AND id != $2;

-- name: RevokeAllSessionsForUser :exec
UPDATE user_sessions SET is_revoked = true WHERE user_id = $1;

-- name: UpdateSessionActivity :exec
UPDATE user_sessions SET last_activity = NOW() WHERE id = $1;

-- name: CountTfaRememberSessionsByUser :one
SELECT COUNT(*) FROM user_sessions
WHERE user_id = $1 AND tfa_remember_me = true AND is_revoked = false AND expires_at > NOW();

-- name: DeleteOldestTfaRememberSession :exec
DELETE FROM user_sessions us
WHERE us.id = (
    SELECT s.id FROM user_sessions s
    WHERE s.user_id = $1 AND s.tfa_remember_me = true AND s.is_revoked = false AND s.expires_at > NOW()
    ORDER BY s.last_activity ASC
    LIMIT 1
);

-- name: DeleteExpiredSessions :exec
DELETE FROM user_sessions WHERE expires_at < NOW() OR is_revoked = true;

-- name: GetSessionAuthState :one
SELECT s.last_activity,
    (u.tfa_enrolment_required AND u.password_hash IS NOT NULL AND u.oidc_sub IS NULL AND u.oidc_provider IS NULL)::BOOLEAN AS tfa_enrolment_pending,
    (u.password_change_required AND u.password_hash IS NOT NULL)::BOOLEAN AS password_change_pending
FROM user_sessions s JOIN users u ON u.id = s.user_id
WHERE s.id = $1 AND s.user_id = $2 AND s.is_revoked = false AND s.expires_at > NOW() AND u.is_active = true;

-- name: GetSessionReauthState :one
SELECT (authenticated_at IS NOT NULL AND authenticated_at > NOW() - make_interval(secs => sqlc.arg(max_age_seconds)::int))::BOOLEAN AS fresh,
    authenticated_at
FROM user_sessions
WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id) AND NOT is_revoked AND expires_at > NOW()
FOR SHARE;
