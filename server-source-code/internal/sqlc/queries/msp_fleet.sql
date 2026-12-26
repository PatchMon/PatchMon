-- name: InsertFleetClient :exec
INSERT INTO msp_fleet_clients (id, name, created_by_user_id, created_at) VALUES ($1, $2, $3, $4);

-- name: LockFleetClient :one
SELECT * FROM msp_fleet_clients WHERE id = $1 AND removed_at IS NULL FOR UPDATE;

-- name: RemoveFleetClient :exec
UPDATE msp_fleet_clients SET removed_at = $2 WHERE id = $1 AND removed_at IS NULL;

-- name: ListFleetClients :many
SELECT * FROM msp_fleet_clients WHERE removed_at IS NULL AND (sqlc.narg(id)::text IS NULL OR id = sqlc.narg(id)) ORDER BY LOWER(name), id;

-- name: InsertFleetCode :exec
INSERT INTO msp_fleet_codes (id, client_id, secret_hash, confirms_itself, created_by_user_id, created_at, expires_at)
VALUES ($1, $2, $3, $4, $5, $6, $7);

-- name: FindFleetCode :one
SELECT k.* FROM msp_fleet_codes k JOIN msp_fleet_clients c ON c.id = k.client_id
WHERE k.secret_hash = $1 AND c.removed_at IS NULL;

-- name: LockFleetCode :one
SELECT * FROM msp_fleet_codes WHERE id = $1 FOR UPDATE;

-- name: UseFleetCode :execrows
UPDATE msp_fleet_codes SET used_at = $2 WHERE id = $1 AND used_at IS NULL AND cancelled_at IS NULL;

-- name: CancelFleetCode :execrows
UPDATE msp_fleet_codes SET cancelled_at = $2 WHERE client_id = $1 AND used_at IS NULL AND cancelled_at IS NULL;

-- name: ListLatestFleetCodes :many
SELECT DISTINCT ON (k.client_id) k.* FROM msp_fleet_codes k JOIN msp_fleet_clients c ON c.id = k.client_id
WHERE c.removed_at IS NULL AND (sqlc.narg(client_id)::text IS NULL OR k.client_id = sqlc.narg(client_id))
ORDER BY k.client_id, (k.used_at IS NULL AND k.cancelled_at IS NULL) DESC, k.created_at DESC;

-- name: InsertFleetMember :one
INSERT INTO msp_fleet_members (id, client_id, code_id, token_hash, install_id, joined_at, address, new_address, confirmed_at, confirmed_by_code,
    last_report_at, last_ip, product_version, licence_state, licence_owner, hosts_total, hosts_active_30d, hosts_outdated, hosts_security, security_updates, labels)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $6, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20)
RETURNING *;

-- name: GetFleetMemberByCode :one
SELECT * FROM msp_fleet_members WHERE code_id = $1;

-- name: FindFleetMemberByToken :one
SELECT id FROM msp_fleet_members WHERE token_hash = $1;

-- name: LockFleetMemberByToken :one
SELECT * FROM msp_fleet_members WHERE token_hash = $1 FOR UPDATE;

-- name: LockCurrentFleetMember :one
SELECT * FROM msp_fleet_members WHERE client_id = $1 AND ended_at IS NULL FOR UPDATE;

-- name: EndFleetMember :exec
UPDATE msp_fleet_members SET ended_at = $2, ended_reason = $3 WHERE id = $1 AND ended_at IS NULL;

-- name: SaveFleetReport :exec
UPDATE msp_fleet_members SET report_number = $2, report_ids = $3, renumber = false, new_address = $4, last_report_at = $5, last_ip = $6,
    product_version = $7, licence_state = $8, licence_owner = $9, hosts_total = $10, hosts_active_30d = $11, hosts_outdated = $12,
    hosts_security = $13, security_updates = $14, labels = $15
WHERE id = $1 AND ended_at IS NULL AND paused_at IS NULL;

-- name: PauseFleetMember :exec
UPDATE msp_fleet_members SET paused_at = $2, paused_ip = $3 WHERE id = $1 AND paused_at IS NULL;

-- name: ResumeFleetMember :exec
UPDATE msp_fleet_members SET paused_at = NULL, paused_ip = NULL, renumber = true, report_ids = '{}' WHERE id = $1;

-- name: ConfirmFleetMember :one
UPDATE msp_fleet_members SET address = COALESCE(new_address, address), new_address = NULL,
    confirmed_by_user_id = CASE WHEN confirmed_at IS NULL THEN sqlc.narg(user_id)::text ELSE confirmed_by_user_id END,
    confirmed_at = COALESCE(confirmed_at, sqlc.arg(confirmed_at))
WHERE id = sqlc.arg(id) AND ended_at IS NULL
RETURNING *;

