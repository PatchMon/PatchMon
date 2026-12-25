package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/jsonlimit"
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
	return decodeAgentBody(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)), shape, &v)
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
		{"interfaces", `{"networkInterfaces":[`, `{}`, `]}`, "networkInterfaces", 100000, report},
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
		if status, _ := agentBodyRefusal(err); err == nil || errors.Is(err, io.EOF) || status != http.StatusBadRequest {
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
		if got > uint64(7*len(tc.body)) {
			t.Errorf("%s: refusing a %d MiB body allocated %d MiB", tc.name, len(tc.body)/mib, got/mib)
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
		{"interfaces", listBody(`{"packages":[{"name":"a"}],"networkInterfaces":[`, `0`, `]}`, 100001), store.ReportRejectedTooManyEntries, "full", "more than 100000 entries in networkInterfaces", install.ServeUpdate},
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

func TestPatchResultWithManyItemsStillCounts(t *testing.T) {
	var body patchOutputReq
	raw := []byte(listBody(`{"stage":"completed","output":"done","items":[`, `{"kind":"wua","id":"x","status":"installed"}`, `]}`, 10*store.MaxItemsPerReport))
	if err := decodeAgentBody(httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(raw)), patchOutputShape, &body); err != nil || body.Stage != "completed" {
		t.Fatalf("a final result with %d items was refused: %v", 10*store.MaxItemsPerReport, err)
	}
}
