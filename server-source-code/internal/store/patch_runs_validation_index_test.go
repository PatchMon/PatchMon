package store

import (
	"context"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func TestApprovedRunLookupUsesTheValidationRunIndex(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	tx, err := d.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SET LOCAL enable_seqscan = off`); err != nil {
		t.Fatal(err)
	}
	rows, err := tx.Query(ctx, `EXPLAIN SELECT id FROM patch_runs WHERE validation_run_id = 'v' ORDER BY created_at DESC, id DESC LIMIT 1`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan strings.Builder
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		plan.WriteString(line + "\n")
	}
	if !strings.Contains(plan.String(), "patch_runs_validation_run_id") {
		t.Fatalf("lookup by validation_run_id does not use its index:\n%s", plan.String())
	}
}