-- name: ListLatestFleetMembers :many
SELECT DISTINCT ON (m.client_id) sqlc.embed(m),
    (m.ended_at IS NULL AND EXISTS (SELECT 1 FROM msp_fleet_members o WHERE o.install_id = m.install_id AND o.ended_at IS NULL AND o.id <> m.id))::boolean AS same_server
FROM msp_fleet_members m JOIN msp_fleet_clients c ON c.id = m.client_id
WHERE c.removed_at IS NULL AND (sqlc.narg(client_id)::text IS NULL OR m.client_id = sqlc.narg(client_id))
ORDER BY m.client_id, (m.ended_at IS NULL) DESC, m.joined_at DESC;

-- name: LockCurrentFleetHome :one
SELECT * FROM msp_fleet_homes WHERE state <> 'ended' FOR UPDATE;

-- name: GetCurrentFleetHome :one
SELECT * FROM msp_fleet_homes WHERE state <> 'ended';

-- name: GetFleetHomeByCode :one
SELECT * FROM msp_fleet_homes WHERE code_hash = $1;

-- name: GetLastFleetHome :one
SELECT * FROM msp_fleet_homes WHERE state = 'ended' AND joined_at IS NOT NULL ORDER BY ended_at DESC LIMIT 1;

-- name: GetLastFleetJoin :one
SELECT * FROM msp_fleet_homes ORDER BY started_at DESC, id LIMIT 1;

-- name: InsertFleetHome :one
INSERT INTO msp_fleet_homes (id, state, code_hash, home_host, token_enc, joined_with, started_by_user_id, started_at, next_at)
VALUES ($1, 'joining', $2, $3, $4, $5, $6, $7, $8)
RETURNING *;

-- name: MarkFleetHomeJoined :execrows
UPDATE msp_fleet_homes SET state = 'joined', membership_id = $2, home_name = $3, joined_at = $4, last_ok_at = $4, next_at = $5,
    failures = 0, last_error = NULL, last_error_at = NULL
WHERE id = $1 AND state = 'joining';

-- name: NoteFleetHomeFailure :exec
-- An ended row keeps the error it ended with: a notice that fails later is not why the join failed.
UPDATE msp_fleet_homes SET failures = failures + 1, next_at = $4,
    last_error = CASE WHEN state = 'ended' THEN last_error ELSE $2 END, last_error_at = CASE WHEN state = 'ended' THEN last_error_at ELSE $3 END
WHERE id = $1 AND state = $5;

-- name: EndFleetHome :execrows
UPDATE msp_fleet_homes SET state = 'ended', ended_at = $2, ended_reason = $3, failures = 0,
    token_enc = CASE WHEN sqlc.narg(tell_home_at)::timestamp IS NOT NULL THEN token_enc END,
    next_at = sqlc.narg(tell_home_at)::timestamp
WHERE id = $1 AND state = sqlc.arg(from_state) AND state <> 'ended';

-- name: ForgetFleetHomeToken :exec
UPDATE msp_fleet_homes SET token_enc = NULL, next_at = NULL WHERE id = $1 AND state = 'ended';

-- name: OpenFleetReport :one
UPDATE msp_fleet_homes SET report_id = COALESCE(report_id, sqlc.arg(new_id)::text)
WHERE id = $1 AND state = 'joined'
RETURNING report_number + 1 AS number, report_id::text AS report_id;

-- name: AnswerFleetReport :execrows
UPDATE msp_fleet_homes SET report_number = report_number + 1, report_id = NULL, last_ok_at = $3, next_at = $4, failures = 0, last_error = NULL, last_error_at = NULL
WHERE id = $1 AND state = 'joined' AND report_id = $2;

-- name: ListDueFleetHomes :many
-- No wait is longer than about an hour, so a time further ahead comes from a clock that was wrong.
SELECT * FROM msp_fleet_homes WHERE (next_at <= $1 OR next_at > $1::timestamp + INTERVAL '2 hours') AND (state <> 'joining' OR joined_with = 'env') ORDER BY next_at LIMIT 10;

-- name: CountFleetHosts :one
SELECT
    (SELECT COUNT(*) FROM hosts h WHERE EXISTS (SELECT 1 FROM host_packages p WHERE p.host_id = h.id AND p.needs_update))::int AS outdated,
    (SELECT COUNT(*) FROM hosts h WHERE EXISTS (SELECT 1 FROM host_packages p WHERE p.host_id = h.id AND p.needs_update AND p.is_security_update))::int AS security,
    (SELECT COUNT(*) FROM (SELECT p.package_id FROM host_packages p WHERE p.needs_update AND p.is_security_update GROUP BY p.package_id) t)::int AS security_updates;

-- name: RenameFleetClient :exec
UPDATE msp_fleet_clients SET name = $2 WHERE id = $1 AND removed_at IS NULL;
