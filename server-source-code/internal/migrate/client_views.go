package migrate

import (
	"context"
	"errors"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/jackc/pgx/v5"
)

// ErrClientViewsInUse means the views stay, so a migration that changes a column they show fails.
var ErrClientViewsInUse = errors.New("another server still uses client logins on this database; if a migration fails, stop that server and start this one again")

// DropLeftoverClientViews removes client views that outlived a crash of the database, which would stop a migration from
// changing a column they show. It goes through ViewAnchor because only a superuser may name a view of another session.
// Views of a live session stay, with ErrClientViewsInUse.
func DropLeftoverClientViews(databaseURL string) (dropped bool, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, database.NormalizeURL(databaseURL))
	if err != nil {
		return false, err
	}
	defer func() { _ = conn.Close(ctx) }()
	tx, err := conn.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var left, free bool
	err = tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_depend WHERE classid = 'pg_rewrite'::regclass AND refclassid = 'pg_type'::regclass AND refobjid = to_regtype($1))`,
		clientscope.ViewAnchor).Scan(&left)
	if err != nil || !left {
		return false, err
	}
	if err := tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock($1)`, clientscope.SessionLock).Scan(&free); err != nil {
		return false, err
	}
	if !free {
		return false, ErrClientViewsInUse
	}
	if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout = '10s'; DROP TYPE `+clientscope.ViewAnchor+` CASCADE`); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}
