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
	r.Get("/installs", a.listInstalls)
	r.Get("/scans", a.listScans)
	r.Get("/hosts/{hostId}", a.getHost)
	r.Get("/cves/{id}", a.getCVE)
	r.Get("/findings", a.listFindings)
	r.Get("/findings/server-names", a.listServerNames)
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
		"/cves?search=%00":                nil,
		"/cves?host_id=%00":               nil,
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

func getJSON(t *testing.T, pages http.Handler, path string, out any) {
	t.Helper()
	rec := httptest.NewRecorder()
	pages.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
		t.Fatal(err)
	}
}

func TestAffectedRowsOfACVEComeInPages(t *testing.T) {
	pages := vulnPages(t, seedVulnHosts,
		`INSERT INTO vuln_cves (id, severity, doc, full_doc) VALUES ('CVE-1', 'high', '{}', '{"details":"all"}')`,
		`INSERT INTO host_vulnerabilities (host_id, cve_id, package_name, source, status, fixed_version)
			SELECT h, 'CVE-1', 'p' || n, 'package', CASE WHEN h = 'c' THEN 'no_fix' ELSE 'fixable' END, NULLIF('2.' || n % 3, '2.0') FROM unnest(ARRAY['a', 'b', 'c']) h, generate_series(1, 50) n`)
	seen := map[string]bool{}
	for page := 1; page <= 4; page++ {
		var out struct {
			CVE struct {
				Full json.RawMessage `json:"full_doc"`
			}
			Affected []struct {
				Host    string `json:"host_id"`
				Package string
			}
			Total, Hosts int
			Fixable      int      `json:"fixable_hosts"`
			Fixed        []string `json:"fixed_versions"`
		}
		getJSON(t, pages, fmt.Sprintf("/cves/CVE-1?page_size=60&page=%d", page), &out)
		if want := []int{60, 60, 30, 0}[page-1]; len(out.Affected) != want || out.Total != 150 || out.Hosts != 3 || out.Fixable != 2 || !slices.Equal(out.Fixed, []string{"2.1", "2.2"}) {
			t.Errorf("page %d: %d rows, want %d; %d, %d, %d, %q", page, len(out.Affected), want, out.Total, out.Hosts, out.Fixable, out.Fixed)
		}
		if full := string(out.CVE.Full) != "null"; full != (page == 1) {
			t.Errorf("page %d has the full record: %v", page, full)
		}
		for _, a := range out.Affected {
			seen[a.Host+a.Package] = true
		}
	}
	many := vulnPages(t, seedVulnHosts, `INSERT INTO vuln_cves (id, doc) VALUES ('CVE-1', '{}')`,
		`INSERT INTO host_vulnerabilities (host_id, cve_id, package_name, source, status, fixed_version) SELECT 'a', 'CVE-1', 'p' || n, 'package', 'fixable', '2.' || n FROM generate_series(1, 51) n`)
	var out struct {
		Fixed []string `json:"fixed_versions"`
		Cut   bool     `json:"fixed_versions_cut"`
	}
	if getJSON(t, many, "/cves/CVE-1", &out); len(out.Fixed) != 50 || !out.Cut {
		t.Errorf("51 fixed versions: %d, cut %v", len(out.Fixed), out.Cut)
	}
	if len(seen) != 150 {
		t.Errorf("%d different rows, want 150", len(seen))
	}
}

