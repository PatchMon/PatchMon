package vuln

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/hibiken/asynq"
)

type fakeAgents struct {
	mu    sync.Mutex
	info  map[string]agentregistry.ConnectionInfo
	fail  map[string]bool
	sends []string
}

func (f *fakeAgents) Get(apiID string) agentregistry.ConnectionInfo { return f.info[apiID] }

func (f *fakeAgents) SendJSONScopedWithTimeout(apiID, scope string, v any, timeout time.Duration) error {
	if timeout != scanSendTimeout {
		return errors.New("no time limit")
	}
	if f.info[apiID].Scope != scope {
		return agentregistry.ErrNotConnected
	}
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
	warn   bool
	limits map[string]int
	// elsewhere is how many hosts the other contexts of the server scan.
	elsewhere int
}

func (f fakeLicence) Refuse(context.Context, string) *license.Refusal {
	if f.refuse {
		return &license.Refusal{Body: map[string]any{"error": "module not licensed"}}
	}
	return nil
}

func (f fakeLicence) Elsewhere(context.Context) (license.Usage, error) {
	return license.Usage{Limits: map[string]int{"pmvas": f.elsewhere}}, nil
}

func (f fakeLicence) Entitlements(context.Context) license.Entitlements {
	mode := licfmt.OverLimitBlock
	if f.warn {
		mode = licfmt.OverLimitWarn
	}
	return license.Entitlements{Limits: f.limits, OverLimit: mode}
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

	startPolicyScans(agents, d, fakeLicence{limits: map[string]int{"pmvas": 3}, elsewhere: 3})(ctx, []string{"ok"})
	if len(agents.sends) != 0 {
		t.Errorf("sent past the host limit that all contexts share: %v", agents.sends)
	}

	startPolicyScans(agents, d, fakeLicence{warn: true, limits: map[string]int{"pmvas": 0}})(ctx, []string{"ok"})
	if len(agents.sends) != 0 {
		t.Errorf("warn mode sent past the host limit: %v", agents.sends)
	}

	startPolicyScans(agents, d, nil)(ctx, []string{"busy"})
	if !slices.Equal(agents.sends, []string{"api-busy"}) {
		t.Errorf("without a licence service the daily limit does not apply: %v", agents.sends)
	}
}

func TestPolicyScanWorkerStaysInItsContext(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	ctx := context.Background()
	for _, sql := range []string{
		`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key)
		 VALUES ('h1', 'h1', 'linux', '1', NOW(), 'api-h1', 'h1'), ('h2', 'h2', 'linux', '1', NOW(), 'api-h2', 'h2'), ('h3', 'h3', 'linux', '1', NOW(), 'api-h3', 'h3')`,
		`INSERT INTO host_policy_overrides (host_id, settings) VALUES
		 ('h1', '{"version":1,"integrations":{"vuln_scanning_enabled":true}}'),
		 ('h2', '{"version":1,"integrations":{"vuln_scanning_enabled":true}}')`,
	} {
		if _, err := d.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	agents := &fakeAgents{info: map[string]agentregistry.ConnectionInfo{
		"api-h1": {Connected: true, Scope: "a.example.com", Capabilities: []string{AgentCapability}},
		"api-h2": {Connected: true, Scope: "b.example.com", Capabilities: []string{AgentCapability}},
		"api-h3": {Connected: true, Scope: "a.example.com", Capabilities: []string{AgentCapability}},
	}}
	p := queue.PolicyVulnScanPayload{Host: "a.example.com", HostIDs: []string{"h1", "h2", "h3"}, ActorID: "user-1"}
	inA := hostctx.WithEntry(ctx, &hostctx.Entry{Host: "a.example.com"})
	if err := runPolicyVulnScan(inA, d, agents, fakeLicence{}, p); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(agents.sends, []string{"api-h1"}) {
		t.Fatalf("sent to %v; want only api-h1 (h2's agent is in another context, h3's scanning is off)", agents.sends)
	}
	var details string
	if err := d.RawQueryRow(ctx, `SELECT details FROM audit_logs WHERE event = 'policy_vuln_scans_started' AND user_id = 'user-1'`).Scan(&details); err != nil {
		t.Fatal(err)
	}
	if details != `{"count":1,"host_ids":["h1"]}` {
		t.Errorf("audit details %s", details)
	}

	agents.sends = nil
	if err := runPolicyVulnScan(hostctx.WithEntry(ctx, &hostctx.Entry{Host: "b.example.com"}), d, agents, fakeLicence{}, queue.PolicyVulnScanPayload{HostIDs: []string{"h2"}}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(agents.sends, []string{"api-h2"}) {
		t.Errorf("a task for context B: sent to %v", agents.sends)
	}

	w := &policyScanWorker{o: queue.MuxOpts{DB: d}}
	if err := w.ProcessTask(ctx, asynq.NewTask(queue.TypePolicyVulnScan, []byte(`{not json`))); !errors.Is(err, asynq.SkipRetry) {
		t.Errorf("bad payload: %v", err)
	}
	tasks, err := queue.NewPolicyVulnScanTasks(queue.PolicyVulnScanPayload{HostIDs: []string{"h1"}})
	if err != nil || len(tasks) != 1 {
		t.Fatal(err)
	}
	if err := w.ProcessTask(ctx, tasks[0]); err != nil {
		t.Errorf("a worker with no registry must do nothing: %v", err)
	}
}
