-- name: ListWorkspaces :many
SELECT * FROM msp_workspaces ORDER BY lower(name), created_at, id;

-- name: HasWorkspaces :one
SELECT EXISTS (SELECT 1 FROM msp_workspaces);

-- name: SetWorkspaceUsage :exec
UPDATE msp_workspaces SET usage = $2, counted_at = $3 WHERE id = $1;

-- name: GetWorkspace :one
SELECT * FROM msp_workspaces WHERE id = $1;

-- name: InsertWorkspace :one
INSERT INTO msp_workspaces (id, name, address, state, database_name, password_enc, admin_username, admin_email, admin_first_name, admin_last_name, admin_password_hash, created_by_user_id)
VALUES ($1, $2, $3, 'creating', $4, $5, $6, $7, $8, $9, $10, $11)
RETURNING *;

-- name: FinishWorkspaceStep :one
UPDATE msp_workspaces SET done = array_append(array_remove(done, sqlc.arg(step)::text), sqlc.arg(step)::text), last_error = NULL, updated_at = NOW()
WHERE id = sqlc.arg(id) AND state = 'creating'
RETURNING *;

-- name: FailWorkspace :exec
UPDATE msp_workspaces SET last_error = $2, updated_at = NOW() WHERE id = $1;

-- name: MoveWorkspace :one
UPDATE msp_workspaces SET state = sqlc.arg(to_state)::text, last_error = NULL, updated_at = NOW(),
    active_at = CASE WHEN sqlc.arg(to_state)::text = 'active' THEN COALESCE(active_at, NOW()) ELSE active_at END,
    suspended_at = CASE sqlc.arg(to_state)::text WHEN 'suspended' THEN COALESCE(suspended_at, NOW()) WHEN 'active' THEN NULL ELSE suspended_at END,
    deleted_at = CASE WHEN sqlc.arg(to_state)::text IN ('deleted', 'released') THEN COALESCE(deleted_at, NOW()) ELSE deleted_at END,
    password_enc = CASE WHEN sqlc.arg(to_state)::text IN ('deleted', 'released') THEN NULL ELSE password_enc END,
    admin_password_hash = CASE WHEN sqlc.arg(to_state)::text = 'creating' THEN admin_password_hash ELSE NULL END
WHERE id = sqlc.arg(id) AND state = ANY(sqlc.arg(from_states)::text[])
RETURNING *;

-- name: ResetWorkspaceAdministratorStep :one
UPDATE msp_workspaces SET admin_password_hash = $2, done = array_remove(done, 'administrator'), last_error = NULL, updated_at = NOW()
WHERE id = $1 AND state = 'creating'
RETURNING *;

-- name: PrepareWorkspaceSettings :execrows
UPDATE settings SET server_url = $1, server_protocol = 'https', server_host = $2, server_port = 443, signup_enabled = false,
    metrics_enabled = false, show_github_version_on_login = false, update_available = false, latest_version = NULL, updated_at = NOW();

-- name: SetFirstAdministratorPassword :one
UPDATE users SET password_hash = $2, previous_password_hash = NULL, password_change_required = true, tfa_enrolment_required = NOT tfa_enabled, updated_at = NOW()
WHERE username = $1
RETURNING id;

-- Only while nobody has ever signed in: later it would be a way in for the staff of the server.
-- name: RenewFirstAdministratorPassword :one
UPDATE users SET password_hash = $2, updated_at = NOW()
WHERE users.username = $1 AND users.password_change_required AND users.is_active
    AND NOT EXISTS (SELECT 1 FROM users u WHERE u.last_login IS NOT NULL) AND NOT EXISTS (SELECT 1 FROM user_sessions)
RETURNING id;

-- name: WorkspaceSignedIn :one
SELECT (EXISTS (SELECT 1 FROM users WHERE last_login IS NOT NULL) OR EXISTS (SELECT 1 FROM user_sessions))::boolean AS signed_in;