func TestServerNamesOfAFindingComeInPages(t *testing.T) {
	names := func(n int) string {
		return fmt.Sprintf(`(SELECT jsonb_agg('n' || k ORDER BY k) FROM generate_series(1, %d) k)`, n)
	}
	pages := vulnPages(t, seedVulnHosts, `INSERT INTO host_security_findings (host_id, kind, ref, severity, title, data) VALUES
		('a', 'website', 'few', 'high', 't', jsonb_build_object('server', 'nginx', 'server_names', `+names(50)+`)),
		('a', 'website', 'many', 'high', 't', jsonb_build_object('server', 'nginx', 'server_names', `+names(700)+`)),
		('a', 'website', 'cut', 'high', 't', jsonb_build_object('server_names', `+names(60)+`, 'server_names_total', 5000)),
		('a', 'website', 'none', 'high', 't', '{"server_names":null}'), ('a', 'port', 'port', 'low', 't', NULL)`)
	want := map[string]string{"few": "50 of 0", "many": "50 of 700", "cut": "50 of 5000", "none": "0 of 0", "port": "0 of 0"}
	for path, key := range map[string]string{"/findings": "items", "/hosts/a": "findings"} {
		var out map[string]json.RawMessage
		getJSON(t, pages, path, &out)
		var items []struct {
			Ref  string
			Data struct {
				Names []string `json:"server_names"`
				Total int      `json:"server_names_total"`
			}
		}
		if err := json.Unmarshal(out[key], &items); err != nil || len(items) != len(want) {
			t.Fatalf("%s: %d findings, %v", path, len(items), err)
		}
		for _, f := range items {
			if got := fmt.Sprintf("%d of %d", len(f.Data.Names), f.Data.Total); got != want[f.Ref] || len(f.Data.Names) > 0 && f.Data.Names[len(f.Data.Names)-1] != "n50" {
				t.Errorf("%s: %s has %s, want %s", path, f.Ref, got, want[f.Ref])
			}
		}
	}
	for query, want := range map[string]string{"ref=many": "500 n1 of 700", "ref=many&page=2": "200 n501 of 700", "ref=many&page=2&page_size=10": "10 n11 of 700"} {
		var out struct {
			Items []string
			Total int
		}
		getJSON(t, pages, "/findings/server-names?host_id=a&"+query, &out)
		if got := fmt.Sprintf("%d %s of %d", len(out.Items), out.Items[0], out.Total); got != want {
			t.Errorf("%s: %s, want %s", query, got, want)
		}
	}
	rec := httptest.NewRecorder()
	pages.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/findings/server-names?host_id=b&ref=many", nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("names of a finding that is not there: %d", rec.Code)
	}
}

func TestKernelActionsNameThePendingPackages(t *testing.T) {
	pages := vulnPages(t, seedVulnHosts,
		`INSERT INTO host_vulnerabilities (host_id, cve_id, package_name, source, status, candidate_version) VALUES
			('a', 'CVE-1', 'linux', 'kernel', 'fixable', '6.8.0-9.9'), ('b', 'CVE-1', 'linux', 'kernel', 'fixable', '6.8.0-9.9'), ('c', 'CVE-1', 'linux', 'kernel', 'fixable', '6.8.0-7.7')`,
		`INSERT INTO vuln_inventories (host_id, collected_at, inventory) VALUES
			('a', NOW(), '{"pending_fix_cves":[{"package":"linux-image-generic","candidate_version":"6.8.0.9.9"},{"package":"linux-libc-dev","candidate_version":"6.8.0-9.9"},{"package":"curl","candidate_version":"6.8.0-9.9"},{"package":"linux-aws","candidate_version":"6.8.0-7.7"}]}'),
			('b', NOW(), '{"pending_fix_cves":null}'), ('c', NOW(), '{"pending_fix_cves":[{"package":"linux-aws","candidate_version":"6.8.0-7.7"},{"package":"linux-virtual"}]}')`)
	var out struct{ Items []action }
	getJSON(t, pages, "/actions", &out)
	got := map[string][]string{}
	for _, a := range out.Items {
		got[a.ID] = a.Packages
	}
	for id, want := range map[string][]string{"upgrade_kernel:6.8.0-9.9": {"linux-image-generic"}, "upgrade_kernel:6.8.0-7.7": {"linux-aws"}} {
		if !slices.Equal(got[id], want) {
			t.Errorf("%s has %q, want %q (all: %q)", id, got[id], want, got)
		}
	}
}

func TestVulnerabilityPagesWaitForMemory(t *testing.T) {
	pages := vulnPages(t, seedVulnHosts,
		`INSERT INTO vuln_cves (id, doc, full_doc) VALUES ('CVE-1', '{}', jsonb_build_object('details', repeat('x', 1000000)))`,
		`INSERT INTO host_vulnerabilities (host_id, cve_id, package_name, source, status) SELECT 'a', 'CVE-' || n, 'p' || n, 'package', 'fixable' FROM generate_series(1, 20000) n`,
		`INSERT INTO host_security_findings (host_id, kind, ref, severity, title, data) SELECT 'a', 'website', 'r' || n, 'high', 't', jsonb_build_object('server_names', (SELECT jsonb_agg(repeat('n', 500)) FROM generate_series(1, 60)))
			FROM generate_series(1, 200) n`)
	place := handler.PlaceToRead(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil), 0, errors.New("unknown"))
	if place == nil {
		t.Fatal("no place for the first answer")
	}
	t.Cleanup(place.Done)
	for path, want := range map[string]int{"/actions": 503, "/packages": 503, "/hosts/a": 503, "/findings": 503, "/summary": 200, "/cves": 200} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			rec := httptest.NewRecorder()
			pages.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
			if rec.Code != want || (want == 503) != (rec.Header().Get("Retry-After") != "") {
				t.Errorf("%d, want %d; Retry-After %q", rec.Code, want, rec.Header().Get("Retry-After"))
			}
		})
	}
}
