package vuln

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-chi/chi/v5"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/server"
)

type fixRig struct {
	t     *testing.T
	d     *database.DB
	pages http.Handler
}

func newFixRig(t *testing.T) *fixRig {
	t.Helper()
	return newFixPages(t, pgtest.OpenEmpty(t))
}

func newFixPages(t *testing.T, d *database.DB) *fixRig {
	t.Helper()
	a, r := &api{d: server.ModuleDeps{DB: d}}, chi.NewRouter()
	r.Get("/summary", a.summary)
	r.Get("/actions", a.actions)
	r.Get("/cves", a.listCVEs)
	r.Get("/cves/{id}", a.getCVE)
	r.Get("/packages", a.listPackages)
	r.Get("/hosts", a.listHosts)
	r.Get("/hosts/{hostId}", a.getHost)
	r.Get("/api/summary", a.scopedSummary)
	r.Get("/api/cves", a.scopedCVEs)
	return &fixRig{t, d, r}
}

func (r *fixRig) exec(sql string, args ...any) {
	r.t.Helper()
	if _, err := r.d.Exec(r.t.Context(), sql, args...); err != nil {
		r.t.Fatal(err)
	}
}

func (r *fixRig) host(id string, inv *Inventory) {
	r.t.Helper()
	inv.Schema, inv.Firewall = 1, Firewall{Active: true, Backend: "firewalld", DefaultInbound: "deny"}
	raw, err := json.Marshal(inv)
	if err != nil {
		r.t.Fatal(err)
	}
	r.exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, kernel_version, status, api_id, api_key, created_at, updated_at)
		VALUES ($1, $1, 'rocky', '9', $2, 'active', $1, $1, NOW(), NOW())`, id, inv.Kernel.Running)
	if err := r.d.Queries.UpsertVulnInventory(r.t.Context(), db.UpsertVulnInventoryParams{HostID: id, CollectedAt: ts(time.Now()), AgentVersion: inv.AgentVersion, Inventory: raw}); err != nil {
		r.t.Fatal(err)
	}
	r.exec(`INSERT INTO vuln_host_state (host_id, cves, no_fix, matched_at) VALUES ($1, 99, 99, NOW())`, id)
}

// report stores a package report: name, installed and offered version, or "" for no update.
func (r *fixRig) report(host, checked string, packages ...[3]string) {
	r.t.Helper()
	r.exec(`DELETE FROM host_packages WHERE host_id = $1`, host)
	for _, p := range packages {
		r.exec(`INSERT INTO packages (id, name, created_at, updated_at) VALUES ($1, $1, NOW(), NOW()) ON CONFLICT DO NOTHING`, p[0])
		r.exec(`INSERT INTO host_packages (id, host_id, package_id, current_version, available_version, needs_update, last_checked)
			VALUES ($1 || '/' || $2, $1, $2, $3, NULLIF($4, ''), $4 <> '', NOW() + $5::interval)`, host, p[0], p[1], p[2], checked)
	}
}

func (r *fixRig) cve(id, severity string) {
	r.exec(`INSERT INTO vuln_cves (id, severity, doc) VALUES ($1, $2, '{}') ON CONFLICT DO NOTHING`, id, severity)
}

func (r *fixRig) row(host, cve, pkg, source, installed, fixed, kind, status string) {
	r.exec(`INSERT INTO host_vulnerabilities (host_id, cve_id, package_name, source_package, installed_version, fixed_version, source, status) VALUES ($1, $2, $3, $4, $5, NULLIF($6, ''), $7, $8)`,
		host, cve, pkg, source, installed, fixed, kind, status)
}

func (r *fixRig) restate(hosts ...string) {
	r.t.Helper()
	for _, h := range hosts {
		if err := restateHost(r.t.Context(), r.d, h); err != nil {
			r.t.Fatal(err)
		}
	}
}

func (r *fixRig) cves(query string) map[string]string {
	r.t.Helper()
	var out struct {
		Items []struct{ ID, Status string }
		Total int
	}
	getJSON(r.t, r.pages, "/cves?page_size=500&"+query, &out)
	states := map[string]string{}
	for _, c := range out.Items {
		states[c.ID] = c.Status
	}
	if len(states) != out.Total {
		r.t.Fatalf("%d CVEs shown of %d", len(states), out.Total)
	}
	return states
}

func countStatus(states map[string]string) map[string]int {
	n := map[string]int{}
	for _, s := range states {
		n[s]++
	}
	return n
}

// seedRocky stores what an earlier release left behind for Rocky 9 hosts: no_fix in every row, and no candidate.
func seedRocky(t *testing.T) *fixRig {
	r := newFixRig(t)
	pkg := func(name, version, source string) Package {
		return Package{Name: name, Version: version, Source: source, PURL: "pkg:rpm/rocky/" + name + "@" + version}
	}
	const kernel = "5.14.0-687.el9"
	inv := func() *Inventory {
		return &Inventory{AgentVersion: "2.2.1", OS: OSInfo{ID: "rocky", VersionID: "9.8", Family: "rhel"}, Kernel: Kernel{Running: kernel + ".x86_64", Installed: []string{kernel + ".x86_64"}},
			Packages:  []Package{pkg("curl", "7.76.1-40.el9", "curl"), pkg("libcurl", "7.76.1-40.el9", "curl"), pkg("openssh", "9.9p1-7.el9", "openssh"), pkg("kernel-core", kernel, "kernel"), pkg("gawk", "5.1.0-6.el9", "gawk")},
			Unmanaged: []Unmanaged{{Path: "/opt/app", Kind: "go", SHA256: "cc"}}}
	}
	for _, h := range []string{"db", "web"} {
		r.host(h, inv())
		for i, severity := range []string{"critical", "high", "medium", "low"} {
			id := fmt.Sprintf("CVE-2026-10%d", i)
			r.cve(id, severity)
			r.row(h, id, "curl", "curl", "7.76.1-40.el9", "0:7.76.1-40.el9_8.7", "package", "no_fix")
			r.row(h, id, "libcurl", "curl", "7.76.1-40.el9", "0:7.76.1-40.el9_8.7", "package", "no_fix")
			id = fmt.Sprintf("CVE-2026-20%d", i)
			r.cve(id, severity)
			r.row(h, id, "kernel-core", "kernel", kernel, "0:5.14.0-741.37.1.el9_9", "kernel", "no_fix")
			id = fmt.Sprintf("CVE-2026-30%d", i)
			r.cve(id, severity)
			r.row(h, id, "openssh", "openssh", "9.9p1-7.el9", "0:9.9p1-17.el9_9.rocky.0.1", "package", "no_fix")
			id = fmt.Sprintf("CVE-2026-40%d", i)
			r.cve(id, severity)
			r.row(h, id, "stdlib", "/opt/app", "1.24.0", "", "unmanaged", "no_fix")
			id = fmt.Sprintf("CVE-2026-50%d", i)
			r.cve(id, severity)
			r.row(h, id, "gawk", "gawk", "5.1.0-6.el9", "", "package", "unconfirmed")
		}
	}
	r.report("db", "-1 hour", [3]string{"curl", "7.76.1-40.el9", "7.76.1-44.el9_9.1"}, [3]string{"libcurl", "7.76.1-40.el9", "7.76.1-44.el9_9.1"},
		[3]string{"openssh", "9.9p1-7.el9", "9.9p1-12.el9_8"}, [3]string{"kernel-core", kernel, "5.14.0-741.37.1.el9_9"}, [3]string{"gawk", "5.1.0-6.el9", ""})
	r.report("web", "-1 hour", [3]string{"curl", "7.76.1-40.el9", ""}, [3]string{"libcurl", "7.76.1-40.el9", ""}, [3]string{"openssh", "9.9p1-7.el9", ""}, [3]string{"kernel-core", kernel, ""}, [3]string{"gawk", "5.1.0-6.el9", ""})
	return r
}

func TestStoredFixStatesCorrectThemselves(t *testing.T) {
	r := seedRocky(t)
	outdated := func() []string {
		ids, err := outdatedHosts(t.Context(), r.d)
		if err != nil {
			t.Fatal(err)
		}
		return ids
	}
	if got := outdated(); !slices.Equal(got, []string{"db", "web"}) {
		t.Fatalf("outdated hosts %v", got)
	}
	r.restate("db", "web")
	if got := outdated(); len(got) != 0 {
		t.Errorf("still outdated: %v", got)
	}
	for host, want := range map[string]map[string]int{
		"db":  {statusFixable: 8, statusNotOffered: 4, statusNoFix: 4, statusUnconfirmed: 4},
		"web": {statusNotOffered: 12, statusNoFix: 4, statusUnconfirmed: 4},
	} {
		if got := countStatus(r.cves("host_id=" + host)); !maps.Equal(got, want) {
			t.Errorf("%s: %v, want %v", host, got, want)
		}
	}
}

func TestEveryViewCountsTheSameFixStates(t *testing.T) {
	r := seedRocky(t)
	r.host("new", &Inventory{Packages: []Package{{Name: "zlib", Version: "1.2-1", PURL: "pkg:rpm/rocky/zlib@1.2-1"}}})
	r.cve("CVE-2026-600", "high")
	r.row("new", "CVE-2026-600", "zlib", "zlib", "1.2-1", "1.2-2", "package", "no_fix")
	r.restate("db", "web", "new")
	all := r.cves("")
	want := countStatus(all)
	if !maps.Equal(want, map[string]int{statusFixable: 8, statusNotOffered: 4, statusNoFix: 4, statusUnconfirmed: 4, statusUnknown: 1}) {
		t.Fatalf("CVEs %v", want)
	}
	same := func(view string, got map[string]int, want map[string]int) {
		t.Helper()
		for _, s := range []string{statusFixable, statusRebootRequired, statusNotOffered, statusUnknown, statusNoFix, statusUnconfirmed} {
			if got[s] != want[s] {
				t.Errorf("%s has %d %s, the CVE list %d", view, got[s], s, want[s])
			}
		}
	}
	filtered := map[string]int{}
	for s := range want {
		filtered[s] = len(r.cves("status=" + s))
	}
	same("the status filter", filtered, want)
	if got := len(r.cves("fixable=true")); got != want[statusFixable] {
		t.Errorf("fixable=true lists %d CVEs, want %d", got, want[statusFixable])
	}

	var summary struct {
		Totals     map[string]int
		Fixability map[string]int
	}
	getJSON(t, r.pages, "/summary", &summary)
	same("the dashboard", map[string]int{statusFixable: summary.Totals["fixable"], statusRebootRequired: summary.Fixability["reboot"], statusNotOffered: summary.Totals["not_offered"], statusUnknown: summary.Totals["fix_unknown"],
		statusNoFix: summary.Totals["no_fix"], statusUnconfirmed: summary.Totals["unconfirmed"]}, want)
	same("the fixability chart", map[string]int{statusFixable: summary.Fixability["fixable"], statusRebootRequired: summary.Fixability["reboot"], statusNotOffered: summary.Fixability["not_offered"], statusUnknown: summary.Fixability["fix_unknown"],
		statusNoFix: summary.Fixability["no_fix"], statusUnconfirmed: summary.Fixability["unconfirmed"]}, want)
	if open := want[statusFixable] + want[statusNotOffered] + want[statusUnknown] + want[statusNoFix]; summary.Totals["cves"] != open {
		t.Errorf("%d open CVEs, want %d", summary.Totals["cves"], open)
	}

	var api struct {
		Fixable     int
		Reboot      int `json:"reboot_required"`
		NotOffered  int `json:"not_offered"`
		FixUnknown  int `json:"fix_unknown"`
		NoFix       int `json:"no_fix"`
		Unconfirmed int
	}
	getJSON(t, r.pages, "/api/summary", &api)
	same("the API summary", map[string]int{statusFixable: api.Fixable, statusRebootRequired: api.Reboot, statusNotOffered: api.NotOffered, statusUnknown: api.FixUnknown, statusNoFix: api.NoFix, statusUnconfirmed: api.Unconfirmed}, want)
	type apiCVE struct {
		ID        string
		FixState  string `json:"fix_state"`
		Confirmed bool
	}
	var listed struct{ CVEs []apiCVE }
	getJSON(t, r.pages, "/api/cves?limit=500", &listed)
	if len(listed.CVEs) != len(all) {
		t.Errorf("the API lists %d CVEs, want %d", len(listed.CVEs), len(all))
	}
	for _, c := range listed.CVEs {
		if s := all[c.ID]; c.FixState != FixState(s) || c.Confirmed != (s != statusUnconfirmed) {
			t.Errorf("the API says %+v, the page %s", c, s)
		}
	}
	listed.CVEs = nil
	getJSON(t, r.pages, "/api/cves?limit=500&fixable=true", &listed)
	if len(listed.CVEs) != want[statusFixable] {
		t.Errorf("the API lists %d fixable CVEs, want %d", len(listed.CVEs), want[statusFixable])
	}

	type counts struct {
		Name        string
		HostID      string `json:"host_id"`
		CVEs        int
		Fixable     int
		Reboot      int
		NotOffered  int     `json:"not_offered"`
		FixUnknown  int     `json:"fix_unknown"`
		NoFix       int     `json:"no_fix"`
		Unconfirmed int     `json:"unconfirmed"`
		Fix         *string `json:"fix_version"`
		Offered     *string `json:"offered_fix_version"`
	}
	states := func(c counts) map[string]int {
		return map[string]int{statusFixable: c.Fixable, statusRebootRequired: c.Reboot, statusNotOffered: c.NotOffered, statusUnknown: c.FixUnknown, statusNoFix: c.NoFix, statusUnconfirmed: c.Unconfirmed}
	}
	var packages struct{ Items []counts }
	getJSON(t, r.pages, "/packages", &packages)
	sum := map[string]int{}
	for _, p := range packages.Items {
		for s, n := range states(p) {
			sum[s] += n
		}
		if (p.Offered != nil) != (p.Fixable > 0) {
			t.Errorf("package %s has %d fixable CVEs and offers %v", p.Name, p.Fixable, p.Offered)
		}
		if p.CVEs != p.Fixable+p.Reboot+p.NotOffered+p.FixUnknown+p.NoFix {
			t.Errorf("package %s: %+v does not add up", p.Name, p)
		}
	}
	same("the package list", sum, want)

	var hosts struct{ Items []counts }
	getJSON(t, r.pages, "/hosts", &hosts)
	if len(hosts.Items) != 3 {
		t.Fatalf("%d hosts", len(hosts.Items))
	}
	for _, h := range hosts.Items {
		own := countStatus(r.cves("host_id=" + h.HostID))
		same("the host list for "+h.HostID, states(h), own)
		var page struct {
			Host            counts
			Vulnerabilities []struct {
				CVE    string `json:"cve_id"`
				Status string
			}
		}
		getJSON(t, r.pages, "/hosts/"+h.HostID, &page)
		same("the page of "+h.HostID, states(page.Host), own)
		rows := map[string]string{}
		for _, v := range page.Vulnerabilities {
			rows[v.CVE] = v.Status
		}
		same("the rows of "+h.HostID, countStatus(rows), own)
	}

	var actions struct{ Items []action }
	getJSON(t, r.pages, "/actions", &actions)
	hostsOf := map[string]int{}
	byKind := map[string]map[string]bool{}
	for _, a := range actions.Items {
		hostsOf[a.ID] = a.Impact.Hosts
		if byKind[a.Kind] == nil {
			byKind[a.Kind] = map[string]bool{}
		}
		for _, id := range a.CVEs {
			byKind[a.Kind][id] = true
		}
		if a.CanPatch != (a.Kind == "upgrade_package") || a.CanPatch && len(a.Packages) == 0 {
			t.Errorf("action %s: can patch %v with %v", a.ID, a.CanPatch, a.Packages)
		}
	}
	for id, n := range map[string]int{"upgrade_package:curl": 1, "mitigate_not_offered:curl": 1, "mitigate_not_offered:openssh": 2, "mitigate_fix_unknown:zlib": 1} {
		if hostsOf[id] != n {
			t.Errorf("action %s has %d hosts, want %d (all: %v)", id, hostsOf[id], n, hostsOf)
		}
	}
	for id, s := range all {
		if byKind["upgrade_package"][id] != (s == statusFixable) {
			t.Errorf("%s is %s, in an upgrade action: %v", id, s, byKind["upgrade_package"][id])
		}
		if s == statusNotOffered && strings.HasSuffix(id, "0") && !byKind["mitigate_not_offered"][id] {
			t.Errorf("%s is %s, but no action says so", id, s)
		}
	}
	for id := range all {
		var page struct {
			Fixable  int `json:"fixable_hosts"`
			Affected []struct{ Status string }
		}
		getJSON(t, r.pages, "/cves/"+id, &page)
		best := 0
		for _, a := range page.Affected {
			best = max(best, slices.Index(statusByRank, a.Status))
		}
		if statusByRank[best] != all[id] || (page.Fixable > 0) != (all[id] == statusFixable) {
			t.Errorf("the page of %s has %s and %d fixable hosts, the list %s", id, statusByRank[best], page.Fixable, all[id])
		}
	}
}

func TestFixStatesFollowAPatchRun(t *testing.T) {
	r := seedRocky(t)
	r.restate("db")
	r.report("db", "1 minute", [3]string{"curl", "7.76.1-44.el9_9.1", ""}, [3]string{"libcurl", "7.76.1-44.el9_9.1", ""}, [3]string{"openssh", "9.9p1-7.el9", "9.9p1-17.el9_9.rocky.0.1"},
		[3]string{"kernel-core", "5.14.0-741.37.1.el9_9", ""}, [3]string{"gawk", "5.1.0-6.el9", ""})
	r.restate("db")
	if got, want := countStatus(r.cves("host_id=db")), map[string]int{statusRebootRequired: 4, statusFixable: 4, statusNoFix: 4, statusUnconfirmed: 4}; !maps.Equal(got, want) {
		t.Errorf("after the patch run: %v, want %v", got, want)
	}
	r.exec(`UPDATE hosts SET kernel_version = '5.14.0-741.37.1.el9_9.x86_64' WHERE id = 'db'`)
	r.restate("db")
	if got, want := countStatus(r.cves("host_id=db")), map[string]int{statusFixable: 4, statusNoFix: 4, statusUnconfirmed: 4}; !maps.Equal(got, want) {
		t.Errorf("after the reboot: %v, want %v", got, want)
	}
	var cves, findings int
	if err := r.d.RawQueryRow(t.Context(), `SELECT cves, (SELECT COUNT(*) FROM host_security_findings WHERE host_id = 'db' AND kind = 'kernel') FROM vuln_host_state WHERE host_id = 'db'`).Scan(&cves, &findings); err != nil {
		t.Fatal(err)
	}
	if cves != 8 || findings != 0 {
		t.Errorf("%d CVEs and %d kernel findings are left, want 8 and 0", cves, findings)
	}
}

func TestTheSweepQueuesEachOutdatedHostOnce(t *testing.T) {
	r := seedRocky(t)
	opt := asynq.RedisClientOpt{Addr: miniredis.RunT(t).Addr()}
	client, inspector := asynq.NewClient(opt), asynq.NewInspector(opt)
	t.Cleanup(func() { _, _ = client.Close(), inspector.Close() })
	o := queue.MuxOpts{DB: r.d, QueueClient: client, Log: slog.New(slog.DiscardHandler)}
	s := &restateSweeper{o: o}
	for range 3 {
		if err := s.ProcessTask(t.Context(), nil); err != nil {
			t.Fatal(err)
		}
	}
	again, err := queue.NewVulnRestateTask("", "db")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Enqueue(again); !errors.Is(err, asynq.ErrDuplicateTask) {
		t.Errorf("a second task for the same host: %v", err)
	}
	tasks, err := inspector.ListPendingTasks(queue.QueueContextWork)
	if err != nil || len(tasks) != 2 || !s.done[""] {
		t.Fatalf("%d tasks, done %v, %v", len(tasks), s.done, err)
	}
	for _, task := range tasks {
		if err := (&restateWorker{o: o}).ProcessTask(t.Context(), asynq.NewTask(task.Type, task.Payload)); err != nil {
			t.Fatal(err)
		}
	}
	if ids, err := outdatedHosts(t.Context(), r.d); err != nil || len(ids) != 0 {
		t.Errorf("still outdated: %v, %v", ids, err)
	}
}

func TestAScanTakesTheOfferFromThePackageReport(t *testing.T) {
	r := newScanRig(t)
	r.report("h", packages(3, 1, false, "", 0, 0))
	pages := &fixRig{t: t, d: r.d}
	pages.report("h", "-1 hour", [3]string{"libpk-0", "1.0", "2.1"}, [3]string{"libpk-1", "1.0", "1.9"}, [3]string{"libpk-2", "1.0", ""})
	if err := r.m.ProcessTask(t.Context(), r.start("h", "s")); err != nil {
		t.Fatal(err)
	}
	for pkg, want := range map[string]string{"libpk-0": statusFixable, "libpk-1": statusNotOffered, "libpk-2": statusNotOffered} {
		var got string
		if err := r.d.RawQueryRow(t.Context(), `SELECT status FROM host_vulnerabilities WHERE package_name = $1`, pkg).Scan(&got); err != nil || got != want {
			t.Errorf("%s: %s, want %s (%v)", pkg, got, want, err)
		}
	}
}

func TestOnlyACheckedHostGetsATrendRow(t *testing.T) {
	r := seedRocky(t)
	r.exec(`UPDATE vuln_host_state SET matched_at = NULL WHERE host_id = 'web'`)
	r.host("none", &Inventory{})
	r.exec(`DELETE FROM vuln_host_state WHERE host_id = 'none'`)
	r.restate("db", "web", "none")
	rows, err := r.d.Raw(t.Context(), `SELECT host_id FROM vuln_risk_history`)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := pgx.CollectRows(rows, pgx.RowTo[string]); err != nil || !slices.Equal(got, []string{"db"}) {
		t.Errorf("trend rows for %v, %v", got, err)
	}
}
