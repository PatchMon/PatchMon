package handler

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/jsonlimit"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const mib = 1 << 20

// listBody puts n times el between open and end.
func listBody(open, el, end string, n int) string {
	return open + strings.TrimSuffix(strings.Repeat(el+",", n), ",") + end
}

// filledBody is a list body of about size bytes.
func filledBody(open, el, end string, size int) string {
	return listBody(open, el, end, (size-len(open)-len(end))/(len(el)+1))
}

func decodeText[T any](shape *jsonlimit.Shape[T], body string) error {
	var v T
	done, err := decodeAgentBody(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)), shape, &v)
	done()
	return err
}

func TestAgentBodyListLimits(t *testing.T) {
	report := func(b string) error { return decodeText(reportShape, b) }
	compliance := func(b string) error { return decodeText(complianceShape, b) }
	docker := func(b string) error { return decodeText(dockerShape, b) }
	status := func(b string) error { return decodeText(integrationStatusShape, b) }
	for _, tc := range []struct {
		name, open, el, end, list string
		max                       int
		decode                    func(string) error
	}{
		{"packages", `{"packages":[`, `{}`, `]}`, "packages", 40000, report},
		{"repositories", `{"repositories":[`, `{}`, `]}`, "repositories", 10000, report},
		{"update categories", `{"packages":[{"wuaCategories":[`, `""`, `]}]}`, "packages.wuaCategories", 40000, report},
		{"interfaces", `{"networkInterfaces":[`, `{}`, `]}`, "networkInterfaces", 300000, report},
		{"disks", `{"diskDetails":[`, `{}`, `]}`, "diskDetails", 100000, report},
		{"name servers", `{"dnsServers":[`, `""`, `]}`, "dnsServers", 1000, report},
		{"check-in disks", `{"metrics":{"diskDetails":[`, `{}`, `]}}`, "metrics.diskDetails", 20000, func(b string) error { return decodeText(pingShape, b) }},
		{"scan results", `{"scans":[{"results":[`, `{}`, `]}]}`, "scans.results", 50000, compliance},
		{"scans", `{"scans":[`, `{}`, `]}`, "scans", 5000, compliance},
		{"single scan results", `{"profile_name":"cis","results":[`, `{}`, `]}`, "results", 50000, compliance},
		{"containers", `{"containers":[`, `{}`, `]}`, "containers", 10000, docker},
		{"images", `{"images":[`, `{}`, `]}`, "images", 20000, docker},
		{"volumes", `{"volumes":[`, `{}`, `]}`, "volumes", 20000, docker},
		{"container labels", `{"containers":[{"labels":{`, `"a":""`, `}}]}`, "containers.labels", 200000, docker},
		{"address pools", `{"networks":[{"ipam":[`, `[]`, `]}]}`, "networks.ipam", 100000, docker},
		{"image checks", `{"results":[`, `{}`, `]}`, "results", 5000, func(b string) error { return decodeText(dockerImageChecksShape, b) }},
		{"components", `{"components":{`, `"a":""`, `}}`, "components", 5000, status},
		{"scanner details", `{"scanner_info":{"a":[`, `[]`, `]}}`, "scanner_info", 20000, status},
		{"install events", `{"install_events":[`, `{}`, `]}`, "install_events", 20000, status},
		{"patch result items", `{"items":[`, `{}`, `]}`, "items", 5000, func(b string) error { return decodeText(patchOutputShape, b) }},
		{"patch items", `{"items":[`, `{}`, `]}`, "items", 5000, func(b string) error { return decodeText(patchItemsShape, b) }},
	} {
		if err := tc.decode(listBody(tc.open, tc.el, tc.end, tc.max-1)); err != nil {
			t.Errorf("%s: %d entries refused: %v", tc.name, tc.max-1, err)
		}
		els := []string{tc.el}
		if !strings.Contains(tc.el, ":") {
			els = []string{`{}`, `0`, `""`, `[]`, `null`}
		}
		for _, el := range els {
			var limit *jsonlimit.LimitError
			if err := tc.decode(listBody(tc.open, el, tc.end, tc.max+1)); !errors.As(err, &limit) || limit.List != tc.list || limit.Max != tc.max {
				t.Errorf("%s: %d times %s: err = %v", tc.name, tc.max+1, el, err)
			}
		}
	}
}

func TestDecodeAgentBodyEmptyAndInvalid(t *testing.T) {
	for _, b := range []string{"", " \n"} {
		if err := decodeText(pingShape, b); !errors.Is(err, io.EOF) {
			t.Errorf("%q: err = %v, want io.EOF", b, err)
		}
	}
	for _, b := range []string{`{`, `{"metrics":5}`, `[1]`, `{} {}`} {
		err := decodeText(pingShape, b)
		if status, _ := agentBodyRefusal(httptest.NewRecorder(), err); err == nil || errors.Is(err, io.EOF) || status != http.StatusBadRequest {
			t.Errorf("%q: err = %v, status %d", b, err, status)
		}
	}
}

