package pgtest

import (
	"context"
	"fmt"
	"sync/atomic"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Failing returns a DB on which every sqlc query fails with err.
func Failing(err error) *database.DB {
	return &database.DB{Queries: db.New(failingTX{err})}
}

type failingTX struct{ err error }

func (f failingTX) Exec(context.Context, string, ...interface{}) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, f.err
}

func (f failingTX) Query(context.Context, string, ...interface{}) (pgx.Rows, error) {
	return nil, f.err
}

func (f failingTX) QueryRow(context.Context, string, ...interface{}) pgx.Row {
	return failingRow(f)
}

type failingRow failingTX

func (f failingRow) Scan(...any) error { return f.err }

// FailingAfter returns a DB on which the first n sqlc queries run on d and every later one fails with err.
func FailingAfter(d *database.DB, n int64, err error) *database.DB {
	left := &atomic.Int64{}
	left.Store(n)
	return &database.DB{Queries: db.New(failingAfterTX{d: d, left: left, fail: failingTX{err}})}
}

type failingAfterTX struct {
	d    *database.DB
	left *atomic.Int64
	fail failingTX
}

func (f failingAfterTX) spent() bool { return f.left.Add(-1) < 0 }

func (f failingAfterTX) Exec(ctx context.Context, sql string, args ...interface{}) (pgconn.CommandTag, error) {
	if f.spent() {
		return f.fail.Exec(ctx, sql, args...)
	}
	n, err := f.d.Exec(ctx, sql, args...)
	return pgconn.NewCommandTag(fmt.Sprintf("UPDATE %d", n)), err
}

func (f failingAfterTX) Query(ctx context.Context, sql string, args ...interface{}) (pgx.Rows, error) {
	if f.spent() {
		return f.fail.Query(ctx, sql, args...)
	}
	return f.d.Raw(ctx, sql, args...)
}

func (f failingAfterTX) QueryRow(ctx context.Context, sql string, args ...interface{}) pgx.Row {
	if f.spent() {
		return f.fail.QueryRow(ctx, sql, args...)
	}
	return f.d.RawQueryRow(ctx, sql, args...)
}
