package migrate

import (
	"context"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/jackc/pgx/v5"
)

// DropLeftoverClientViews removes client views that outlived a crash of the database, which would stop a migration from
// changing a column they show. It goes through ViewAnchor because only a superuser may name a view of another session.
// Views of a live session stay, so a second server that still runs can hold up such a migration until it is stopped.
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
	if err := tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock($1)`, clientscope.SessionLock).Scan(&free); err != nil || !free {
		return false, err
	}
	if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout = '10s'; DROP TYPE `+clientscope.ViewAnchor+` CASCADE`); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}
