-- name: InsertFleetClient :exec
INSERT INTO msp_fleet_clients (id, name, created_by_user_id, created_at) VALUES ($1, $2, $3, $4);

-- name: LockFleetClient :one
SELECT * FROM msp_fleet_clients WHERE id = $1 AND removed_at IS NULL FOR UPDATE;

-- name: RemoveFleetClient :exec
UPDATE msp_fleet_clients SET removed_at = $2 WHERE id = $1 AND removed_at IS NULL;

-- name: ListFleetClients :many
SELECT * FROM msp_fleet_clients WHERE removed_at IS NULL AND (sqlc.narg(id)::text IS NULL OR id = sqlc.narg(id)) ORDER BY LOWER(name), id;

-- name: InsertFleetCode :exec
INSERT INTO msp_fleet_codes (id, client_id, secret_hash, confirms_itself, created_by_user_id, created_at, expires_at, licence_included)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8);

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
    last_report_at, last_ip, product_version, licence_state, licence_owner, hosts_total, hosts_active_30d, hosts_outdated, hosts_security, security_updates, labels, licence_included)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $6, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21)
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
UPDATE msp_fleet_members SET ended_at = $2, ended_reason = $3, labels = NULL WHERE id = $1 AND ended_at IS NULL;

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
-- Without labels: they can be 60 MB for a large fleet. client_count is -1 when the member shares none.
SELECT DISTINCT ON (m.client_id) m.id, m.client_id, m.joined_at, m.address, m.new_address, m.confirmed_at, m.confirmed_by_code, m.ended_at, m.ended_reason, m.last_report_at, m.last_ip,
    m.paused_at, m.paused_ip, m.product_version, m.licence_state, m.licence_owner, m.hosts_total, m.hosts_active_30d, m.hosts_outdated, m.hosts_security, m.security_updates,
    COALESCE(CASE WHEN m.confirmed_at IS NOT NULL THEN jsonb_array_length(m.labels) - (NOT COALESCE(jsonb_exists(m.labels->-1, 'label'), true))::int END, -1)::int AS client_count,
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
UPDATE msp_fleet_homes SET state = 'joined', membership_id = $2, home_name = $3, joined_at = $4, last_ok_at = $4, next_at = $5, cluster_id = $6,
    failures = 0, last_error = NULL, last_error_at = NULL
WHERE id = $1 AND state = 'joining';

-- name: NoteFleetHomeFailure :exec
-- An ended row keeps the error it ended with: a notice that fails later is not why the join failed.
UPDATE msp_fleet_homes SET failures = failures + 1, next_at = $4,
    last_error = CASE WHEN state = 'ended' THEN last_error ELSE $2 END, last_error_at = CASE WHEN state = 'ended' THEN last_error_at ELSE $3 END
WHERE id = $1 AND state = $5;

-- name: EndFleetHome :execrows
UPDATE msp_fleet_homes SET state = 'ended', ended_at = $2, ended_reason = $3, home_told = $4, failures = 0,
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
UPDATE msp_fleet_homes SET report_number = report_number + 1, report_id = NULL, last_ok_at = $3, next_at = $4, failures = 0, last_error = NULL, last_error_at = NULL,
    cluster_id = $5, new_cluster_id = $6, new_cluster_since = $7
WHERE id = $1 AND state = 'joined' AND report_id = $2;

-- name: ForgetFleetClusterMove :exec
UPDATE msp_fleet_homes SET new_cluster_id = NULL, new_cluster_since = NULL WHERE id = $1;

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

-- name: GetFleetClient :one
SELECT * FROM msp_fleet_clients WHERE id = $1;

-- name: SetFleetClientProvidesLicence :exec
UPDATE msp_fleet_clients SET provide_licence = $2 WHERE id = $1;

-- name: SetFleetMemberLicenceHash :exec
UPDATE msp_fleet_members SET licence_secret_hash = $2 WHERE id = $1;

-- name: InsertFleetLicence :execrows
INSERT INTO msp_fleet_licences (membership_id, client_id, install_id, secret_hash, install_error, claim_wanted_at, next_sync_at, created_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $7)
ON CONFLICT (membership_id) DO NOTHING;

