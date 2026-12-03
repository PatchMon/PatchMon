package store

import (
	"context"
	"testing"

	"github.com/google/uuid"
)

func TestEmptyProgressKeepsARunningRunFresh(t *testing.T) {
	d, hosts := identityTestDB(t)
	ctx := context.Background()
	runs := NewPatchRunsStore(d)
	for _, osType := range []string{"Ubuntu", "Windows"} {
		host := pendingHost(t, hosts)
		id := uuid.New().String()
		if _, err := runs.CreateRun(ctx, id, host.ID, "job-"+id, "patch_all", nil, nil, nil, false, nil, nil, nil, nil, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := runs.UpdateOutput(ctx, id, osType, "started", "", ""); err != nil {
			t.Fatal(err)
		}
		if _, err := runs.UpdateOutput(ctx, id, osType, "progress", "line\n", ""); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Exec(ctx, `UPDATE patch_runs SET updated_at = updated_at - interval '1 hour' WHERE id = $1`, id); err != nil {
			t.Fatal(err)
		}
		if _, err := runs.UpdateOutput(ctx, id, osType, "progress", "", ""); err != nil {
			t.Fatal(err)
		}
		var fresh bool
		var out string
		if err := d.RawQueryRow(ctx, `SELECT updated_at > NOW() - interval '1 minute', COALESCE(shell_output, '') FROM patch_runs WHERE id = $1`, id).Scan(&fresh, &out); err != nil {
			t.Fatal(err)
		}
		if !fresh {
			t.Errorf("%s: an empty progress report did not refresh updated_at, so the stall sweep would time the run out", osType)
		}
		if out != "line\n" {
			t.Errorf("%s: shell_output = %q, want the streamed line unchanged", osType, out)
		}

		if _, err := runs.UpdateOutput(ctx, id, osType, "failed", "x", "boom"); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Exec(ctx, `UPDATE patch_runs SET updated_at = updated_at - interval '1 hour' WHERE id = $1`, id); err != nil {
			t.Fatal(err)
		}
		if _, err := runs.UpdateOutput(ctx, id, osType, "progress", "", ""); err != nil {
			t.Fatal(err)
		}
		if err := d.RawQueryRow(ctx, `SELECT updated_at > NOW() - interval '1 minute' FROM patch_runs WHERE id = $1`, id).Scan(&fresh); err != nil {
			t.Fatal(err)
		}
		if fresh {
			t.Errorf("%s: an empty progress report touched a finished run", osType)
		}
	}
}
