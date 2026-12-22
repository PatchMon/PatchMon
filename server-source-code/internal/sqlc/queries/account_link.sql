-- name: GetAccountLinkServer :one
SELECT * FROM account_link_server WHERE id = 1;

-- name: SaveAccountLinkRegistration :execrows
INSERT INTO account_link_server AS s (
    id, revision, status, client_id, client_secret_enc, portal_origin, return_origin, company, cluster_id,
    proof_due_at, last_ok_at, last_error, updated_at
) VALUES (
    1, 1, 'active', sqlc.arg(client_id)::text, sqlc.arg(client_secret_enc)::text, sqlc.arg(portal_origin)::text, sqlc.arg(return_origin)::text,
    sqlc.narg(company)::text, sqlc.narg(cluster_id)::text, sqlc.narg(proof_due_at)::timestamp, sqlc.arg(now)::timestamp, NULL, sqlc.arg(now)::timestamp
)
ON CONFLICT (id) DO UPDATE SET
    revision = s.revision + 1, status = 'active', client_id = EXCLUDED.client_id, client_secret_enc = EXCLUDED.client_secret_enc,
    portal_origin = EXCLUDED.portal_origin, return_origin = EXCLUDED.return_origin, company = EXCLUDED.company,
    cluster_id = COALESCE(EXCLUDED.cluster_id, s.cluster_id), proof_due_at = EXCLUDED.proof_due_at,
    last_ok_at = EXCLUDED.last_ok_at, last_error = NULL, updated_at = EXCLUDED.updated_at
WHERE s.revision = sqlc.arg(expected_revision)::bigint AND s.status <> 'copied';

-- name: RecordAccountLinkServerOK :exec
UPDATE account_link_server SET
    proof_due_at = COALESCE(sqlc.narg(proof_due_at)::timestamp, proof_due_at), company = COALESCE(sqlc.narg(company)::text, company),
    last_ok_at = sqlc.arg(now)::timestamp, last_error = NULL, updated_at = sqlc.arg(now)::timestamp
WHERE id = 1 AND status = 'active' AND client_id = sqlc.arg(client_id)::text;

-- name: RecordAccountLinkServerError :exec
INSERT INTO account_link_server AS s (id, last_error, updated_at) VALUES (1, sqlc.arg(last_error)::text, sqlc.arg(now)::timestamp)
ON CONFLICT (id) DO UPDATE SET last_error = EXCLUDED.last_error, updated_at = EXCLUDED.updated_at;

-- name: SetAccountLinkServerReconnect :execrows
UPDATE account_link_server SET revision = revision + 1, status = 'reconnect', client_secret_enc = NULL,
    last_error = sqlc.arg(last_error)::text, updated_at = sqlc.arg(now)::timestamp
WHERE id = 1 AND status = 'active' AND client_id = sqlc.arg(client_id)::text;

-- name: SetAccountLinkCluster :exec
UPDATE account_link_server SET cluster_id = sqlc.arg(cluster_id)::text
WHERE id = 1 AND status <> 'copied' AND (cluster_id IS NULL OR client_id IS NULL);

-- name: SetAccountLinkServerCopied :execrows
UPDATE account_link_server SET revision = revision + 1, status = 'copied', client_id = NULL, client_secret_enc = NULL, proof_serial_enc = NULL,
    company = NULL, proof_due_at = NULL, updated_at = sqlc.arg(now)::timestamp
WHERE id = 1 AND status <> 'copied' AND client_id IS NOT NULL AND cluster_id IS NOT NULL AND cluster_id <> sqlc.arg(cluster_id)::text;

-- name: MoveAccountLinkCluster :execrows
UPDATE account_link_server SET revision = revision + 1, status = 'none', client_id = NULL, client_secret_enc = NULL, proof_serial_enc = NULL,
    company = NULL, proof_due_at = NULL, last_error = NULL, cluster_id = sqlc.arg(cluster_id)::text, updated_at = sqlc.arg(now)::timestamp
WHERE id = 1 AND cluster_id = sqlc.arg(from_cluster_id)::text AND cluster_id <> sqlc.arg(cluster_id)::text;

