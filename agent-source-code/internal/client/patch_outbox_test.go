package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestPatchResultSurvivesClientRestart(t *testing.T) {
	for _, stage := range []string{"completed", "failed", "cancelled", "dry_run_completed"} {
		t.Run(stage, func(t *testing.T) {
			var online atomic.Bool
			var delivered atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !online.Load() {
					w.WriteHeader(503)
					return
				}
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				if body["stage"] != stage || body["output"] != "fixture output" || body["reboot_required"] != true {
					t.Errorf("lost result fields: %v", body)
				}
				if r.URL.Path != "/api/v1/patching/runs/test-run/output" {
					t.Errorf("unexpected path: %s", r.URL.Path)
				}
				delivered.Add(1)
			}))
			defer srv.Close()
			c := newTestClient(t, srv.URL)
			c.client.SetRetryCount(0)
			reboot := true
			if err := c.SendPatchFinal(context.Background(), "test-run", stage, "fixture output", "fixture diagnostic", &reboot); err == nil {
				t.Fatal("expected unavailable backend")
			}
			files, _ := filepath.Glob(filepath.Join(c.patchOutboxDir(), "*.json"))
			if len(files) != 1 {
				t.Fatalf("receipts: %v", files)
			}
			data, _ := os.ReadFile(files[0])
			if strings.Contains(string(data), "test-api-key") {
				t.Fatal("credential in receipt")
			}
			info, _ := os.Stat(files[0])
			if info.Mode().Perm()&0077 != 0 {
				t.Fatal("receipt is not private")
			}
			fresh := newTestClient(t, srv.URL)
			fresh.patchStateDir = c.patchStateDir
			fresh.client.SetRetryCount(0)
			online.Store(true)
			if n, err := fresh.FlushPatchResults(context.Background()); err != nil || n != 1 {
				t.Fatalf("replay: %d %v", n, err)
			}
			if n, err := fresh.FlushPatchResults(context.Background()); err != nil || n != 0 {
				t.Fatalf("second replay: %d %v", n, err)
			}
			if delivered.Load() != 1 {
				t.Fatal("unexpected delivery count")
			}
		})
	}
}
func TestPatchOutboxEnrollmentIsolation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(503) }))
	defer srv.Close()
	c := newTestClient(t, srv.URL)
	c.client.SetRetryCount(0)
	if err := c.SendPatchOutput(context.Background(), "run", "completed", "output", ""); err == nil {
		t.Fatal("expected failure")
	}
	c.credentials.APIID = "replacement-enrollment"
	if n, err := c.FlushPatchResults(context.Background()); err != nil || n != 0 {
		t.Fatalf("cross-enrollment replay: %d %v", n, err)
	}
}
func TestPatchOutboxKeepsUnacknowledgedAndMalformedReceipts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(403) }))
	defer srv.Close()
	c := newTestClient(t, srv.URL)
	c.client.SetRetryCount(0)
	_ = c.SendPatchFinal(context.Background(), "run", "failed", "output", "error", nil)
	path := filepath.Join(c.patchOutboxDir(), "broken.json")
	if err := os.WriteFile(path, []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if n, err := c.FlushPatchResults(context.Background()); err == nil || n != 0 {
		t.Fatalf("unconfirmed results: %d %v", n, err)
	}
	files, _ := filepath.Glob(filepath.Join(c.patchOutboxDir(), "*.json"))
	if len(files) != 2 {
		t.Fatalf("lost receipts: %v", files)
	}
}
func TestPatchOutboxDiskFailureStillReports(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) { calls.Add(1) }))
	defer srv.Close()
	c := newTestClient(t, srv.URL)
	c.patchStateDir = filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(c.patchStateDir, []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := c.SendPatchFinal(context.Background(), "run", "completed", "", "", nil); err == nil {
		t.Fatal("disk error hidden")
	}
	if calls.Load() != 1 {
		t.Fatal("disk failure prevented best-effort delivery")
	}
}
