package vuln

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/handler"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/server"
)

func vulnPages(t *testing.T, seed ...string) http.Handler {
	t.Helper()
	d := pgtest.OpenEmpty(t)
	for _, sql := range seed {
		if _, err := d.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	a, r := &api{d: server.ModuleDeps{DB: d}}, chi.NewRouter()
	r.Get("/summary", a.summary)
	r.Get("/actions", a.actions)
	r.Get("/cves", a.listCVEs)
	r.Get("/packages", a.listPackages)
	r.Get("/hosts/{hostId}", a.getHost)
	return r
}

const seedVulnHosts = `INSERT INTO hosts (id, friendly_name, os_type, os_version, status, api_id, api_key, created_at, updated_at)
	SELECT id, name, 'debian', '12', 'active', id, id, NOW(), NOW() FROM (VALUES ('c', 'Gamma prod'), ('b', 'beta'), ('a', 'alpha')) v(id, name)`

func TestVulnerabilityPagesAddUpTheRows(t *testing.T) {
	pages := vulnPages(t, seedVulnHosts,
		`INSERT INTO vuln_cves (id, severity, cvss, epss, kev, summary, doc) VALUES ('CVE-1', 'critical', 9.8, 0.5, TRUE, 'Overflow in the parser', '{}'), ('CVE-2', 'high', 7, NULL, FALSE, NULL, '{}')`,
		`INSERT INTO host_vulnerabilities (host_id, cve_id, package_name, source_package, installed_version, fixed_version, candidate_version, source, status, exposed) VALUES
			('b', 'CVE-1', 'libx', 'x', '1', NULL, NULL, 'package', 'no_fix', FALSE),
			('a', 'CVE-1', 'libx-dev', 'x', '1', '1.9', '1.10', 'package', 'fixable', FALSE),
			('a', 'CVE-1', 'libx', 'x', '1', '1.10', '1.10', 'package', 'fixable', TRUE),
			('c', 'CVE-2', 'liby', 'y', '1', '2', NULL, 'package', 'reboot_required', FALSE),
			('b', 'CVE-2', 'liby', 'y', '1', NULL, NULL, 'package', 'no_fix', FALSE),
			('c', 'CVE-3', 'tool', '', '1', NULL, NULL, 'package', 'unconfirmed', FALSE)`,
		`INSERT INTO host_security_findings (host_id, kind, ref, severity, title, data) VALUES ('b', 'port', '1', 'low', 'Port', '{"port":1}')`)
	get := func(path string) string {
		t.Helper()
		rec := httptest.NewRecorder()
		pages.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
		}
		return rec.Body.String()
	}
	type item struct {
		ID, Name, Status, Summary string
		FixedIn                   string `json:"fixed_in"`
		FixVersion                string `json:"fix_version"`
		HostCount                 int    `json:"host_count"`
		Hosts, CVEs               any
		Packages, Binaries        []string
		Unconfirmed               int
	}
	items := func(path string) (out []item) {
		t.Helper()
		var page struct{ Items []item }
		if err := json.Unmarshal([]byte(get(path)), &page); err != nil {
			t.Fatal(err)
		}
		return page.Items
	}
	names := func(hosts any) (out []string) {
		list, _ := hosts.([]any)
		for _, h := range list {
			out = append(out, h.(map[string]any)["hostname"].(string))
		}
		return out
	}
	for path, want := range map[string][]string{
		"/cves": {
			"CVE-1 fixable 1.10 2 [alpha beta] [libx libx-dev] Overflow in the parser",
			"CVE-2 reboot_required 2 2 [Gamma prod beta] [liby] ",
			"CVE-3 unconfirmed  1 [Gamma prod] [tool] ",
		},
		"/cves?page_size=1&page=2":        {"CVE-2 reboot_required 2 2 [Gamma prod beta] [liby] "},
		"/cves?host_id=b":                 {"CVE-1 no_fix  1 [beta] [libx] Overflow in the parser", "CVE-2 no_fix  1 [beta] [liby] "},
		"/cves?search=OVERFLOW":           {"CVE-1 fixable 1.10 2 [alpha beta] [libx libx-dev] Overflow in the parser"},
		"/cves?search=liby":               {"CVE-2 reboot_required 2 2 [Gamma prod beta] [liby] "},
		"/cves?search=gamma%20P":          {"CVE-2 reboot_required 2 2 [Gamma prod beta] [liby] ", "CVE-3 unconfirmed  1 [Gamma prod] [tool] "},
		"/cves?search=gamma&host_id=b":    nil,
		"/cves?fixable=true&host_id=none": nil,
	} {
		var got []string
		for _, c := range items(path) {
			got = append(got, fmt.Sprintf("%s %s %s %d %v %v %s", c.ID, c.Status, c.FixedIn, c.HostCount, names(c.Hosts), c.Packages, c.Summary))
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s:\n%q, want\n%q", path, got, want)
		}
	}
	var got []string
	for _, p := range items("/packages") {
		got = append(got, fmt.Sprintf("%s %v %v %v %d %s", p.Name, p.Binaries, p.CVEs, p.Hosts, p.Unconfirmed, p.FixVersion))
	}
	if want := []string{"x [libx libx-dev] 1 2 0 1.10", "y [liby] 1 2 0 2", "tool [tool] 0 1 1 "}; !slices.Equal(got, want) {
		t.Errorf("packages %q, want %q", got, want)
	}
	hosts := map[string]string{}
	for _, a := range items("/actions") {
		hosts[a.ID] = fmt.Sprint(names(a.Hosts))
	}
	for id, want := range map[string]string{"upgrade_package:x": "[alpha]", "reboot": "[Gamma prod]", "mitigate_no_fix:x": "[beta]", "mitigate_no_fix:y": "[beta]"} {
		if hosts[id] != want {
			t.Errorf("action %s has hosts %s, want %s (all: %v)", id, hosts[id], want, hosts)
		}
	}
	for path, want := range map[string][]string{
		"/summary": {`"cves":2`, `"critical":1`, `"kev":1`, `"fixable":1`, `"unconfirmed":1`, `"exposed":1`},
		"/hosts/a": {`"summary":"Overflow in the parser"`, `"package":"libx-dev"`},
	} {
		body := get(path)
		for _, w := range want {
			if !strings.Contains(body, w) {
				t.Errorf("%s has no %s: %s", path, w, body)
			}
		}
	}
}

func TestVulnerabilityPagesWaitForMemory(t *testing.T) {
	pages := vulnPages(t, seedVulnHosts, `INSERT INTO host_vulnerabilities (host_id, cve_id, package_name, source, status) SELECT 'a', 'CVE-' || n, 'p', 'package', 'fixable' FROM generate_series(1, 60000) n`)
	place := handler.PlaceToRead(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil), 0, errors.New("unknown"))
	if place == nil {
		t.Fatal("no place for the first answer")
	}
	t.Cleanup(place.Done)
	for _, path := range []string{"/summary", "/actions", "/cves", "/packages", "/hosts/a"} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			rec := httptest.NewRecorder()
			pages.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
			if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
				t.Errorf("%d, Retry-After %q", rec.Code, rec.Header().Get("Retry-After"))
			}
		})
	}
}