-- name: LockAccountLinkServerClient :one
SELECT client_id FROM account_link_server WHERE id = 1 AND status = 'active' AND client_id = sqlc.arg(client_id)::text FOR SHARE;

-- name: GetAccountLinkUser :one
SELECT * FROM account_link_users WHERE user_id = $1;

-- name: LockAccountLinkSession :one
SELECT u.email, u.portal_subject,
    (u.tfa_enrolment_required AND u.password_hash IS NOT NULL AND u.oidc_sub IS NULL AND u.oidc_provider IS NULL)::BOOLEAN AS tfa_enrolment_pending,
    (u.password_change_required AND u.password_hash IS NOT NULL)::BOOLEAN AS password_change_pending
FROM user_sessions s JOIN users u ON u.id = s.user_id
WHERE s.id = sqlc.arg(session_id) AND s.user_id = sqlc.arg(user_id) AND s.is_revoked = false AND s.expires_at > NOW() AND u.is_active = true
FOR SHARE OF s;

-- name: SaveAccountLinkUser :one
INSERT INTO account_link_users AS l (
    user_id, client_id, grant_id, status, origin, contact_email, linked_user_email, scopes,
    access_token_enc, access_expires_at, refresh_token_enc, refresh_expires_at, created_at, updated_at, browser_key, contact_subject
) VALUES (
    sqlc.arg(user_id), sqlc.arg(client_id), sqlc.arg(grant_id), 'linked', sqlc.arg(origin), sqlc.arg(contact_email), sqlc.arg(linked_user_email), sqlc.arg(scopes),
    sqlc.arg(access_token_enc)::text, sqlc.arg(access_expires_at)::timestamp, sqlc.arg(refresh_token_enc)::text, sqlc.arg(refresh_expires_at)::timestamp,
    sqlc.arg(now)::timestamp, sqlc.arg(now)::timestamp, sqlc.arg(browser_key), sqlc.arg(contact_subject)::text
)
ON CONFLICT (user_id) DO UPDATE SET
    client_id = EXCLUDED.client_id, grant_id = EXCLUDED.grant_id, status = EXCLUDED.status, origin = EXCLUDED.origin,
    contact_email = EXCLUDED.contact_email, linked_user_email = EXCLUDED.linked_user_email, scopes = EXCLUDED.scopes,
    access_token_enc = EXCLUDED.access_token_enc, access_expires_at = EXCLUDED.access_expires_at,
    refresh_token_enc = EXCLUDED.refresh_token_enc, refresh_expires_at = EXCLUDED.refresh_expires_at,
    created_at = EXCLUDED.created_at, updated_at = EXCLUDED.updated_at, contact_subject = EXCLUDED.contact_subject,
    browser_key = CASE WHEN l.contact_subject = EXCLUDED.contact_subject THEN l.browser_key ELSE EXCLUDED.browser_key END
RETURNING l.browser_key;

-- name: SaveAccountLinkRefresh :execrows
UPDATE account_link_users SET scopes = sqlc.arg(scopes),
    access_token_enc = sqlc.arg(access_token_enc)::text, access_expires_at = sqlc.arg(access_expires_at)::timestamp,
    refresh_token_enc = sqlc.arg(refresh_token_enc)::text, refresh_expires_at = sqlc.arg(refresh_expires_at)::timestamp,
    updated_at = sqlc.arg(now)::timestamp
WHERE user_id = sqlc.arg(user_id) AND grant_id = sqlc.arg(grant_id) AND status = 'linked'
  AND refresh_token_enc = sqlc.arg(sent_refresh_token_enc)::text;

-- name: SetAccountLinkUserScopes :exec
UPDATE account_link_users SET scopes = sqlc.arg(scopes), updated_at = sqlc.arg(now)::timestamp
WHERE user_id = sqlc.arg(user_id) AND grant_id = sqlc.arg(grant_id) AND status = 'linked' AND scopes = sqlc.arg(held_scopes);

