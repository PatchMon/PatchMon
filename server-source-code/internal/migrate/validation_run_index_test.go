package migrate_test

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	pmmigrate "github.com/PatchMon/PatchMon/server-source-code/internal/migrate"
)

const lastCoreBeforeValidationRunIndex = 97

func indexState(t *testing.T, conn *pgx.Conn) (exists, valid bool) {
	t.Helper()
	err := conn.QueryRow(context.Background(), `SELECT indisvalid FROM pg_index WHERE indexrelid = to_regclass('patch_runs_validation_run_id')`).Scan(&valid)
	if err == pgx.ErrNoRows {
		return false, false
	}
	if err != nil {
		t.Fatal(err)
	}
	return true, valid
}

func runMigrations(t *testing.T, dbURL string) {
	t.Helper()
	if err := pmmigrate.Run(dbURL, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("migrate.Run: %v", err)
	}
}

func TestValidationRunIndexBuildsWithoutBlockingWrites(t *testing.T) {
	ctx := context.Background()
	dbURL, conn := scratchDatabase(t)
	migrateTo(t, pmmigrate.Open, dbURL, lastCoreBeforeValidationRunIndex)
	if _, err := conn.Exec(ctx, `INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key) VALUES ('h1', 'h1', 'linux', '1', NOW(), 'h1', 'h1')`); err != nil {
		t.Fatal(err)
	}
	older, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := older.Exec(ctx, `INSERT INTO patch_runs (id, host_id, job_id, patch_type, status, created_at, updated_at) VALUES ('r-old', 'h1', 'j-old', 'patch_all', 'completed', NOW(), NOW())`); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- pmmigrate.Run(dbURL, slog.New(slog.NewTextHandler(io.Discard, nil))) }()

	writer, err := pgx.Connect(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = writer.Close(ctx) }()
	deadline := time.Now().Add(20 * time.Second)
	for {
		var waiting bool
		if err := writer.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE datname = current_database() AND query ILIKE 'CREATE INDEX%patch_runs_validation_run_id%' AND wait_event_type IS NOT NULL)`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("migrations finished before the index build waited on the open transaction: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("the index build never started")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := writer.Exec(ctx, `SET lock_timeout = '2s'`); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Exec(ctx, `INSERT INTO patch_runs (id, host_id, job_id, patch_type, status, created_at, updated_at) VALUES ('r-new', 'h1', 'j-new', 'patch_all', 'completed', NOW(), NOW())`); err != nil {
		t.Fatalf("a patch run write was blocked while the index was being built: %v", err)
	}
	if err := older.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("migrate.Run: %v", err)
	}
	if exists, valid := indexState(t, conn); !exists || !valid {
		t.Fatalf("index after upgrade: exists %v, valid %v", exists, valid)
	}

	runMigrations(t, dbURL)
	migrateTo(t, pmmigrate.Open, dbURL, lastCoreBeforeValidationRunIndex+1)
	if _, err := conn.Exec(ctx, `UPDATE schema_migrations SET version = $1, dirty = false`, lastCoreBeforeValidationRunIndex); err != nil {
		t.Fatal(err)
	}
	runMigrations(t, dbURL)
	if exists, valid := indexState(t, conn); !exists || !valid {
		t.Fatalf("index after re-running 000098 and 000100: exists %v, valid %v", exists, valid)
	}
}

func TestAnInvalidValidationRunIndexIsRebuilt(t *testing.T) {
	ctx := context.Background()
	dbURL, conn := scratchDatabase(t)
	migrateTo(t, pmmigrate.Open, dbURL, lastCoreBeforeValidationRunIndex+1)
	if _, err := conn.Exec(ctx, `UPDATE pg_index SET indisvalid = false WHERE indexrelid = to_regclass('patch_runs_validation_run_id')`); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `UPDATE schema_migrations SET version = $1, dirty = false`, lastCoreBeforeValidationRunIndex); err != nil {
		t.Fatal(err)
	}
	if exists, valid := indexState(t, conn); !exists || valid {
		t.Fatalf("simulated failed build: exists %v, valid %v", exists, valid)
	}
	runMigrations(t, dbURL)
	if exists, valid := indexState(t, conn); !exists || !valid {
		t.Fatalf("index after the retry: exists %v, valid %v", exists, valid)
	}

	migrateTo(t, pmmigrate.Open, dbURL, lastCoreBeforeValidationRunIndex)
	if exists, _ := indexState(t, conn); exists {
		t.Fatal("down left the index")
	}
}
