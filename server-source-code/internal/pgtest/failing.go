package pgtest

import (
	"context"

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
