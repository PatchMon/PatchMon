-- name: ListUserApiTokens :many
SELECT id, name, scopes, created_at, expires_at, last_used_at
FROM user_api_tokens
WHERE user_id = $1
ORDER BY created_at DESC;

-- name: GetUserApiTokenByHash :one
SELECT t.id, t.scopes, t.expires_at, t.last_used_at,
       u.id AS u_id, u.role AS u_role, u.is_active AS u_is_active,
       (u.tfa_enrolment_required AND u.password_hash IS NOT NULL AND u.oidc_sub IS NULL AND u.oidc_provider IS NULL)::BOOLEAN AS tfa_enrolment_pending,
       (u.password_change_required AND u.password_hash IS NOT NULL)::BOOLEAN AS password_change_pending
FROM user_api_tokens t
JOIN users u ON u.id = t.user_id
WHERE t.token_hash = $1;

-- name: LockUserForApiTokens :one
SELECT id FROM users WHERE id = $1 AND is_active FOR UPDATE;

-- name: CountUserApiTokens :one
SELECT COUNT(*) FROM user_api_tokens WHERE user_id = $1;

-- name: CreateUserApiToken :one
INSERT INTO user_api_tokens (id, user_id, name, token_hash, scopes, expires_at)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING id, name, scopes, created_at, expires_at, last_used_at;

-- name: DeleteUserApiToken :execrows
DELETE FROM user_api_tokens WHERE id = $1 AND user_id = $2;

-- name: DeleteAllUserApiTokens :exec
DELETE FROM user_api_tokens WHERE user_id = $1;

-- name: UpdateUserApiTokenLastUsed :exec
UPDATE user_api_tokens SET last_used_at = NOW() WHERE id = $1;