func allocated(fn func()) uint64 {
	runtime.GC()
	var a, z runtime.MemStats
	runtime.ReadMemStats(&a)
	fn()
	runtime.ReadMemStats(&z)
	return z.TotalAlloc - a.TotalAlloc
}

func TestRefusedAgentBodyCostsLittleMoreThanItsSize(t *testing.T) {
	report := func(b string) error { return decodeText(reportShape, b) }
	compliance := func(b string) error { return decodeText(complianceShape, b) }
	for _, tc := range []struct {
		name, body string
		decode     func(string) error
	}{
		{"packages, objects", filledBody(`{"packages":[`, `{}`, `]}`, 5*mib), report},
		{"packages, numbers", filledBody(`{"packages":[`, `0`, `]}`, 5*mib), report},
		{"results, numbers", filledBody(`{"scans":[{"results":[`, `0`, `]}]}`, 20*mib), compliance},
		{"results, objects", filledBody(`{"scans":[{"results":[`, `{}`, `]}]}`, 20*mib), compliance},
		{"scans, numbers", filledBody(`{"scans":[`, `0`, `]}`, 20*mib), compliance},
	} {
		var err error
		got := allocated(func() { err = tc.decode(tc.body) })
		var limit *jsonlimit.LimitError
		if !errors.As(err, &limit) {
			t.Errorf("%s: err = %v", tc.name, err)
		}
		t.Logf("%s: %d MiB body, %d MiB allocated", tc.name, len(tc.body)/mib, got/mib)
		if got > uint64(len(tc.body))+mib {
			t.Errorf("%s: refusing a %d MiB body allocated %d MiB", tc.name, len(tc.body)/mib, got/mib)
		}
	}
}

func TestAcceptedAgentBodyCostsAFewTimesItsSize(t *testing.T) {
	report := func(b string) error { return decodeText(reportShape, b) }
	compliance := func(b string) error { return decodeText(complianceShape, b) }
	genuineReport, genuineScan := string(hostReportOf(t, 7438)), string(scanUploadOf(t, 2))
	for _, tc := range []struct {
		name, body string
		most       int
		decode     func(string) error
	}{
		{"large report", genuineReport, 4 * len(genuineReport), report},
		{"large scan upload", genuineScan, 4 * len(genuineScan), compliance},
		{"packages at the limit", listBody(`{"packages":[`, `{}`, `]}`, 40000), 32 * mib, report},
		{"results at the limit", listBody(`{"scans":[{"results":[`, `{}`, `]}]}`, 50000), 64 * mib, compliance},
	} {
		var err error
		got := allocated(func() { err = tc.decode(tc.body) })
		t.Logf("%s: %.1f MiB body, %.1f MiB allocated", tc.name, float64(len(tc.body))/mib, float64(got)/mib)
		if err != nil || got > uint64(tc.most) {
			t.Errorf("%s: err = %v, %d MiB allocated, want at most %d MiB", tc.name, err, got/mib, tc.most/mib)
		}
	}
}