-- name: GetFleetLicence :one
SELECT * FROM msp_fleet_licences WHERE membership_id = $1;

-- name: LockFleetLicence :one
SELECT * FROM msp_fleet_licences WHERE membership_id = $1 FOR UPDATE;

-- name: ListFleetLicences :many
SELECT * FROM msp_fleet_licences WHERE (sqlc.narg(client_id)::text IS NULL OR client_id = sqlc.narg(client_id));

-- name: SetFleetLicenceClaim :exec
UPDATE msp_fleet_licences SET claim_code = $2, claim_received_at = $3, claim_wanted_at = $4, next_sync_at = $5, reason = $6, install_error = $7 WHERE membership_id = $1;

-- name: EndFleetLicence :execrows
UPDATE msp_fleet_licences SET want = 'end', end_reason = $2, install_error = NULL, claim_code = NULL, claim_received_at = NULL, claim_wanted_at = NULL, failures = 0, next_sync_at = $3
WHERE membership_id = $1 AND want = 'licence' AND state <> 'ended';

-- name: InsertFleetLicenceEnd :exec
INSERT INTO msp_fleet_licences (membership_id, client_id, install_id, secret_hash, want, end_reason, state, next_sync_at, created_at)
SELECT m.id, m.client_id, m.install_id, COALESCE(m.licence_secret_hash, ''), 'end', sqlc.arg(end_reason)::text, 'issued', sqlc.arg(now)::timestamp, sqlc.arg(now)::timestamp
FROM msp_fleet_members m WHERE m.id = sqlc.arg(id)
ON CONFLICT (membership_id) DO NOTHING;

-- name: ListDueFleetLicences :many
SELECT sqlc.embed(l), COALESCE((SELECT c.name FROM msp_fleet_clients c WHERE c.id = l.client_id), '')::text AS client_name,
    COALESCE(l.want = 'licence' AND l.claim_wanted_at >= sqlc.arg(asked_since) AND (l.claim_received_at IS NULL OR l.claim_received_at < sqlc.arg(code_since) OR l.claim_received_at > sqlc.arg(now))
        AND (l.no_claim_before IS NULL OR l.no_claim_before <= sqlc.arg(now) OR l.no_claim_before > sqlc.arg(too_far))
        AND EXISTS (SELECT 1 FROM msp_fleet_members m WHERE m.id = l.membership_id AND m.confirmed_at IS NOT NULL AND m.paused_at IS NULL AND m.ended_at IS NULL), false)::boolean AS wants_claim
FROM msp_fleet_licences l
WHERE l.next_sync_at <= sqlc.arg(now) OR l.next_sync_at > sqlc.arg(too_far)
ORDER BY (l.want = 'end') DESC, wants_claim DESC, l.next_sync_at, l.membership_id
LIMIT $1;

-- name: SaveFleetLicenceAnswer :exec
UPDATE msp_fleet_licences SET state = $2, reason = $3, install_error = CASE WHEN $2 = 'ended' THEN NULL ELSE install_error END, claim_code = $4, claim_received_at = $5, no_claim_before = $6, next_sync_at = $7, failures = $8, suspended = $9, synced_at = $10
WHERE membership_id = $1;

-- name: SaveFleetFamilyMembers :exec
UPDATE msp_fleet_licences l SET hosts = f.hosts, hosts_reported_at = f.reported_at, suspended = f.suspended
FROM (SELECT unnest(sqlc.arg(ids)::text[]) AS id, unnest(sqlc.arg(hosts)::int[]) AS hosts, unnest(sqlc.arg(reported_at)::timestamp[]) AS reported_at, unnest(sqlc.arg(suspended)::boolean[]) AS suspended) f
WHERE l.membership_id = f.id;

-- name: AskAgainForMissingFleetLicences :execrows
UPDATE msp_fleet_licences SET next_sync_at = sqlc.arg(now)
WHERE want = 'licence' AND state = 'issued' AND next_sync_at IS NULL AND (synced_at < sqlc.arg(synced_before) OR synced_at > sqlc.arg(now)) AND membership_id <> ALL(sqlc.arg(listed)::text[]);

