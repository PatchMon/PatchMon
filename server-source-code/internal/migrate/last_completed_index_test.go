package migrate_test

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	pmmigrate "github.com/PatchMon/PatchMon/server-source-code/internal/migrate"
)

func TestLastCompletedRunIndex(t *testing.T) {
	ctx := context.Background()
	dbURL, conn := scratchDatabase(t)
	valid := func() (ok bool) {
		t.Helper()
		if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_index WHERE indexrelid = to_regclass('patch_runs_host_last_completed') AND indisvalid)`).Scan(&ok); err != nil {
			t.Fatal(err)
		}
		return ok
	}
	for _, step := range []struct {
		version uint
		want    bool
	}{{136, true}, {135, false}, {136, true}} {
		migrateTo(t, pmmigrate.Open, dbURL, step.version)
		if got := valid(); got != step.want {
			t.Fatalf("at %d the index exists: %v, want %v", step.version, got, step.want)
		}
	}
	if _, err := conn.Exec(ctx, `SET enable_seqscan = off; SET enable_bitmapscan = off`); err != nil {
		t.Fatal(err)
	}
	rows, err := conn.Query(ctx, `EXPLAIN SELECT completed_at FROM patch_runs WHERE host_id = 'h1' AND status = 'completed' AND NOT dry_run
		AND completed_at IS NOT NULL ORDER BY completed_at DESC LIMIT 1`)
	if err != nil {
		t.Fatal(err)
	}
	lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	if plan := strings.Join(lines, "\n"); !strings.Contains(plan, "patch_runs_host_last_completed") || strings.Contains(plan, "Sort") {
		t.Fatalf("the lookup does not read one entry of the index:\n%s", plan)
	}
}