// hostReportOf is a report as an agent sends it, with n packages of about 590 bytes each.
func hostReportOf(t testing.TB, n int) []byte {
	t.Helper()
	p := store.ReportPayload{OSType: "debian", OSVersion: "12", Hostname: "large-host", AgentVersion: "2.2.0", PackageManager: "apt", DNSServers: []string{"192.0.2.53"}}
	for i := range n {
		available := fmt.Sprintf("1:%d.4.2-1+deb12u%d", i%30, i%7+1)
		p.Packages = append(p.Packages, store.ReportPackage{
			Name: fmt.Sprintf("libexample%d-dev", i), CurrentVersion: fmt.Sprintf("1:%d.4.2-1+deb12u%d", i%30, i%7), AvailableVersion: &available,
			NeedsUpdate: i%9 == 0, IsSecurityUpdate: i%27 == 0, Category: "libdevel", SourceRepository: "http://deb.debian.org/debian bookworm-updates/main",
			Description: strings.Repeat("Development files, headers and static libraries for an example. ", 5),
		})
	}
	for i := range 60 {
		p.Repositories = append(p.Repositories, store.ReportRepository{Name: fmt.Sprintf("repo-%d", i), URL: fmt.Sprintf("https://packages.example.org/%d/debian", i), Distribution: "bookworm", Components: "main contrib", RepoType: "deb", IsEnabled: true, IsSecure: true})
	}
	ifaces := make([]models.NetworkInterface, 500)
	for i := range ifaces {
		ifaces[i] = models.NetworkInterface{Name: fmt.Sprintf("veth%07x", i), Type: "ethernet", MACAddress: fmt.Sprintf("02:42:ac:11:%02x:%02x", i/256, i%256), MTU: 1500, Status: "up", LinkSpeed: 10000, Duplex: "full",
			Addresses: []models.NetworkAddress{{Address: fmt.Sprintf("fe80::42:%x", i), Family: "inet6", Netmask: "/64"}}}
	}
	p.NetworkInterfaces, _ = json.Marshal(ifaces)
	var err error
	if p.Hashes.PackagesHash, err = CanonicalPackagesHash(p.Packages); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// scanUploadOf is a compliance upload as an agent sends it, with 1,701 results of about 3.4 KB in each scan.
func scanUploadOf(t testing.TB, scans int) []byte {
	t.Helper()
	p := complianceScanPayload{Hostname: "large-host", AgentVersion: "2.2.0"}
	total, passed := 1701, 1200
	for s := range scans {
		scan := complianceScanItem{ProfileName: fmt.Sprintf("CIS Server Level %d", s+1), ProfileType: "openscap", Status: "completed", TotalRules: &total, Passed: &passed}
		for i := range total {
			scan.Results = append(scan.Results, complianceResultItem{
				RuleRef: fmt.Sprintf("xccdf_org.ssgproject.content_rule_example_%d_%d", s, i), Title: fmt.Sprintf("Ensure that setting %d is configured", i),
				Status: []string{"pass", "fail", "fail"}[i%3], Severity: "medium", Section: "5.2.1", Finding: strings.Repeat("The setting has another value. ", 12),
				Description: strings.Repeat("The system must hold this setting as the benchmark describes it. ", 26), Remediation: strings.Repeat("# edit /etc/example.conf and restart the service\n", 22),
			})
		}
		p.Scans = append(p.Scans, scan)
	}
	var err error
	if p.ComplianceHash, err = canonicalComplianceHashFromPayload(p.Scans); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestLargeGenuineReportsAreAccepted(t *testing.T) {
	d, hosts := identityDB(t)
	reports := store.NewReportStore(d)
	install := NewInstallHandler(hosts, store.NewSettingsStore(d), nil, reports, nil)
	compliance := NewComplianceHandler(store.NewComplianceStore(d), hosts, nil, nil, nil, nil, "", nil, reports)

	for _, packages := range []int{3719, 2 * 3719} {
		host := newTestHost(t, hosts, "active")
		body := hostReportOf(t, packages)
		srv := httptest.NewServer(http.HandlerFunc(install.ServeUpdate))
		status, out := postReport(t, srv.URL, host, string(body))
		srv.Close()
		t.Logf("host report: %.1f MB, %d packages: %d", float64(len(body))/1e6, packages, status)
		if status != http.StatusOK || out["packagesProcessed"] != float64(packages) {
			t.Errorf("%d packages: %d %v", packages, status, out)
		}
	}
	for _, scans := range []int{1, 2} {
		host := newTestHost(t, hosts, "active")
		body := scanUploadOf(t, scans)
		srv := httptest.NewServer(http.HandlerFunc(compliance.ReceiveScans))
		status, out := postReport(t, srv.URL, host, string(body))
		srv.Close()
		t.Logf("compliance upload: %.1f MB, %d results: %d", float64(len(body))/1e6, scans*1701, status)
		if status != http.StatusOK || out["scans_received"] != float64(scans) {
			t.Errorf("%d scans: %d %v", scans, status, out)
		}
	}
}

func lastActivity(t *testing.T, d *database.DB, hostID string) (status, kind, message string) {
	t.Helper()
	if err := d.RawQueryRow(context.Background(),
		`SELECT status, report_type, COALESCE(error_message, '') FROM update_history WHERE host_id = $1 ORDER BY timestamp DESC LIMIT 1`, hostID).
		Scan(&status, &kind, &message); err != nil {
		t.Fatal(err)
	}
	return status, kind, message
}

func TestRefusedListsShowOnTheHost(t *testing.T) {
	d, hosts := identityDB(t)
	reports := store.NewReportStore(d)
	install := NewInstallHandler(hosts, store.NewSettingsStore(d), nil, reports, nil)
	docker := NewIntegrationsHandler(hosts, store.NewDockerStore(d), nil, d, nil, reports, nil)
	compliance := NewComplianceHandler(store.NewComplianceStore(d), hosts, nil, nil, nil, nil, "", nil, reports)

	for _, tc := range []struct {
		name, body, code, kind, message string
		serve                           http.HandlerFunc
	}{
		{"packages", listBody(`{"packages":[`, `0`, `]}`, 40001), store.ReportRejectedTooManyPackages, "full", "more than 40000 packages; one report can hold 10000", install.ServeUpdate},
		{"interfaces", listBody(`{"packages":[{"name":"a"}],"networkInterfaces":[`, `0`, `]}`, 300001), store.ReportRejectedTooManyEntries, "full", "more than 300000 entries in networkInterfaces", install.ServeUpdate},
		{"check-in", listBody(`{"metrics":{"diskDetails":[`, `0`, `]}}`, 20001), "", "ping", "more than 20000 entries in metrics.diskDetails", install.ServePing},
		{"docker", listBody(`{"containers":[`, `0`, `]}`, 10001), "", "docker", "more than 10000 entries in containers", docker.ReceiveDockerData},
		{"compliance", listBody(`{"scans":[{"results":[`, `0`, `]}]}`, 50001), "", "compliance", "more than 50000 entries in scans.results", compliance.ReceiveScans},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host := newTestHost(t, hosts, "active")
			srv := httptest.NewServer(tc.serve)
			defer srv.Close()
			status, out := postReport(t, srv.URL, host, tc.body)
			if text, _ := out["error"].(string); status != http.StatusRequestEntityTooLarge || !strings.Contains(text, tc.message) {
				t.Fatalf("got %d %v", status, out)
			}
			if state, kind, message := lastActivity(t, d, host.ID); state != "error" || kind != tc.kind || !strings.Contains(message, tc.message) {
				t.Errorf("activity row = (%s, %s, %q)", state, kind, message)
			}
			got := reportRejection(t, d, host.ID)
			if tc.code == "" {
				if got.at != nil {
					t.Errorf("the host is flagged as having a rejected package report: %+v", got)
				}
				return
			}
			if out["code"] != tc.code || got.at == nil || *got.reason != tc.code || !strings.Contains(*got.message, tc.message) {
				t.Errorf("code %v, host flag %+v", out["code"], got)
			}
		})
	}
}

