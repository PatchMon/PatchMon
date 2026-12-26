package database_test

import (
	"context"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/jackc/pgx/v5"
)

func TestALockHeldApartLeavesThePoolFree(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	d, err := database.NewFromURL(ctx, pgtest.URL(t), 1, 1, &config.Config{DBConnectTimeout: 5})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for name, end := range map[string]func(pgx.Tx) error{
		"commit":   func(tx pgx.Tx) error { return tx.Commit(ctx) },
		"rollback": func(tx pgx.Tx) error { return tx.Rollback(ctx) },
	} {
		first, err := d.BeginApart(ctx)
		if err != nil {
			t.Fatal(err)
		}
		second, err := d.BeginApart(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := first.Exec(ctx, `SELECT pg_advisory_xact_lock(4711)`); err != nil {
			t.Fatal(err)
		}
		pid := wantJITOff(t, "lock connection", first)
		var free bool
		if err := d.RawQueryRow(ctx, `SELECT pg_try_advisory_xact_lock(4711)`).Scan(&free); err != nil || free {
			t.Errorf("%s: the only pool connection while two locks are held: free %v, %v", name, free, err)
		}
		if err := end(first); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		_ = first.Rollback(ctx)
		_ = second.Rollback(ctx)
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			var open int
			if err := d.RawQueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE pid = $1`, pid).Scan(&open); err != nil {
				t.Fatal(err)
			}
			if open == 0 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: the lock's connection stays open", name)
			}
		}
	}
}
