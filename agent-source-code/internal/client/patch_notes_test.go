package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func leftRunIDs(t *testing.T, c *Client) []string {
	t.Helper()
	left, err := c.LeftPatchRuns()
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, n := range left {
		ids = append(ids, n.RunID)
	}
	return ids
}

func TestPatchNoteHoldsOnlyTheRunItsStartAndItsService(t *testing.T) {
	c := newTestClient(t, "http://127.0.0.1:1")
	start := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := c.NotePatchRun("run-1", start, true); err != nil {
		t.Fatal(err)
	}
	path := c.patchNotePath("run-1")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil || len(fields) != 3 || fields["service"] != true || fields["run_id"] != "run-1" || fields["started_at"] != start.UTC().Format(time.RFC3339) {
		t.Fatalf("note = %s (%v)", raw, err)
	}
	if info, err := os.Lstat(path); err != nil || runtime.GOOS != "windows" && info.Mode() != 0600 {
		t.Fatalf("mode %v %v, want 0600", info.Mode(), err)
	}
	if got := leftRunIDs(t, c); len(got) != 1 || got[0] != "run-1" {
		t.Fatalf("left = %v", got)
	}
	c.ForgetPatchRun("run-1")
	c.ForgetPatchRun("run-1")
	if entries, _ := os.ReadDir(c.patchOutboxDir()); len(entries) != 0 {
		t.Fatalf("still on disk: %v", entries)
	}
}

func TestUnusablePatchNotesAreRemoved(t *testing.T) {
	c := newTestClient(t, "http://127.0.0.1:1")
	if err := c.NotePatchRun("good", time.Now(), true); err != nil {
		t.Fatal(err)
	}
	if err := c.NotePatchRun("old", time.Now().Add(-patchReceiptMaxAge-time.Hour), true); err != nil {
		t.Fatal(err)
	}
	dir := c.patchOutboxDir()
	valid := `{"run_id":"%","started_at":"` + time.Now().UTC().Format(time.RFC3339) + `"}`
	for name, content := range map[string]string{
		filepath.Base(c.patchNotePath("garbage")): "{",
		filepath.Base(c.patchNotePath("no-id")):   strings.Replace(valid, "%", "", 1),
		filepath.Base(c.patchNotePath("no-time")): `{"run_id":"no-time"}`,
		filepath.Base(c.patchNotePath("large")):   strings.Replace(valid, "%", "large", 1) + strings.Repeat(" ", patchNoteMaxSize),
		"other.run":                               strings.Replace(valid, "%", "renamed", 1),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	target := filepath.Join(t.TempDir(), "target")
	if err := os.WriteFile(target, []byte(strings.Replace(valid, "%", "linked", 1)), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, c.patchNotePath("linked")); err != nil && runtime.GOOS != "windows" {
		t.Fatal(err)
	}

	if got := leftRunIDs(t, c); len(got) != 1 || got[0] != "good" {
		t.Fatalf("left = %v, want only the usable note", got)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != filepath.Base(c.patchNotePath("good")) {
		t.Fatalf("on disk: %v %v", entries, err)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("the link's target must stay: %v", err)
	}
}

func TestAResultOnDiskReplacesTheNote(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }))
	defer srv.Close()
	c := newTestClient(t, srv.URL)
	c.client.SetRetryCount(0)
	note := func() {
		t.Helper()
		if err := c.NotePatchRun("run-1", time.Now(), true); err != nil {
			t.Fatal(err)
		}
	}
	note()
	if err := c.SendPatchFinal(context.Background(), "run-1", "completed", "done", "", nil); err == nil {
		t.Fatal("the server is down")
	}
	if _, err := os.Lstat(c.patchNotePath("run-1")); !os.IsNotExist(err) {
		t.Fatalf("the note must go once the result is on disk: %v", err)
	}
	receipt := filepath.Join(c.patchOutboxDir(), patchReceiptName("run-1"))
	for _, name := range []string{receipt, receipt + patchRejectedSuffix} {
		note()
		if got := leftRunIDs(t, c); len(got) != 0 {
			t.Fatalf("%s: left = %v, want none: the run has a result", filepath.Base(name), got)
		}
		if _, err := os.Lstat(c.patchNotePath("run-1")); !os.IsNotExist(err) {
			t.Fatalf("the note stays: %v", err)
		}
		_ = os.Rename(receipt, receipt+patchRejectedSuffix)
	}
}

func TestCutOffReportKeepsTheNoteUntilTheServerAnswers(t *testing.T) {
	var status atomic.Int32
	var body map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body = nil
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.WriteHeader(int(status.Load()))
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL)
	c.client.SetRetryCount(0)
	for code, answered := range map[int]bool{
		http.StatusServiceUnavailable: false, http.StatusUnauthorized: false, http.StatusForbidden: false,
		http.StatusOK: true, http.StatusNotFound: true, http.StatusBadRequest: true,
	} {
		if err := c.NotePatchRun("run-1", time.Now(), true); err != nil {
			t.Fatal(err)
		}
		status.Store(int32(code))
		err := c.SendPatchCutOff(context.Background(), "run-1")
		if left := leftRunIDs(t, c); (err == nil) != answered || (len(left) == 0) != answered {
			t.Errorf("%d: err = %v, left = %v, want answered = %v", code, err, left, answered)
		}
		if body["stage"] != "interrupted" || body["error_message"] != patchCutOffMessage || len(body) != 2 {
			t.Errorf("%d: body = %v", code, body)
		}
	}
}