func TestLongTextsAreRefused(t *testing.T) {
	d, hosts := identityDB(t)
	reports := store.NewReportStore(d)
	install := NewInstallHandler(hosts, store.NewSettingsStore(d), nil, reports, nil)
	docker := NewIntegrationsHandler(hosts, store.NewDockerStore(d), nil, d, nil, reports, nil)
	compliance := NewComplianceHandler(store.NewComplianceStore(d), hosts, nil, nil, nil, nil, "", nil, reports)
	longest, longer := strings.Repeat("<", jsonlimit.MaxText), strings.Repeat("<", jsonlimit.MaxText+1)
	for _, tc := range []struct {
		name, open, end, kind, text string
		serve                       http.HandlerFunc
	}{
		{"report", `{"osType":"debian","packages":[{"name":"a","description":"`, `"}]}`, "full", "packages.description", install.ServeUpdate},
		{"docker", `{"containers":[{"container_id":"a","labels":{"b":"`, `"}}]}`, "docker", "containers.labels.b", docker.ReceiveDockerData},
		{"compliance", `{"scans":[{"profile_name":"cis","profile_type":"openscap","results":[{"rule_ref":"r","status":"fail","remediation":"`, `"}]}]}`, "compliance", "scans.results.remediation", compliance.ReceiveScans},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(tc.serve)
			defer srv.Close()
			host := newTestHost(t, hosts, "active")
			if status, out := postReport(t, srv.URL, host, tc.open+longest+tc.end); status != http.StatusOK {
				t.Fatalf("a text at the limit: %d %v", status, out)
			}
			status, out := postReport(t, srv.URL, host, tc.open+longer+tc.end)
			want := "a text in " + tc.text + " that is longer than 1mb"
			if text, _ := out["error"].(string); status != http.StatusRequestEntityTooLarge || !strings.Contains(text, want) {
				t.Fatalf("got %d %v", status, out)
			}
			if state, kind, message := lastActivity(t, d, host.ID); state != "error" || kind != tc.kind || !strings.Contains(message, want) {
				t.Errorf("activity row = (%s, %s, %q)", state, kind, message)
			}
			got := reportRejection(t, d, host.ID)
			if flagged := got.at != nil; flagged != (tc.kind == "full") || flagged && (*got.reason != store.ReportRejectedTextTooLong || out["code"] != *got.reason) {
				t.Errorf("host flag %+v, code %v", got, out["code"])
			}
		})
	}
	patch := func(n int) error {
		return decodeText(patchOutputShape, `{"stage":"completed","output":"`+strings.Repeat("x", n)+`"}`)
	}
	if err := patch(8 * mib); err != nil {
		t.Errorf("a patch result of 8 MiB: %v", err)
	}
	var text *jsonlimit.TextError
	if err := patch(8*mib + 1); !errors.As(err, &text) || text.Text != "output" {
		t.Errorf("a longer patch result: %v", err)
	}
}

