package store

import (
	"context"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/google/uuid"
)

func TestAStoppedRunTakesOutputUntilItsAgentReportsTheEnd(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	ctx := context.Background()
	runs := NewPatchRunsStore(d)
	for name, tc := range map[string]struct {
		status, started, osType string
		pending, takes          bool
	}{
		"running":                                     {"running", "1 hour", "linux", false, true},
		"stopped, end not reported":                   {"cancelled", "1 hour", "linux", true, true},
		"the same on Windows":                         {"cancelled", "1 hour", "windows", true, true},
		"timed out, end not reported":                 {"timed_out", "5 hours", "linux", true, true},
		"stopped, end reported":                       {"cancelled", "1 hour", "linux", false, false},
		"timed out, end reported":                     {"timed_out", "1 hour", "linux", false, false},
		"stopped, the agent says nothing for 6 hours": {"cancelled", "7 hours", "linux", true, false},
		"completed, whatever the flag":                {"completed", "1 hour", "linux", true, false},
		"failed, whatever the flag":                   {"failed", "1 hour", "linux", true, false},
		"disconnected":                                {"agent_disconnected", "1 hour", "linux", true, false},
	} {
		t.Run(name, func(t *testing.T) {
			id := uuid.NewString()
			if _, err := d.Exec(ctx, `INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key) VALUES ($1, $1, $2, '1', NOW(), $1, $1)`, id, tc.osType); err != nil {
				t.Fatal(err)
			}
			if _, err := runs.CreateRun(ctx, id, id, id, "patch_all", nil, nil, nil, false, nil, nil, nil, nil, &CreateRunOpts{InitialStatus: "running"}); err != nil {
				t.Fatal(err)
			}
			if _, err := d.Exec(ctx, `UPDATE patch_runs SET status = $2, agent_end_pending = $3, started_at = NOW() - $4::interval, updated_at = NOW() - INTERVAL '30 minutes', shell_output = 'a' WHERE id = $1`,
				id, tc.status, tc.pending, tc.started); err != nil {
				t.Fatal(err)
			}
			read := func() (output, status string, touched, pending bool) {
				t.Helper()
				if err := d.RawQueryRow(ctx, `SELECT shell_output, status, updated_at > NOW() - INTERVAL '10 minutes', agent_end_pending FROM patch_runs WHERE id = $1`, id).Scan(&output, &status, &touched, &pending); err != nil {
					t.Fatal(err)
				}
				return output, status, touched, pending
			}
			if _, err := runs.UpdateOutput(ctx, id, tc.osType, "progress", "", ""); err != nil {
				t.Fatal(err)
			}
			if _, _, touched, _ := read(); touched != tc.takes {
				t.Errorf("heartbeat taken = %v, want %v", touched, tc.takes)
			}
			if _, err := runs.UpdateOutput(ctx, id, tc.osType, "progress", "b", ""); err != nil {
				t.Fatal(err)
			}
			want := map[bool]string{true: "ab", false: "a"}[tc.takes]
			if output, status, _, pending := read(); output != want || status != tc.status || pending != tc.pending {
				t.Errorf("output %q, status %s, waiting %v; want %q, %s, %v", output, status, pending, want, tc.status, tc.pending)
			}
		})
	}
}

func TestAStoppedRunKeepsNoMoreOutputThanARunningOne(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	ctx := context.Background()
	runs := NewPatchRunsStore(d)
	id := uuid.NewString()
	if _, err := d.Exec(ctx, `INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key) VALUES ($1, $1, 'linux', '1', NOW(), $1, $1)`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := runs.CreateRun(ctx, id, id, id, "patch_all", nil, nil, nil, false, nil, nil, nil, nil, &CreateRunOpts{InitialStatus: "running"}); err != nil {
		t.Fatal(err)
	}
	if n, err := runs.Cancel(ctx, id, "Cancelled by user"); err != nil || n != 1 {
		t.Fatalf("cancel: %d %v", n, err)
	}
	for range 5 {
		if _, err := runs.UpdateOutput(ctx, id, "linux", "progress", strings.Repeat("a", 1<<20), ""); err != nil {
			t.Fatal(err)
		}
	}
	const note = "The rest is left out until the run ends.]\n"
	var stored int
	var tail string
	if err := d.RawQueryRow(ctx, `SELECT octet_length(shell_output), right(shell_output, $2) FROM patch_runs WHERE id = $1`, id, len(note)).Scan(&stored, &tail); err != nil {
		t.Fatal(err)
	}
	if stored < MaxStoredOutput || stored > MaxStoredOutput+200 || tail != note {
		t.Fatalf("stored %d bytes, ending in %q; want about %d and the note", stored, tail, MaxStoredOutput)
	}
	id = uuid.NewString()
	if _, err := d.Exec(ctx, `INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key) VALUES ($1, $1, 'linux', '1', NOW(), $1, $1)`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := runs.CreateRun(ctx, id, id, id, "patch_all", nil, nil, nil, false, nil, nil, nil, nil, &CreateRunOpts{InitialStatus: "running"}); err != nil {
		t.Fatal(err)
	}
	if _, err := runs.UpdateOutput(ctx, id, "linux", StageInterrupted, "", strings.Repeat("e", 1<<20)); err != nil {
		t.Fatal(err)
	}
	var text int
	if err := d.RawQueryRow(ctx, `SELECT octet_length(error_message) FROM patch_runs WHERE id = $1`, id).Scan(&text); err != nil || text == 0 || text > 1<<16 {
		t.Fatalf("the text of a cut-off run has %d bytes: %v", text, err)
	}
}
