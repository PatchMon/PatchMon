package commands

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"patchmon-agent/internal/client"
	"patchmon-agent/internal/config"
)

func verdictServer(t *testing.T) (*client.Client, func() []map[string]any) {
	t.Helper()
	var mu sync.Mutex
	var posts []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/output") {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			posts = append(posts, body)
			mu.Unlock()
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(srv.Close)

	dir := t.TempDir()
	m := config.New()
	m.SetConfigFile(filepath.Join(dir, "config.yml"))
	cfg := m.GetConfig()
	cfg.PatchmonServer = srv.URL
	cfg.CredentialsFile = filepath.Join(dir, "credentials.yml")
	cfg.LogFile = filepath.Join(dir, "logs", "agent.log")
	if err := m.SaveCredentials("id", "key"); err != nil {
		t.Fatal(err)
	}
	prevCfg, prevDetect := cfgManager, detectRebootRequired
	t.Cleanup(func() { cfgManager, detectRebootRequired = prevCfg, prevDetect })
	cfgManager = m
	return client.New(m, logger), func() []map[string]any {
		mu.Lock()
		defer mu.Unlock()
		return append([]map[string]any(nil), posts...)
	}
}

func TestSendPatchSucceededCarriesRebootVerdict(t *testing.T) {
	const runID = "11111111-1111-4111-8111-111111111111"
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	for _, tc := range []struct {
		name    string
		dryRun  bool
		detect  func() (bool, string)
		stage   string
		verdict any
	}{
		{"reboot needed", false, func() (bool, string) { return true, "Reboot flag file exists (/var/run/reboot-required)" }, "completed", true},
		{"no reboot needed", false, func() (bool, string) { return false, "" }, "completed", false},
		{"detector fails", false, func() (bool, string) { panic("boom") }, "completed", nil},
		{"detector hangs", false, func() (bool, string) { <-release; return true, "" }, "completed", nil},
		{"dry run", true, nil, "dry_run_completed", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, posts := verdictServer(t)
			prevTimeout := rebootCheckTimeout
			t.Cleanup(func() { rebootCheckTimeout = prevTimeout })
			rebootCheckTimeout = 100 * time.Millisecond
			detectRebootRequired = tc.detect
			var verdict *bool
			if !tc.dryRun {
				verdict = postPatchRebootVerdict()
			}
			if err := sendPatchSucceeded(context.Background(), c, runID, tc.dryRun, "done", verdict); err != nil {
				t.Fatal(err)
			}
			got := posts()
			if len(got) != 1 || got[0]["stage"] != tc.stage {
				t.Fatalf("posts = %+v", got)
			}
			v, present := got[0]["reboot_required"]
			if tc.verdict == nil {
				if present {
					t.Fatalf("reboot_required must be omitted, got %v", v)
				}
				return
			}
			if v != tc.verdict {
				t.Fatalf("reboot_required = %v, want %v", v, tc.verdict)
			}
		})
	}
}