func TestReportSizeIsTheSizeOfTheRequest(t *testing.T) {
	d, hosts := identityDB(t)
	srv := httptest.NewServer(http.HandlerFunc(NewInstallHandler(hosts, store.NewSettingsStore(d), nil, store.NewReportStore(d), nil).ServeUpdate))
	defer srv.Close()
	host := newTestHost(t, hosts, "active")
	body := `{"osType":"debian","packages":[{"name":"a","currentVersion":"1","description":"` + strings.Repeat("<", 200<<10) + `"}]}`
	if status, out := postReport(t, srv.URL, host, body); status != http.StatusOK {
		t.Fatalf("%d %v", status, out)
	}
	var kb float64
	if err := d.RawQueryRow(context.Background(), `SELECT payload_size_kb FROM update_history WHERE host_id = $1`, host.ID).Scan(&kb); err != nil || kb != float64(len(body))/1024 {
		t.Errorf("recorded %v KB, want %v, err %v", kb, float64(len(body))/1024, err)
	}
	var description string
	if err := d.RawQueryRow(context.Background(), `SELECT description FROM packages WHERE name = 'a'`).Scan(&description); err != nil || description != strings.Repeat("<", 128<<10) {
		t.Errorf("stored a description of %d bytes, err %v", len(description), err)
	}
}

// Text that grows when it is decoded, normalised or written again must not take more than its budget counts.
func TestAwkwardTextStaysNearItsBudget(t *testing.T) {
	d, hosts := identityDB(t)
	reports := store.NewReportStore(d)
	install := NewInstallHandler(hosts, store.NewSettingsStore(d), nil, reports, nil)
	compliance := NewComplianceHandler(store.NewComplianceStore(d), hosts, nil, nil, nil, nil, "", nil, reports)
	docker := NewIntegrationsHandler(hosts, store.NewDockerStore(d), nil, d, nil, reports, nil)
	row := func(format string, n int) string {
		rows := make([]string, n)
		for i := range rows {
			rows[i] = fmt.Sprintf(format, i)
		}
		return strings.Join(rows, ",")
	}
	const text = 1000 << 10
	for _, el := range []string{"a", "<", "\xff", "\u2028"} {
		fill := strings.Repeat(el, text/len(el))
		for _, tc := range []struct {
			name, body string
			most       uint64
			serve      http.HandlerFunc
		}{
			{"report", `{"osType":"debian","packages":[` + strings.ReplaceAll(row(`{"name":"awkward%d","currentVersion":"1","description":"#"}`, 5), "#", fill) + `]}`, 90 * mib, install.ServeUpdate},
			{"scan", `{"scans":[{"profile_name":"x","profile_type":"openscap","results":[` + strings.ReplaceAll(row(`{"rule_ref":"r%d","status":"fail","finding":"#"}`, 10), "#", fill) + `]}]}`, 90 * mib, compliance.ReceiveScans},
			{"status", `{"integration":"compliance","status":"installing","install_events":[` + strings.ReplaceAll(row(`{"step":"s%d","message":"#"}`, 5), "#", fill) + `]}`, 110 * mib, docker.ReceiveIntegrationStatus},
		} {
			srv := httptest.NewServer(tc.serve)
			host := newTestHost(t, hosts, "active")
			var status int
			var out map[string]any
			live := peakHeap(func() { status, out = postReport(t, srv.URL, host, tc.body) })
			srv.Close()
			t.Logf("%s of %q: %d MiB sent, %d MiB more heap at most", tc.name, el, len(tc.body)/mib, live/mib)
			if status != http.StatusOK || live > tc.most {
				t.Errorf("%s of %q: %d %v, %d MiB more heap, want at most %d", tc.name, el, status, out, live/mib, tc.most/mib)
			}
		}
	}
}

func TestPatchResultWithManyItemsStillCounts(t *testing.T) {
	var body patchOutputReq
	raw := []byte(listBody(`{"stage":"completed","output":"done","items":[`, `{"kind":"wua","id":"x","status":"installed"}`, `]}`, 10*store.MaxItemsPerReport))
	done, err := decodeAgentBody(httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(raw)), patchOutputShape, &body)
	defer done()
	if err != nil || body.Stage != "completed" {
		t.Fatalf("a final result with %d items was refused: %v", 10*store.MaxItemsPerReport, err)
	}
}

func shrinkBudgets(t *testing.T, bodies, decoded int64, wait time.Duration) {
	t.Helper()
	oldReport, oldScan, oldPatch, oldWait, oldSlow := reportLane, scanLane, patchLane, agentBodyWait, agentBodySlow
	reportLane = agentLane{newBodyBudget(bodies), newBodyBudget(decoded)}
	scanLane = agentLane{newBodyBudget(bodies), newBodyBudget(decoded)}
	patchLane = agentLane{newBodyBudget(bodies), newBodyBudget(decoded)}
	agentBodyWait = wait
	t.Cleanup(func() {
		reportLane, scanLane, patchLane, agentBodyWait, agentBodySlow = oldReport, oldScan, oldPatch, oldWait, oldSlow
	})
}

