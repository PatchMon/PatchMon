package migrate_test

import (
	"context"
	"errors"
	"strings"
	"testing"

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
