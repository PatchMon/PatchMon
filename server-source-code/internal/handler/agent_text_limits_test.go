package handler

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/alerts"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestPatchResultsHaveTheirOwnMemory(t *testing.T) {
	f := newPostPatchFixture(t)
	hostID := newAgentHost(t, f.d)
	runID := f.runningRun(hostID, "never")
	shrinkBudgets(t, 32*mib, 32*mib, 50*time.Millisecond)
	for _, lane := range []agentLane{reportLane, scanLane} {
		for _, b := range []*bodyBudget{lane.bodies, lane.decoded} {
			mustAcquire(t, b, "", 32*mib)
		}
	}
	output := strings.Repeat("Setting up example ...\n", 20<<10)
	if code := f.post(f.h.ServePatchOutput, hostID, runID, "/output", `{"stage":"completed","output":`+quoted(t, output)+`}`); code != http.StatusOK {
		t.Fatalf("a patch result while reports and scans hold all their memory: %d", code)
	}
	var status string
	if err := f.d.RawQueryRow(f.ctx, `SELECT status FROM patch_runs WHERE id = $1`, runID).Scan(&status); err != nil || status != "completed" {
		t.Errorf("run is %s, %v", status, err)
	}
	mustAcquire(t, patchLane.bodies, "", 32*mib)
	if code := f.post(f.h.ServePatchOutput, hostID, runID, "/output", `{"stage":"completed","output":`+quoted(t, output)+`}`); code != http.StatusServiceUnavailable {
		t.Errorf("a patch result without memory of its own: %d", code)
	}
}

