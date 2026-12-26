package migrate

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database"
	"github.com/golang-migrate/migrate/v4/database/postgres"
	"github.com/jackc/pgx/v5"
)

func TestMigrationsRunWithoutJITUnderTheUsualLock(t *testing.T) {
	base := os.Getenv("PATCHMON_TEST_DATABASE_URL")
	if base == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("PATCHMON_TEST_DATABASE_URL must be set when CI is set")
		}
		t.Skip("PATCHMON_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()

	dbURL, err := withMigrationsTable(EnsureSSLMode(base), "driver_test_migrations")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c, err := pgx.Connect(ctx, base)
		if err == nil {
			_, _ = c.Exec(ctx, "DROP TABLE IF EXISTS driver_test_migrations")
			_ = c.Close(ctx)
		}
	})
	ours, err := openDriver(dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ours.Close() }()
	if err := ours.Run(strings.NewReader(`DO $$ BEGIN IF current_setting('jit') <> 'off' THEN RAISE EXCEPTION 'jit is on'; END IF; END $$`)); err != nil {
		t.Error(err)
	}

	theirs, err := (&postgres.Postgres{}).Open(dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = theirs.Close() }()
	lockID := func(name string, d database.Driver) (id int64) {
		t.Helper()
		if err := d.Lock(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		defer func() { _ = d.Unlock() }()
		if err := conn.QueryRow(ctx, `SELECT (classid::bigint << 32) | objid::bigint FROM pg_locks l JOIN pg_database d ON d.oid = l.database
			WHERE l.locktype = 'advisory' AND l.granted AND d.datname = current_database() ORDER BY 1 LIMIT 1`).Scan(&id); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return id
	}
	if a, b := lockID("ours", ours), lockID("golang-migrate", theirs); a != b {
		t.Errorf("our lock is %d, golang-migrate's own driver takes %d: two releases could migrate one database together", a, b)
	}
}

func TestAServerThatFindsTheLockTakenGivesUp(t *testing.T) {
	if lockWait >= migrate.DefaultLockTimeout {
		t.Errorf("our wait %s must end before golang-migrate's %s", lockWait, migrate.DefaultLockTimeout)
	}
	if !IsBusy(database.ErrLocked) || !IsBusy(migrate.ErrLockTimeout) || IsBusy(nil) {
		t.Error("a taken lock must be told apart from a failure")
	}
}