func nothingLeftOver(t *testing.T) {
	t.Helper()
	for name, b := range map[string]*bodyBudget{
		"report bodies": reportLane.bodies, "decoded reports": reportLane.decoded, "scan bodies": scanLane.bodies, "decoded scans": scanLane.decoded,
	} {
		b.mu.Lock()
		if b.used != 0 || len(b.waiting) != 0 || len(b.contexts) != 0 {
			t.Errorf("%s: %d bytes, %d waiting, %d contexts left over", name, b.used, len(b.waiting), len(b.contexts))
		}
		b.mu.Unlock()
	}
}

func inContext(t *testing.T, name string, serve http.HandlerFunc) *httptest.Server {
	t.Helper()
	res := hostctx.NewConfigResolver(&config.Config{}, &config.ResolvedConfig{AgentUpdateBodyLimitBytes: 5 * mib}, nil)
	limited := middleware.BodyLimitFor(res, func(c *config.ResolvedConfig) int64 { return c.AgentUpdateBodyLimitBytes })(serve)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		limited.ServeHTTP(w, r.WithContext(hostctx.WithEntry(r.Context(), &hostctx.Entry{ID: name, Host: name + ".example.test"})))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestAgentBodiesShareMemoryPerContext(t *testing.T) {
	d, hosts := identityDB(t)
	install := NewInstallHandler(hosts, store.NewSettingsStore(d), nil, store.NewReportStore(d), nil)
	a, b := inContext(t, "a", install.ServeUpdate), inContext(t, "b", install.ServeUpdate)
	body := string(hostReportOf(t, 1000))
	const limit = 32 * mib

	for _, tc := range []struct {
		name string
		hold func() *bodyBudget
	}{
		{"bodies", func() *bodyBudget { return reportLane.bodies }},
		{"decoded", func() *bodyBudget { return reportLane.decoded }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			shrinkBudgets(t, limit, limit, 300*time.Millisecond)
			release := mustAcquire(t, tc.hold(), "a.example.test", limit/2)
			host := newTestHost(t, hosts, "active")
			req, _ := http.NewRequest(http.MethodPost, a.URL, strings.NewReader(body))
			req.Header.Set("X-API-ID", host.ApiID)
			req.Header.Set("X-API-KEY", host.ApiKey)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("Retry-After") != "30" {
				t.Errorf("full context: %d, Retry-After %q", resp.StatusCode, resp.Header.Get("Retry-After"))
			}
			if state, kind, message := lastActivity(t, d, host.ID); state != "error" || kind != "full" || !strings.Contains(message, "busy") {
				t.Errorf("activity row = (%s, %s, %q)", state, kind, message)
			}
			if got := reportRejection(t, d, host.ID); got.at != nil {
				t.Errorf("a busy server flagged the host's report as rejected: %+v", got)
			}
			if status, out := postReport(t, b.URL, host, body); status != http.StatusOK {
				t.Errorf("another context: %d %v", status, out)
			}

			agentBodyWait = 20 * time.Second
			go func() {
				time.Sleep(50 * time.Millisecond)
				release()
			}()
			if status, out := postReport(t, a.URL, host, body); status != http.StatusOK {
				t.Errorf("after waiting: %d %v", status, out)
			}
			for _, bad := range []string{
				`{"packages":[{"name":` + strings.Repeat("1", 100<<10) + `}]}`, `{"packages":[` + strings.Repeat(" ", 100<<10) + `}`,
				listBody(`{"packages":[`, `0`, `]}`, 40001), listBody(`{"packages":[`, `{"name":"a"}`, `]}`, maxReportPackages+1),
			} {
				if status, _ := postReport(t, a.URL, host, bad); status < 400 || status >= 500 {
					t.Errorf("a bad report got %d", status)
				}
			}
			nothingLeftOver(t)
		})
	}
}

