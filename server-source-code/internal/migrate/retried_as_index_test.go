package migrate_test

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	pmmigrate "github.com/PatchMon/PatchMon/server-source-code/internal/migrate"
)

const lastCoreBeforeRetriedAsIndex = 113

func retriedAsIndexState(t *testing.T, conn *pgx.Conn) (exists, valid bool) {
	t.Helper()
	err := conn.QueryRow(context.Background(), `SELECT indisvalid FROM pg_index WHERE indexrelid = to_regclass('patch_runs_retried_as_run_id')`).Scan(&valid)
	if err == pgx.ErrNoRows {
		return false, false
	}
	if err != nil {
		t.Fatal(err)
	}
	return true, valid
}

func TestRetriedAsIndexServesTheRunDeleteLookup(t *testing.T) {
	ctx := context.Background()
	dbURL, conn := scratchDatabase(t)
	runMigrations(t, dbURL)
	if exists, valid := retriedAsIndexState(t, conn); !exists || !valid {
		t.Fatalf("index after upgrade: exists %v, valid %v", exists, valid)
	}
	if _, err := conn.Exec(ctx, `SET enable_seqscan = off`); err != nil {
		t.Fatal(err)
	}
	rows, err := conn.Query(ctx, `EXPLAIN UPDATE ONLY patch_runs SET retried_as_run_id = NULL WHERE retried_as_run_id = 'r1'`)
	if err != nil {
		t.Fatal(err)
	}
	lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	if plan := strings.Join(lines, "\n"); !strings.Contains(plan, "patch_runs_retried_as_run_id") {
		t.Fatalf("the lookup does not use the index:\n%s", plan)
	}
}

func TestAnInvalidRetriedAsIndexIsRebuilt(t *testing.T) {
	ctx := context.Background()
	dbURL, conn := scratchDatabase(t)
	migrateTo(t, pmmigrate.Open, dbURL, lastCoreBeforeRetriedAsIndex+1)
	if _, err := conn.Exec(ctx, `UPDATE pg_index SET indisvalid = false WHERE indexrelid = to_regclass('patch_runs_retried_as_run_id')`); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `UPDATE schema_migrations SET version = $1, dirty = false`, lastCoreBeforeRetriedAsIndex); err != nil {
		t.Fatal(err)
	}
	if exists, valid := retriedAsIndexState(t, conn); !exists || valid {
		t.Fatalf("simulated failed build: exists %v, valid %v", exists, valid)
	}
	runMigrations(t, dbURL)
	if exists, valid := retriedAsIndexState(t, conn); !exists || !valid {
		t.Fatalf("index after the retry: exists %v, valid %v", exists, valid)
	}

	migrateTo(t, pmmigrate.Open, dbURL, lastCoreBeforeRetriedAsIndex)
	if exists, _ := retriedAsIndexState(t, conn); exists {
		t.Fatal("down left the index")
	}
}
