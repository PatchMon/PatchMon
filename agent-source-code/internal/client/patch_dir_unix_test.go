//go:build !windows

package client

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func asRoot(t *testing.T, owned func(*syscall.Stat_t) bool) {
	t.Helper()
	user, check := patchDirUser, patchDirOwned
	t.Cleanup(func() { patchDirUser, patchDirOwned = user, check })
	patchDirUser = func() int { return 0 }
	patchDirOwned = owned
}

func TestRootRefusesAResultsFolderOfAnotherAccount(t *testing.T) {
	mine := func(st *syscall.Stat_t) bool { return int(st.Uid) == os.Getuid() }
	for name, tc := range map[string]struct {
		owned   func(*syscall.Stat_t) bool
		prepare func(t *testing.T, state, outbox, victim string)
		refused bool
	}{
		"no folder yet": {mine, func(*testing.T, string, string, string) {}, false},
		"root's own": {mine, func(t *testing.T, _, outbox, _ string) {
			if err := os.MkdirAll(outbox, 0o700); err != nil {
				t.Fatal(err)
			}
		}, false},
		"the enrolment is a link": {mine, func(t *testing.T, state, outbox, victim string) {
			if err := os.MkdirAll(state, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(victim, outbox); err != nil {
				t.Fatal(err)
			}
		}, true},
		"the folder is a link": {mine, func(t *testing.T, state, _, victim string) {
			if err := os.Symlink(victim, state); err != nil {
				t.Fatal(err)
			}
		}, true},
		"another owner": {func(*syscall.Stat_t) bool { return false }, func(t *testing.T, _, outbox, _ string) {
			if err := os.MkdirAll(outbox, 0o700); err != nil {
				t.Fatal(err)
			}
		}, true},
		"others can write": {mine, func(t *testing.T, state, outbox, _ string) {
			if err := os.MkdirAll(outbox, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(state, 0o770); err != nil {
				t.Fatal(err)
			}
		}, true},
	} {
		t.Run(name, func(t *testing.T) {
			c := newTestClient(t, "http://127.0.0.1:1")
			root := t.TempDir()
			c.patchStateDir = filepath.Join(root, "results")
			victim := filepath.Join(root, "victim")
			if err := os.MkdirAll(victim, 0o700); err != nil {
				t.Fatal(err)
			}
			old := time.Now().Add(-30 * 24 * time.Hour)
			for _, f := range []string{"setup.run", "daemon.json"} {
				p := filepath.Join(victim, f)
				if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Chtimes(p, old, old); err != nil {
					t.Fatal(err)
				}
			}
			tc.prepare(t, c.patchStateDir, c.patchOutboxDir(), victim)
			asRoot(t, tc.owned)
			_, leftErr := c.LeftPatchRuns()
			_, flushErr := c.FlushPatchResults(context.Background())
			noteErr := c.NotePatchRun("run-1", time.Now(), true)
			c.ForgetPatchRun("run-1")
			for what, err := range map[string]error{"LeftPatchRuns": leftErr, "NotePatchRun": noteErr} {
				if (err != nil) != tc.refused {
					t.Errorf("%s: %v, want refused = %v", what, err, tc.refused)
				}
			}
			if flushErr != nil {
				t.Errorf("FlushPatchResults: %v", flushErr)
			}
			entries, err := os.ReadDir(victim)
			if err != nil || len(entries) != 2 || entries[0].Name() != "daemon.json" || entries[1].Name() != "setup.run" {
				t.Errorf("root changed the linked folder: %v %v", entries, err)
			}
		})
	}
}
