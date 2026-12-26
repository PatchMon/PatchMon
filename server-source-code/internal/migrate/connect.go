package migrate

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"time"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database"
	"github.com/golang-migrate/migrate/v4/database/postgres"
)

// ErrBusy means that another server was still upgrading the database when the time to wait for it was over.
var ErrBusy = errors.New("another server is upgrading this database")

const (
	lockPoll        = 200 * time.Millisecond
	lockNoticeAfter = 3 * time.Second
)

// UpgradeOptions tune Upgrade; the zero value waits for another server as long as ctx allows.
type UpgradeOptions struct {
	// LockWait bounds the wait for another server that upgrades the same database.
	LockWait time.Duration
	// Doing is told what the upgrade does from now on.
	Doing func(string)
}

func (o UpgradeOptions) doing(what string) {
	if o.Doing != nil {
		o.Doing(what)
	}
}

// openDriver connects like golang-migrate's own postgres driver, with Postgres's JIT compiler off, and holds that
// driver's lock until it is closed.
func openDriver(ctx context.Context, databaseURL string, opts UpgradeOptions) (database.Driver, error) {
	u, err := url.Parse(databaseURL)
	if err != nil || u.Scheme == "" {
		return nil, errors.New("invalid database URL")
	}
	pool, err := sql.Open("postgres", migrate.FilterCustomQuery(u).String())
	if err != nil {
		return nil, errors.New("invalid database URL")
	}
	// One connection: the setting and the lock belong to the session that runs the migrations.
	pool.SetMaxOpenConns(1)
	table := migrationsTableName(databaseURL)
	var refused interface{ SQLState() string }
	if _, err = pool.ExecContext(ctx, "SET jit = off"); err == nil || errors.As(err, &refused) {
		err = takeLock(ctx, pool, u.Path, table, opts)
	}
	var driver database.Driver
	if err == nil {
		driver, err = postgres.WithInstance(pool, &postgres.Config{DatabaseName: u.Path, MigrationsTable: table})
	}
	if err != nil {
		_ = pool.Close()
		return nil, err
	}
	return driver, nil
}

// takeLock takes golang-migrate's lock for the session; the library then takes it again without waiting. It asks again and
// again instead of waiting inside Postgres: a waiting statement keeps another server's CREATE INDEX CONCURRENTLY from
// finishing, and Postgres then ends one of the two with a deadlock. name is the path of the URL, slash included, because
// golang-migrate makes the lock from it.
func takeLock(ctx context.Context, pool *sql.DB, name, table string, opts UpgradeOptions) error {
	var schema sql.NullString
	if err := pool.QueryRowContext(ctx, "SELECT CURRENT_SCHEMA()").Scan(&schema); err != nil {
		return err
	}
	if !schema.Valid {
		return postgres.ErrNoSchema
	}
	id, err := database.GenerateAdvisoryLockId(name, schema.String, table)
	if err != nil {
		return err
	}
	noticed := false
	for began := time.Now(); ; {
		var got bool
		if err := pool.QueryRowContext(ctx, "SELECT pg_try_advisory_lock($1)", id).Scan(&got); err != nil || got {
			return err
		}
		waited := time.Since(began)
		if opts.LockWait > 0 && waited >= opts.LockWait {
			return ErrBusy
		}
		if !noticed && waited >= lockNoticeAfter {
			noticed = true
			opts.doing("waiting for another server that upgrades the same database")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(lockPoll):
		}
	}
}