func quoted(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestPatchOutputHasAnUpperEnd(t *testing.T) {
	f := newPostPatchFixture(t)
	hostID := newAgentHost(t, f.d)
	runID := f.runningRun(hostID, "never")
	stored := func() string {
		t.Helper()
		var out string
		if err := f.d.RawQueryRow(f.ctx, `SELECT shell_output FROM patch_runs WHERE id = $1`, runID).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	piece := quoted(t, strings.Repeat("é", 300<<10))
	for range 8 {
		if code := f.post(f.h.ServePatchOutput, hostID, runID, "/output", `{"stage":"progress","output":`+piece+`}`); code != http.StatusOK {
			t.Fatalf("progress: %d", code)
		}
	}
	got := stored()
	if note := strings.Count(got, "The rest is left out until the run ends"); note != 1 || len(got) < store.MaxStoredOutput || len(got) > store.MaxStoredOutput+store.MaxLiveOutput+200 {
		t.Errorf("live output: %d bytes, %d notes", len(got), note)
	}
	final := "START" + strings.Repeat("x", 3*store.MaxStoredOutput) + "END"
	if code := f.post(f.h.ServePatchOutput, hostID, runID, "/output", `{"stage":"completed","output":"`+final+`"}`); code != http.StatusOK {
		t.Fatalf("final: %d", code)
	}
	if got = stored(); len(got) > store.MaxStoredOutput || !strings.HasPrefix(got, "START") || !strings.HasSuffix(got, "END") || !strings.Contains(got, "left out here") {
		t.Errorf("final output: %d bytes", len(got))
	}
}

func TestWaitsEndBeforeTheRequestDoes(t *testing.T) {
	shrinkBudgets(t, mib, mib, 20*time.Second)
	defer func(least time.Duration) { agentBodyLeast = least }(agentBodyLeast)
	agentBodyLeast = 200 * time.Millisecond
	mustAcquire(t, reportLane.decoded, "", mib)
	for _, tc := range []struct {
		name     string
		deadline time.Duration
		want     time.Duration
	}{
		{"time left", agentBodyWork + 600*time.Millisecond, 600 * time.Millisecond},
		{"a slow upload took it", agentBodyWork - time.Second, 200 * time.Millisecond},
		{"the request ends first", 50 * time.Millisecond, 0},
	} {
		ctx, cancel := context.WithTimeout(t.Context(), tc.deadline)
		start := time.Now()
		_, err := waitForMemory(httptest.NewRequest(http.MethodPost, "/", nil).WithContext(ctx), reportLane.decoded, 1)
		cancel()
		if took := time.Since(start); err == nil || took < tc.want || took > tc.want+400*time.Millisecond {
			t.Errorf("%s: %v after %v, want about %v", tc.name, err, took, tc.want)
		}
	}
}

// Cut texts must not make the server ask for the same report again: agents hash the whole text.
func TestCutTextsAreNotAskedForAgain(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	hosts := store.NewHostsStore(d)
	h := NewInstallHandler(hosts, store.NewSettingsStore(d), nil, store.NewReportStore(d), nil)
	host := newTestHost(t, hosts, "active")
	long := strings.Repeat("é", 100<<10)
	p := store.ReportPayload{OSType: "debian", OSVersion: "12" + long, Hostname: "h" + long, CPUModel: long, KernelVersion: long, SystemUptime: long, RebootReason: long, Architecture: long,
		AgentVersion: "2.2.0", PackageManager: "apt", DNSServers: []string{long}, NetworkInterfaces: json.RawMessage(`[]`),
		Packages:     []store.ReportPackage{{Name: "bash", CurrentVersion: "5" + long, Description: long, Category: long}},
		Repositories: []store.ReportRepository{{Name: "r" + long, URL: "https://example.org/" + long, Distribution: "bookworm" + long, Components: "main", RepoType: "deb"}}}
	var err error
	if p.Hashes.PackagesHash, err = CanonicalPackagesHash(p.Packages); err != nil {
		t.Fatal(err)
	}
	if p.Hashes.ReposHash, err = CanonicalReposHash(p.Repositories); err != nil {
		t.Fatal(err)
	}
	if p.Hashes.InterfacesHash, err = CanonicalInterfacesHash(nil); err != nil {
		t.Fatal(err)
	}
	p.Hashes.HostnameHash = CanonicalHostnameHash(p.Hostname)
	body, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(h.ServeUpdate))
	defer srv.Close()
	check, err := json.Marshal(map[string]any{"hashes": p.Hashes, "agentVersion": "2.2.0", "metrics": map[string]any{"cpuModel": long, "systemUptime": long, "rebootReason": long, "needsReboot": true}})
	if err != nil {
		t.Fatal(err)
	}
	for round := range 2 {
		if status, out := postReport(t, srv.URL, host, string(body)); status != http.StatusOK {
			t.Fatalf("report: %d %v", status, out)
		}
		if out := ping(t, h, host, string(check)); out["requestFull"] != nil {
			t.Errorf("round %d: the server asks again for %v", round, out["requestFull"])
		}
		var most int
		if err := d.RawQueryRow(context.Background(), `SELECT GREATEST(octet_length(hostname), octet_length(os_version), octet_length(cpu_model), octet_length(kernel_version), octet_length(system_uptime),
			octet_length(reboot_reason), octet_length(architecture), octet_length(dns_servers::text)) FROM hosts WHERE id = $1`, host.ID).Scan(&most); err != nil || most > 1024 {
			t.Errorf("round %d: the longest text of the host has %d bytes, %v", round, most, err)
		}
	}
}

// Rows that hold far more than the server accepts today must not fill its memory when all hosts are read at once.
func TestReadingAllHostsTakesLittleMemory(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	hosts := store.NewHostsStore(d)
	ctx := context.Background()
	if _, err := d.Exec(ctx, `INSERT INTO hosts (id, friendly_name, os_type, os_version, api_id, api_key, updated_at, last_update, cpu_model, kernel_version, system_uptime, selinux_status, network_interfaces, disk_details)
		SELECT 'full-' || n, 'full-' || n, 'debian', '12', 'full-' || n, 'full-' || n, NOW(), NOW(), repeat('<', 5242880), repeat('<', 5242880), repeat('<', 5242880), repeat('<', 5242880),
		jsonb_build_array(jsonb_build_object('name', repeat('<', 5242880))), jsonb_build_array(jsonb_build_object('name', repeat('<', 5242880))) FROM generate_series(1, 40) n`); err != nil {
		t.Fatal(err)
	}
	dashboard := store.NewDashboardStore(d)
	for name, read := range map[string]func() (int, error){
		"host down check": func() (int, error) {
			_, err := alerts.ProcessHostStatusMonitor(ctx, d, "", nil, nil, slog.New(slog.DiscardHandler))
			return 40, err
		},
		"list": func() (int, error) { h, err := hosts.List(ctx); return len(h), err },
		"scoped API": func() (int, error) {
			h, _, _, err := hosts.ListForScopedApi(ctx, nil, nil, true)
			return len(h), err
		},
		"recent hosts": func() (int, error) { h, err := dashboard.GetRecentCollection(ctx, 100); return len(h), err },
	} {
		var n int
		var err error
		live := peakHeap(func() { n, err = read() })
		if err != nil || n < 40 || live > 16*mib {
			t.Errorf("%s: %d hosts, %d MiB more heap, %v", name, n, live/mib, err)
		}
	}
}