-- name: SetAccountLinkUserReconnect :execrows
UPDATE account_link_users SET status = 'reconnect', access_token_enc = NULL, access_expires_at = NULL,
    refresh_token_enc = NULL, refresh_expires_at = NULL, updated_at = sqlc.arg(now)::timestamp
WHERE user_id = sqlc.arg(user_id) AND grant_id = sqlc.arg(grant_id) AND status = 'linked';

-- name: SetAccountLinkUsersReconnectExcept :exec
UPDATE account_link_users SET status = 'reconnect', access_token_enc = NULL, access_expires_at = NULL,
    refresh_token_enc = NULL, refresh_expires_at = NULL, updated_at = sqlc.arg(now)::timestamp
WHERE client_id <> sqlc.arg(client_id)::text AND status = 'linked';

-- name: ExpireAccountLinkUsers :exec
UPDATE account_link_users SET status = 'reconnect', access_token_enc = NULL, access_expires_at = NULL,
    refresh_token_enc = NULL, refresh_expires_at = NULL, updated_at = sqlc.arg(now)::timestamp
WHERE status = 'linked' AND refresh_expires_at <= sqlc.arg(now)::timestamp;

-- name: DeleteAccountLinkUser :exec
DELETE FROM account_link_users WHERE user_id = $1;

-- name: DeleteAccountLinkUsersWithoutPermission :exec
DELETE FROM account_link_users l USING users u
WHERE u.id = l.user_id AND NOT EXISTS (
    SELECT 1 FROM role_permissions p WHERE p.role = u.role AND (p.can_manage_billing OR p.can_use_support)
);

-- name: DeleteAllAccountLinkUsers :exec
DELETE FROM account_link_users;

-- name: AddAccountLinkOutboxGrant :exec
INSERT INTO account_link_outbox (kind, client_id, user_id, token_enc) VALUES ('grant', sqlc.arg(client_id), sqlc.arg(user_id)::text, sqlc.arg(token_enc)::text);

-- name: ListAccountLinkOutboxDue :many
SELECT * FROM account_link_outbox WHERE next_attempt_at <= sqlc.arg(now)::timestamp ORDER BY next_attempt_at, id LIMIT sqlc.arg(max_rows);

-- name: RetryAccountLinkOutbox :exec
UPDATE account_link_outbox SET attempts = attempts + 1, next_attempt_at = sqlc.arg(next_attempt_at)::timestamp WHERE id = sqlc.arg(id);

-- name: DeleteAccountLinkOutbox :exec
DELETE FROM account_link_outbox WHERE id = $1;

-- name: DeleteAccountLinkOutboxExcept :exec
DELETE FROM account_link_outbox WHERE client_id <> sqlc.arg(client_id)::text AND (kind = 'grant' OR sqlc.arg(client_id)::text = '');

-- name: DeleteAllAccountLinkOutbox :exec
DELETE FROM account_link_outbox;

-- name: DeleteAccountLinkOutboxBefore :exec
DELETE FROM account_link_outbox WHERE created_at < sqlc.arg(before)::timestamp;

-- name: AddAccountLinkOutboxEnrolment :exec
INSERT INTO account_link_outbox (kind, client_id, user_id, enrolment_id) VALUES ('enrolment', sqlc.arg(client_id), sqlc.arg(user_id)::text, sqlc.arg(enrolment_id)::text);

-- name: GetAccountLinkEnrolment :one
SELECT * FROM account_link_enrolments WHERE user_id = $1;

-- name: LockAccountLinkEnrolment :one
SELECT * FROM account_link_enrolments WHERE user_id = $1 FOR UPDATE;

-- name: SaveAccountLinkEnrolment :exec
INSERT INTO account_link_enrolments (user_id, client_id, enrolment_id, status, expires_at)
VALUES (sqlc.arg(user_id), sqlc.arg(client_id), sqlc.arg(enrolment_id), 'enrolling', sqlc.arg(expires_at)::timestamp)
ON CONFLICT (user_id) DO UPDATE SET
    client_id = EXCLUDED.client_id, enrolment_id = EXCLUDED.enrolment_id, status = EXCLUDED.status, expires_at = EXCLUDED.expires_at, unresolved = false;

