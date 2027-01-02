package store

import (
	"context"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
)

// DatabaseSize returns the size in bytes of the database ctx uses. The database gives up after limit.
func DatabaseSize(ctx context.Context, p database.DBProvider, limit time.Duration) (int64, error) {
	tx, err := p.DB(ctx).Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), limit)
		defer cancel()
		_ = tx.Rollback(ctx)
	}()
	if _, err := tx.Exec(ctx, `SELECT set_config('statement_timeout', $1::bigint::text, true)`, limit.Milliseconds()); err != nil {
		return 0, err
	}
	var size int64
	err = tx.QueryRow(ctx, `SELECT pg_database_size(current_database())`).Scan(&size)
	return size, err
}
