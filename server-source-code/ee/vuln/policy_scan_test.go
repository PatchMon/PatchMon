package vuln

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

type fakeAgents struct {
	mu    sync.Mutex
	info  map[string]agentregistry.ConnectionInfo
	fail  map[string]bool
	sends []string
}

func (f *fakeAgents) Get(apiID string) agentregistry.ConnectionInfo { return f.info[apiID] }

func (f *fakeAgents) SendJSON(apiID string, v any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if m, ok := v.(map[string]any); !ok || m["type"] != "vuln_scan" {
		return errors.New("unexpected message")
	}
	if f.fail[apiID] {
		return agentregistry.ErrNotConnected
	}
	f.sends = append(f.sends, apiID)
	return nil
}

type fakeLicence struct {
	refuse bool
	limits map[string]int
}

func (f fakeLicence) Refuse(context.Context, string) *license.Refusal {
	if f.refuse {
		return &license.Refusal{Body: map[string]any{"error": "module not licensed"}}
	}
	return nil
}

func (f fakeLicence) Entitlements(context.Context) license.Entitlements {
	return license.Entitlements{Limits: f.limits}
}

func TestPolicyScanStarter(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	ctx := context.Background()
	for _, h := range []struct{ id, os string }{
		{"ok", "linux"}, {"offline", "linux"}, {"elsewhere", "linux"}, {"windows", "windows"},
		{"old-agent", "linux"}, {"busy", "linux"}, {"send-fails", "linux"}, {"not-asked", "linux"},
	} {
		if _, err := d.Exec(ctx, `INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key)
		    VALUES ($1, $1, $2, '1', NOW(), 'api-' || $1, $1)`, h.id, h.os); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.Exec(ctx, `INSERT INTO vuln_scan_requests (host_id, day, count) VALUES ('busy', CURRENT_DATE, 5)`); err != nil {
		t.Fatal(err)
	}
	connected := agentregistry.ConnectionInfo{Connected: true, Capabilities: []string{AgentCapability}}
	agents := &fakeAgents{
		info: map[string]agentregistry.ConnectionInfo{
			"api-ok": connected, "api-windows": connected, "api-busy": connected, "api-send-fails": connected, "api-not-asked": connected,
			"api-offline":   {Connected: false, Capabilities: []string{AgentCapability}},
			"api-elsewhere": {Connected: true, Scope: "other-context.example.com", Capabilities: []string{AgentCapability}},
			"api-old-agent": {Connected: true},
		},
		fail: map[string]bool{"api-send-fails": true},
	}
	asked := []string{"ok", "offline", "elsewhere", "windows", "old-agent", "busy", "send-fails", "missing-host"}

	startPolicyScans(agents, d, fakeLicence{limits: map[string]int{"pmvas_scans_day": 5}})(ctx, asked)
	if !slices.Equal(agents.sends, []string{"api-ok"}) {
		t.Fatalf("sent to %v, want only api-ok", agents.sends)
	}
	var manual int
	if err := d.RawQueryRow(ctx, `SELECT count(*) FROM vuln_manual_requests WHERE host_id = 'ok'`).Scan(&manual); err != nil || manual != 1 {
		t.Errorf("manual request not recorded for the scanned host: %d %v", manual, err)
	}

	agents.sends = nil
	startPolicyScans(agents, d, fakeLicence{})(ctx, []string{"ok"})
	if len(agents.sends) != 0 {
		t.Errorf("a host asked to scan in the last hour was asked again: %v", agents.sends)
	}
	if _, err := d.Exec(ctx, `UPDATE vuln_manual_requests SET requested_at = NOW() - INTERVAL '61 minutes' WHERE host_id = 'ok'`); err != nil {
		t.Fatal(err)
	}
	startPolicyScans(agents, d, fakeLicence{})(ctx, []string{"ok"})
	if !slices.Equal(agents.sends, []string{"api-ok"}) {
		t.Errorf("a host past the hour was not asked again: %v", agents.sends)
	}
	if _, err := d.Exec(ctx, `DELETE FROM vuln_manual_requests`); err != nil {
		t.Fatal(err)
	}

	agents.sends = nil
	startPolicyScans(agents, d, fakeLicence{refuse: true})(ctx, []string{"ok"})
	if len(agents.sends) != 0 {
		t.Errorf("sent with the module refused: %v", agents.sends)
	}

	startPolicyScans(agents, d, fakeLicence{limits: map[string]int{"pmvas": 0}})(ctx, []string{"ok"})
	if len(agents.sends) != 0 {
		t.Errorf("sent past the host limit: %v", agents.sends)
	}

	startPolicyScans(agents, d, nil)(ctx, []string{"busy"})
	if !slices.Equal(agents.sends, []string{"api-busy"}) {
		t.Errorf("without a licence service the daily limit does not apply: %v", agents.sends)
	}
}