func TestASlowBodyGivesWay(t *testing.T) {
	d, hosts := identityDB(t)
	install := NewInstallHandler(hosts, store.NewSettingsStore(d), nil, store.NewReportStore(d), nil)
	shrinkBudgets(t, 10*mib, 64*mib, 20*time.Second)
	agentBodySlow = 300 * time.Millisecond
	type answer struct {
		hostID, retry string
		status        int
	}
	answers := make(chan answer, 2)
	var conns []net.Conn
	for _, name := range []string{"a", "b"} {
		host := newTestHost(t, hosts, "active")
		conn, err := net.Dial("tcp", inContext(t, name, install.ServeUpdate).Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close() }()
		conns = append(conns, conn)
		if _, err = fmt.Fprintf(conn, "POST / HTTP/1.1\r\nHost: x\r\nX-API-ID: %s\r\nX-API-KEY: %s\r\nContent-Length: %d\r\n\r\n{%s", host.ApiID, host.ApiKey, 5*mib, strings.Repeat(" ", 100<<10)); err != nil {
			t.Fatal(err)
		}
		go func() {
			if resp, err := http.ReadResponse(bufio.NewReader(conn), nil); err == nil {
				answers <- answer{host.ID, resp.Header.Get("Retry-After"), resp.StatusCode}
				_ = resp.Body.Close()
			}
		}()
	}
	held := func(want int64) {
		t.Helper()
		var used int64
		for range 500 {
			reportLane.bodies.mu.Lock()
			used = reportLane.bodies.used
			reportLane.bodies.mu.Unlock()
			if used == want {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("the slow uploads hold %d bytes, want %d", used, want)
	}
	held(10 * mib)

	if status, out := postReport(t, inContext(t, "c", install.ServeUpdate).URL, newTestHost(t, hosts, "active"), string(hostReportOf(t, 1000))); status != http.StatusOK {
		t.Fatalf("a third context's report: %d %v", status, out)
	}
	select {
	case got := <-answers:
		if got.status != http.StatusServiceUnavailable || got.retry != "30" {
			t.Errorf("the slow upload got %d, Retry-After %q", got.status, got.retry)
		}
		if state, _, message := lastActivity(t, d, got.hostID); state != "error" || !strings.Contains(message, "busy") {
			t.Errorf("activity row = (%s, %q)", state, message)
		}
	case <-time.After(5 * time.Second):
		t.Error("no slow upload was answered")
	}
	for _, conn := range conns {
		_ = conn.Close()
	}
	held(0)
	nothingLeftOver(t)
}

func TestASlowReportIsStoredNextToFastOnes(t *testing.T) {
	d, hosts := identityDB(t)
	install := NewInstallHandler(hosts, store.NewSettingsStore(d), nil, store.NewReportStore(d), nil)
	report := hostReportOf(t, 1000)
	shrinkBudgets(t, 2*int64(len(report)), 64*mib, 20*time.Second)
	agentBodySlow = 1500 * time.Millisecond
	a, b := inContext(t, "a", install.ServeUpdate), inContext(t, "b", install.ServeUpdate)

	host := newTestHost(t, hosts, "active")
	req, err := http.NewRequest(http.MethodPost, a.URL, &slowReader{b: report, pieces: 30, pause: 100 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	req.ContentLength = int64(len(report))
	req.Header.Set("X-API-ID", host.ApiID)
	req.Header.Set("X-API-KEY", host.ApiKey)
	slow := make(chan error, 1)
	go func() {
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			defer func() { _ = resp.Body.Close() }()
			if resp.StatusCode != http.StatusOK {
				err = fmt.Errorf("status %d", resp.StatusCode)
			}
		}
		slow <- err
	}()
	fast := 0
	for start := time.Now(); time.Since(start) < 2800*time.Millisecond; fast++ {
		if status, out := postReport(t, b.URL, newTestHost(t, hosts, "active"), string(report)); status != http.StatusOK {
			t.Fatalf("a fast report: %d %v", status, out)
		}
	}
	if err := <-slow; err != nil {
		t.Errorf("the slow report, next to %d fast ones: %v", fast, err)
	}
}

type slowReader struct {
	b      []byte
	pieces int
	pause  time.Duration
	at     int
}

func (r *slowReader) Read(p []byte) (int, error) {
	if r.at == len(r.b) {
		return 0, io.EOF
	}
	time.Sleep(r.pause)
	n := copy(p, r.b[r.at:min(len(r.b), r.at+len(r.b)/r.pieces+1)])
	r.at += n
	return n, nil
}

func TestScansDoNotHoldUpHostReports(t *testing.T) {
	d, hosts := identityDB(t)
	reports := store.NewReportStore(d)
	install := NewInstallHandler(hosts, store.NewSettingsStore(d), nil, reports, nil)
	docker := NewIntegrationsHandler(hosts, store.NewDockerStore(d), nil, d, nil, reports, nil)
	compliance := NewComplianceHandler(store.NewComplianceStore(d), hosts, nil, nil, nil, nil, "", nil, reports)
	shrinkBudgets(t, 32*mib, 32*mib, 50*time.Millisecond)
	host := newTestHost(t, hosts, "active")
	report, scan := string(hostReportOf(t, 1000)), string(scanUploadOf(t, 1))
	containers := listBody(`{"containers":[`, `{"container_id":"0123456789abcdef","name":"web"}`, `]}`, 2000)

	mustAcquire(t, scanLane.bodies, "x.example.test", 16*mib)
	mustAcquire(t, scanLane.bodies, "y.example.test", 16*mib)
	if status, _ := postReport(t, inContext(t, "a", compliance.ReceiveScans).URL, host, scan[:4*mib]); status != http.StatusServiceUnavailable {
		t.Errorf("a scan upload with the scan memory full: %d", status)
	}
	if status, _ := postReport(t, inContext(t, "a", docker.ReceiveDockerData).URL, host, containers); status != http.StatusServiceUnavailable {
		t.Errorf("a Docker upload with the scan memory full: %d", status)
	}
	if status, out := postReport(t, inContext(t, "a", install.ServeUpdate).URL, host, report); status != http.StatusOK {
		t.Errorf("a host report with the scan memory full: %d %v", status, out)
	}
}

func TestCheckInsDoNotWaitForLargeReports(t *testing.T) {
	d, hosts := identityDB(t)
	shrinkBudgets(t, mib, mib, time.Millisecond)
	mustAcquire(t, reportLane.bodies, "", mib)
	mustAcquire(t, reportLane.decoded, "", mib)
	h := NewInstallHandler(hosts, store.NewSettingsStore(d), nil, store.NewReportStore(d), nil)
	disks := listBody(`{"metrics":{"diskDetails":[`, `{"name":"/dev/mapper/vg0-data","size":"100G","mountpoint":"/srv/data/volume"}`, `]}}`, 100)
	if out := ping(t, h, newTestHost(t, hosts, "active"), disks); out["hashGate"] != true {
		t.Errorf("a %d KiB check-in with both budgets full: %v", len(disks)>>10, out)
	}
}

func TestChunkedAgentBodies(t *testing.T) {
	body := filledBody(`{"packages":[`, `{"name":"bash","currentVersion":"5.2"}`, `]}`, mib)
	for _, text := range []string{"", body} {
		req := httptest.NewRequest(http.MethodPost, "/", io.MultiReader(strings.NewReader(text)))
		if req.ContentLength != -1 {
			t.Fatalf("test request has a length: %d", req.ContentLength)
		}
		var v store.ReportPayload
		done, err := decodeAgentBody(req, reportShape, &v)
		done()
		if text == "" && !errors.Is(err, io.EOF) || text != "" && (err != nil || len(v.Packages) == 0) {
			t.Errorf("%d bytes: %v, %d packages", len(text), err, len(v.Packages))
		}
	}
}

type watchedBody struct {
	io.Reader
	most int64
}

func (b *watchedBody) Read(p []byte) (int, error) {
	b.most = max(b.most, reportLane.bodies.used)
	return b.Reader.Read(p)
}

func (b *watchedBody) Close() error { return nil }

func TestALargeBodyReservesNoMoreThanItsRouteAllows(t *testing.T) {
	res := hostctx.NewConfigResolver(&config.Config{}, &config.ResolvedConfig{AgentUpdateBodyLimitBytes: 5 * mib}, nil)
	for _, tc := range []struct {
		name            string
		declared, sends int64
		want            int64
	}{
		{"declared", 2 * mib, 2 * mib, 2 * mib},
		{"no length", -1, 2 * mib, 5 * mib},
		{"declared above the limit", 1 << 40, 6 * mib, 5 * mib},
	} {
		shrinkBudgets(t, 64*mib, 64*mib, time.Second)
		body := &watchedBody{Reader: strings.NewReader(filledBody(`{"packages":[{"name":"`, `x`, `"}]}`, int(tc.sends)))}
		var err error
		middleware.BodyLimitFor(res, func(c *config.ResolvedConfig) int64 { return c.AgentUpdateBodyLimitBytes })(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			var v store.ReportPayload
			var done func()
			done, err = decodeAgentBody(r, reportShape, &v)
			done()
		})).ServeHTTP(httptest.NewRecorder(), &http.Request{Method: http.MethodPost, Body: body, ContentLength: tc.declared})
		var tooLarge *http.MaxBytesError
		if body.most != tc.want || errors.As(err, &tooLarge) != (tc.sends > 5*mib) || reportLane.bodies.used != 0 {
			t.Errorf("%s: %d bytes reserved, want %d; err = %v; %d left over", tc.name, body.most, tc.want, err, reportLane.bodies.used)
		}
	}
}

// peakHeap is how much more heap fn holds at its highest, with garbage collected often.
func peakHeap(fn func()) uint64 {
	defer debug.SetGCPercent(debug.SetGCPercent(10))
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	base, peak := m.HeapAlloc, m.HeapAlloc
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			case <-time.After(time.Millisecond):
				var m runtime.MemStats
				runtime.ReadMemStats(&m)
				peak = max(peak, m.HeapAlloc)
			}
		}
	}()
	fn()
	close(stop)
	<-done
	return peak - base
}
