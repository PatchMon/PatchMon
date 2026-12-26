package migrate

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"sync/atomic"
	"time"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database"
	"github.com/golang-migrate/migrate/v4/database/postgres"
)

const (
	lockPoll = 100 * time.Millisecond
	// lockWait ends before golang-migrate's own limit, which would leave the wait running on the connection.
	lockWait = migrateLockTimeout - time.Second

	migrateLockTimeout = 15 * time.Second
)

// driver is golang-migrate's postgres driver on a connection of our own, with Postgres's JIT compiler off. It takes the
// same lock, but asks for it again and again: a statement that waits inside Postgres keeps another server's CREATE INDEX
// CONCURRENTLY from finishing, and Postgres then ends one of the two with a deadlock.
type driver struct {
	*postgres.Postgres
	pool   *sql.DB
	conn   *sql.Conn
	lockID string
	locked atomic.Bool
}

func openDriver(databaseURL string) (*driver, error) {
	u, err := url.Parse(databaseURL)
	if err != nil || u.Scheme == "" {
		return nil, errors.New("invalid database URL")
	}
	pool, err := sql.Open("postgres", migrate.FilterCustomQuery(u).String())
	if err != nil {
		return nil, errors.New("invalid database URL")
	}
	d := &driver{pool: pool}
	if err := d.connect(u.Path, migrationsTableName(databaseURL)); err != nil {
		if d.conn != nil {
			_ = d.conn.Close()
		}
		_ = pool.Close()
		return nil, err
	}
	return d, nil
}

// connect names the database by the path of its URL, slash included, as golang-migrate does: the name is part of the lock.
func (d *driver) connect(name, table string) error {
	ctx := context.Background()
	var err error
	if d.conn, err = d.pool.Conn(ctx); err != nil {
		return err
	}
	var refused interface{ SQLState() string }
	if _, err := d.conn.ExecContext(ctx, "SET jit = off"); err != nil && !errors.As(err, &refused) {
		return err
	}
	var schema sql.NullString
	if err := d.conn.QueryRowContext(ctx, "SELECT CURRENT_SCHEMA()").Scan(&schema); err != nil {
		return err
	}
	if !schema.Valid {
		return postgres.ErrNoSchema
	}
	if d.lockID, err = database.GenerateAdvisoryLockId(name, schema.String, table); err != nil {
		return err
	}
	// WithConnection waits for the lock inside Postgres, unless this session already holds it.
	if err := d.Lock(); err != nil {
		return err
	}
	d.Postgres, err = postgres.WithConnection(ctx, d.conn, &postgres.Config{DatabaseName: name, SchemaName: schema.String, MigrationsTable: table})
	return errors.Join(err, d.Unlock())
}

func (d *driver) Lock() error {
	if !d.locked.CompareAndSwap(false, true) {
		return database.ErrLocked
	}
	for end := time.Now().Add(lockWait); ; time.Sleep(lockPoll) {
		var got bool
		err := d.conn.QueryRowContext(context.Background(), "SELECT pg_try_advisory_lock($1)", d.lockID).Scan(&got)
		if err == nil && got {
			return nil
		}
		if err == nil && time.Now().After(end) {
			err = database.ErrLocked
		}
		if err != nil {
			d.locked.Store(false)
			return err
		}
	}
}

func (d *driver) Unlock() error {
	if !d.locked.CompareAndSwap(true, false) {
		return database.ErrNotLocked
	}
	_, err := d.conn.ExecContext(context.Background(), "SELECT pg_advisory_unlock($1)", d.lockID)
	return err
}

func (d *driver) Close() error {
	return errors.Join(d.conn.Close(), d.pool.Close())
}
