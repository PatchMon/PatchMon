-- name: InsertReleaseNotesAcceptance :one
INSERT INTO release_notes_acceptances (user_id, version)
VALUES ($1, $2)
RETURNING id;

-- name: GetAcceptedVersionsByUserID :many
SELECT version FROM release_notes_acceptances WHERE user_id = $1 AND octet_length(version) <= 50 ORDER BY accepted_at DESC, id LIMIT 50;

-- name: DeleteOldReleaseNotesAcceptances :exec
-- Keeps what GetAcceptedVersionsByUserID returns.
DELETE FROM release_notes_acceptances r WHERE r.user_id = $1 AND r.id NOT IN (
    SELECT k.id FROM release_notes_acceptances k WHERE k.user_id = $1 AND octet_length(k.version) <= 50 ORDER BY k.accepted_at DESC, k.id LIMIT 50);
