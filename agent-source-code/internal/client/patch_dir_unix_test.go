//go:build !windows

package client

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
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

func TestARefusedResultsFolderDoesNotFailADeliveredResult(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		failed bool
	}{"server took it": {http.StatusOK, false}, "server refused it": {http.StatusInternalServerError, true}} {
		t.Run(name, func(t *testing.T) {
			var posts atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				posts.Add(1)
				w.WriteHeader(tc.status)
			}))
			defer srv.Close()
			c := newTestClient(t, srv.URL)
			c.client.SetRetryCount(0)
			c.patchStateDir = filepath.Join(t.TempDir(), "results")
			if err := os.MkdirAll(c.patchOutboxDir(), 0o700); err != nil {
				t.Fatal(err)
			}
			asRoot(t, func(*syscall.Stat_t) bool { return false })
			err := c.SendPatchFinal(context.Background(), "run-1", "completed", "output", "", nil)
			if (err != nil) != tc.failed || posts.Load() == 0 {
				t.Errorf("err = %v after %d posts, want failed = %v", err, posts.Load(), tc.failed)
			}
			if tc.failed && !strings.Contains(err.Error(), "conversion to the patchmon user that did not finish") {
				t.Errorf("the error does not name the cause: %v", err)
			}
			if entries, err := os.ReadDir(c.patchOutboxDir()); err != nil || len(entries) != 0 {
				t.Errorf("root wrote into the refused folder: %v %v", entries, err)
			}
		})
	}
}

func TestPatchOutboxDiskFailureStillReportsForRoot(t *testing.T) {
	asRoot(t, func(st *syscall.Stat_t) bool { return int(st.Uid) == os.Getuid() })
	TestPatchOutboxDiskFailureStillReports(t)
}
