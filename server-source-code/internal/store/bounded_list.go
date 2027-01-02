package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
)

const (
	maxStoredNew  = 8 << 20
	maxStoredEdit = 16 << 20
	normalGrowth  = 64 << 10
)

// BoundedList is a kind of entry whose long settings are always listed together, so that all of them have one limit in each context.
type BoundedList struct {
	name, table, size, label string
}

// The lists with a limit. size is the bytes of an entry's settings, label what the page calls it.
var (
	EventRules = BoundedList{"event rules", "notification_routes",
		"octet_length(event_types::text) + COALESCE(octet_length(host_group_ids::text), 0) + COALESCE(octet_length(host_ids::text), 0) + COALESCE(octet_length(match_rules::text), 0)",
		"COALESCE((SELECT left(display_name, 255) FROM notification_destinations d WHERE d.id = destination_id), '')"}
	ScheduledReports = BoundedList{"scheduled reports", "scheduled_reports", "octet_length(definition::text) + octet_length(destination_ids::text)", "name"}
	EnrolmentTokens  = BoundedList{"tokens", "auto_enrollment_tokens",
		"octet_length(allowed_ip_ranges::text) + COALESCE(octet_length(metadata::text), 0) + COALESCE(octet_length(scopes::text), 0)", "token_name"}
	// A group or policy can be so short that its row takes more than its texts, so 200 bytes count for each.
	HostGroups = BoundedList{"host groups", "host_groups", "200 + octet_length(name) + COALESCE(octet_length(description), 0) + COALESCE(octet_length(color), 0)", "name"}
	Policies   = BoundedList{"policies", "policies", "200 + octet_length(name) + COALESCE(octet_length(description), 0) + octet_length(settings::text)", "name"}
)

// NoRoomError refuses an entry that makes its list too large.
type NoRoomError struct{ name string }

func (e *NoRoomError) Error() string {
	return "All " + e.name + " together can have 8 MB. Delete one, or make this one shorter"
}

func (l BoundedList) Name() string { return l.name }

// Size returns the number of entries and the bytes of their settings.
func (l BoundedList) Size(ctx context.Context, d *database.DB) (rows, bytes int64, err error) {
	err = d.RawQueryRow(ctx, fmt.Sprintf(`SELECT COUNT(*), COALESCE(SUM(%s), 0)::bigint FROM %s`, l.size, l.table)).Scan(&rows, &bytes)
	return rows, bytes, err
}

// StoredEntry is what is always shown of an entry, however large its list is.
type StoredEntry struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Bytes int64  `json:"size_bytes"`
}

// Largest returns the entries with the longest settings, the longest first.
func (l BoundedList) Largest(ctx context.Context, d *database.DB, limit int) ([]StoredEntry, error) {
	rows, err := d.Raw(ctx, fmt.Sprintf(`SELECT id, %s, (%s)::bigint AS size FROM %s ORDER BY size DESC, id LIMIT $1`, l.label, l.size, l.table), limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[StoredEntry])
}

// lock keeps every other write of the list out until tx ends. It comes before any row lock.
func (l BoundedList) lock(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, "stored_list_"+l.table)
	return err
}

// guarded runs write for the entry id and refuses it afterwards when the list has got too large. The caller holds the lock and rolls tx back
// on an error.
func (l BoundedList) guarded(ctx context.Context, tx pgx.Tx, id string, write func() error) error {
	var known bool
	var before, others, after int64
	if err := tx.QueryRow(ctx, fmt.Sprintf(`SELECT COALESCE(bool_or(id = $1), false), COALESCE(SUM(%[1]s) FILTER (WHERE id = $1), 0)::bigint, COALESCE(SUM(%[1]s) FILTER (WHERE id <> $1), 0)::bigint FROM %[2]s`,
		l.size, l.table), id).Scan(&known, &before, &others); err != nil {
		return err
	}
	if err := write(); err != nil {
		return err
	}
	if err := tx.QueryRow(ctx, fmt.Sprintf(`SELECT COALESCE(SUM(%s), 0)::bigint FROM %s WHERE id = $1`, l.size, l.table), id).Scan(&after); err != nil {
		return err
	}
	switch total := others + after; {
	case total <= maxStoredNew:
	case known && after <= before:
	case known && after <= before+normalGrowth && total <= maxStoredEdit:
	default:
		return &NoRoomError{l.name}
	}
	return nil
}

// Write creates or changes the entry id of the list with write, or returns a NoRoomError.
func (l BoundedList) Write(ctx context.Context, d *database.DB, id string, write func(q *db.Queries) error) error {
	tx, err := d.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if err := l.lock(ctx, tx); err != nil {
		return err
	}
	if err := l.guarded(ctx, tx, id, func() error { return write(d.Queries.WithTx(tx)) }); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