-- name: SetAccountLinkEnrolmentExpiry :execrows
UPDATE account_link_enrolments SET expires_at = sqlc.arg(expires_at)::timestamp
WHERE user_id = sqlc.arg(user_id) AND enrolment_id = sqlc.arg(enrolment_id) AND status = 'enrolling';

-- name: SetAccountLinkEnrolmentUnresolved :execrows
UPDATE account_link_enrolments SET unresolved = sqlc.arg(unresolved)
WHERE user_id = sqlc.arg(user_id) AND enrolment_id = sqlc.arg(enrolment_id) AND status = 'enrolling';

-- name: SetAccountLinkEnrolmentWaiting :execrows
UPDATE account_link_enrolments SET status = 'awaiting_owner', expires_at = sqlc.arg(expires_at)::timestamp, unresolved = false
WHERE user_id = sqlc.arg(user_id) AND enrolment_id = sqlc.arg(enrolment_id) AND status = 'enrolling';

-- name: GetAccountLinkEnrolmentWait :one
SELECT * FROM account_link_enrolment_waits
WHERE user_id = sqlc.arg(user_id) AND known AND open_until > sqlc.arg(now)::timestamp ORDER BY open_until DESC LIMIT 1;

-- name: DoubtAccountLinkEnrolmentWaits :exec
UPDATE account_link_enrolment_waits w SET known = false FROM account_link_enrolments e
WHERE e.user_id = w.user_id AND e.unresolved AND (e.user_id = sqlc.narg(user_id)::text OR (sqlc.narg(user_id)::text IS NULL AND e.status = 'enrolling' AND e.expires_at < sqlc.arg(codes_before)::timestamp));

-- name: KeepAccountLinkEnrolments :exec
INSERT INTO account_link_enrolment_waits (enrolment_id, user_id, client_id, open_until, known)
SELECT e.enrolment_id, e.user_id, e.client_id,
    CASE WHEN e.status = 'awaiting_owner' THEN e.expires_at ELSE LEAST(e.expires_at, sqlc.arg(now)::timestamp) + INTERVAL '14 days' END, e.status = 'awaiting_owner'
FROM account_link_enrolments e WHERE (e.user_id = sqlc.narg(user_id)::text OR (sqlc.narg(user_id)::text IS NULL AND e.status = 'enrolling' AND e.expires_at < sqlc.arg(codes_before)::timestamp))
ON CONFLICT (enrolment_id) DO NOTHING;

-- name: DeleteAccountLinkEnrolment :execrows
DELETE FROM account_link_enrolments WHERE user_id = sqlc.arg(user_id) AND enrolment_id = sqlc.arg(enrolment_id);

-- name: DeleteAccountLinkEnrolmentsOfUser :exec
DELETE FROM account_link_enrolments WHERE user_id = $1;

-- name: DeleteAccountLinkEnrolmentWaitsOfUser :exec
DELETE FROM account_link_enrolment_waits WHERE user_id = $1;

-- name: DeleteAllAccountLinkEnrolments :exec
DELETE FROM account_link_enrolments;

-- name: DeleteAllAccountLinkEnrolmentWaits :exec
DELETE FROM account_link_enrolment_waits;

-- name: DeleteEndedAccountLinkEnrolments :exec
DELETE FROM account_link_enrolments e
WHERE (e.status = 'enrolling' AND e.expires_at < sqlc.arg(codes_before)::timestamp)
   OR (e.status = 'awaiting_owner' AND e.expires_at < sqlc.arg(now)::timestamp)
   OR NOT EXISTS (SELECT 1 FROM users u JOIN role_permissions p ON p.role = u.role WHERE u.id = e.user_id AND p.can_use_support);

-- name: DeleteEndedAccountLinkEnrolmentWaits :exec
DELETE FROM account_link_enrolment_waits w
WHERE w.open_until < sqlc.arg(now)::timestamp
   OR NOT EXISTS (SELECT 1 FROM users u JOIN role_permissions p ON p.role = u.role WHERE u.id = w.user_id AND p.can_use_support);
