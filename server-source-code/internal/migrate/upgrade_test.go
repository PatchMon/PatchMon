package migrate_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	pmmigrate "github.com/PatchMon/PatchMon/server-source-code/internal/migrate"
)

func TestUpgradeAndUpToDate(t *testing.T) {
	ctx := context.Background()
	dbURL, conn := scratchDatabase(t)
	upToDate := func(want bool) {
		t.Helper()
		if got, err := pmmigrate.UpToDate(ctx, dbURL); err != nil || got != want {
			t.Fatalf("up to date = %v (%v), want %v", got, err, want)
		}
	}
	upToDate(false)

	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, err := pmmigrate.Upgrade(stopped, dbURL); !errors.Is(err, context.Canceled) {
		t.Fatalf("an upgrade that may not start: %v", err)
	}
	migrateTo(t, pmmigrate.Open, dbURL, 63)
	upToDate(false)
	from, to, err := pmmigrate.Upgrade(ctx, dbURL)
	if err != nil || from != 63 || to <= 63 {
		t.Fatalf("upgrade from %d to %d: %v", from, to, err)
	}
	upToDate(true)
	if again, still, err := pmmigrate.Upgrade(ctx, dbURL); err != nil || again != to || still != to {
		t.Fatalf("a second upgrade went from %d to %d: %v", again, still, err)
	}

	if _, err := conn.Exec(ctx, `UPDATE schema_migrations SET dirty = true`); err != nil {
		t.Fatal(err)
	}
	upToDate(false)
	if _, _, err := pmmigrate.Upgrade(ctx, dbURL); !pmmigrate.IsDirty(err) {
		t.Fatalf("a dirty schema: %v", err)
	}
	if _, err := conn.Exec(ctx, `UPDATE schema_migrations SET dirty = false, version = 999999`); err != nil {
		t.Fatal(err)
	}
	upToDate(false)
	if _, _, err := pmmigrate.Upgrade(ctx, dbURL); err == nil || !strings.Contains(err.Error(), "999999") {
		t.Fatalf("a schema newer than this server: %v", err)
	}
}

func TestUpToDateKeepsTheURLOutOfItsErrors(t *testing.T) {
	for _, dbURL := range []string{"postgres://someone:s3cr3t@127.0.0.1:1/none?connect_timeout=1", "postgres://someone:s3cr3t@[broken/none"} {
		if _, err := pmmigrate.UpToDate(context.Background(), dbURL); err == nil || strings.Contains(err.Error(), "s3cr3t") {
			t.Errorf("%v", err)
		}
		if _, _, err := pmmigrate.Upgrade(context.Background(), dbURL); err == nil || strings.Contains(err.Error(), "s3cr3t") {
			t.Errorf("%v", err)
		}
	}
}

func TestTwoServersUpgradeOneDatabaseTogether(t *testing.T) {
	dbURL, conn := scratchDatabase(t)
	migrateTo(t, pmmigrate.Open, dbURL, 63)
	const servers = 3
	errs := make(chan error, servers)
	for range servers {
		go func() { _, _, err := pmmigrate.Upgrade(context.Background(), dbURL); errs <- err }()
	}
	for range servers {
		if err := <-errs; err != nil {
			t.Errorf("a server next to others: %v", err)
		}
	}
	if ok, err := pmmigrate.UpToDate(context.Background(), dbURL); err != nil || !ok {
		t.Errorf("up to date: %v (%v)", ok, err)
	}
	var rows int
	if err := conn.QueryRow(context.Background(), `SELECT count(*) FROM schema_migrations`).Scan(&rows); err != nil || rows != 1 {
		t.Errorf("%d version rows (%v), want 1", rows, err)
	}
}

func TestAnotherServersRunningMigrationIsNotDirty(t *testing.T) {
	ctx := context.Background()
	dbURL, conn := scratchDatabase(t)
	migrateTo(t, pmmigrate.Open, dbURL, 63)
	other, err := pmmigrate.Open(dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = other.Close() }()
	if _, err := conn.Exec(ctx, `CREATE FUNCTION slow_ddl() RETURNS event_trigger LANGUAGE plpgsql AS $$ BEGIN PERFORM pg_sleep(1.5); END $$;
		CREATE EVENT TRIGGER slow_ddl ON ddl_command_start WHEN TAG IN ('CREATE TABLE') EXECUTE FUNCTION slow_ddl()`); err != nil {
		t.Fatal(err)
	}
	running := make(chan error, 1)
	go func() { running <- other.Steps(1) }()
	var dirty bool
	for deadline := time.Now().Add(5 * time.Second); !dirty && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if err := conn.QueryRow(ctx, `SELECT dirty FROM schema_migrations`).Scan(&dirty); err != nil {
			dirty = false
		}
	}
	if !dirty {
		t.Fatal("the other server's migration never showed as dirty, so this test proves nothing")
	}
	if _, err := conn.Exec(ctx, `DROP EVENT TRIGGER slow_ddl`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := pmmigrate.Upgrade(ctx, dbURL); err != nil {
		t.Errorf("an upgrade while another server runs a migration: %v", err)
	}
	if err := <-running; err != nil {
		t.Errorf("the other server: %v", err)
	}
}