-- name: GetFleetFamily :one
SELECT * FROM msp_fleet_family;

-- name: FleetSyncDue :one
SELECT (NOT EXISTS (SELECT 1 FROM msp_fleet_family WHERE not_before > sqlc.arg(now)::timestamp AND not_before <= sqlc.arg(too_far)::timestamp)
    AND (EXISTS (SELECT 1 FROM msp_fleet_licences WHERE next_sync_at <= sqlc.arg(now)::timestamp OR next_sync_at > sqlc.arg(too_far)::timestamp)
        OR EXISTS (SELECT 1 FROM msp_fleet_family WHERE page_opened)
        OR (EXISTS (SELECT 1 FROM msp_fleet_clients WHERE removed_at IS NULL)
            AND NOT EXISTS (SELECT 1 FROM msp_fleet_family WHERE family_due_at > sqlc.arg(now)::timestamp AND family_due_at <= sqlc.arg(family_too_far)::timestamp))))::boolean;

-- name: BeginFleetSync :one
INSERT INTO msp_fleet_family (id, not_before) VALUES (1, sqlc.arg(until))
ON CONFLICT (id) DO UPDATE SET not_before = EXCLUDED.not_before
WHERE msp_fleet_family.not_before IS NULL OR msp_fleet_family.not_before <= sqlc.arg(now)::timestamp OR msp_fleet_family.not_before > sqlc.arg(too_far)::timestamp
RETURNING *;

-- name: EndFleetSync :exec
UPDATE msp_fleet_family SET not_before = $1, notice = $2, failures = $3, family_due_at = $4, answered_at = $5, asked_at = $6, cluster_id = $7, activation_id = $8, page_opened = false;

-- name: SaveFleetFamily :exec
UPDATE msp_fleet_family SET hosts = $1, home_hosts = $2, min_hosts = $3, billed_hosts = $4, pool = $5, read_at = $6;

-- name: OpenFleetPage :exec
INSERT INTO msp_fleet_family (id, page_opened) VALUES (1, true)
ON CONFLICT (id) DO UPDATE SET page_opened = true
WHERE (msp_fleet_family.read_at IS NULL OR msp_fleet_family.read_at < sqlc.arg(old)::timestamp OR msp_fleet_family.read_at > sqlc.arg(now)::timestamp)
    AND (msp_fleet_family.asked_at IS NULL OR msp_fleet_family.asked_at < sqlc.arg(old)::timestamp OR msp_fleet_family.asked_at > sqlc.arg(now)::timestamp);

-- name: InsertFleetLicenceRequest :exec
INSERT INTO msp_fleet_licence_requests (home_id, secret_enc, secret_hash, created_at) VALUES ($1, $2, $3, $4) ON CONFLICT (home_id) DO NOTHING;

-- name: GetFleetLicenceRequest :one
SELECT * FROM msp_fleet_licence_requests WHERE home_id = $1;

-- name: NoteFleetLicenceInstall :execrows
UPDATE msp_fleet_licence_requests SET licence_id = $2, activation_id = $3 WHERE home_id = $1 AND secret_enc IS NOT NULL;

-- name: NoteFleetLicenceTry :exec
UPDATE msp_fleet_licence_requests SET last_error = $2, refusals = $3, next_try_at = $4 WHERE home_id = $1;

-- name: DropFleetLicenceRequest :exec
UPDATE msp_fleet_licence_requests SET secret_enc = NULL, last_error = NULL, next_try_at = NULL, release_due = (sqlc.arg(release)::boolean AND licence_id IS NOT NULL) WHERE home_id = $1;

-- name: GetFleetClusterOfActivation :one
SELECT COALESCE(h.cluster_id, '')::text AS cluster_id FROM msp_fleet_licence_requests r JOIN msp_fleet_homes h ON h.id = r.home_id
WHERE r.activation_id = $1 ORDER BY r.created_at DESC LIMIT 1;

-- name: ListFleetReleases :many
SELECT * FROM msp_fleet_licence_requests WHERE release_due ORDER BY created_at LIMIT 10;

-- name: FleetReleaseDone :exec
UPDATE msp_fleet_licence_requests SET release_due = false WHERE home_id = $1;
