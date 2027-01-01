package vuln

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hibiken/asynq"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
)

type kernelRig struct {
	*dayRig
	*fixRig
	// lists is what the CVE service answers for a package URL without its qualifiers.
	lists map[string]serviceList
}

type serviceList struct {
	// fixed is the fixed version of each CVE, or "".
	fixed map[string]string
	total int
}

func newKernelRig(t *testing.T) *kernelRig {
	r := &kernelRig{dayRig: newDayRig(t, 1000), lists: map[string]serviceList{}}
	r.fixRig = newFixPages(t, r.dayRig.d)
	r.addHost("h")
	r.answer = func(it matchItem) map[string]any {
		key, _, _ := strings.Cut(it.PURL, "?")
		list := r.lists[key]
		vulns := []any{}
		for _, id := range slices.Backward(slices.Sorted(maps.Keys(list.fixed))) {
			v := map[string]any{"vuln_id": id, "version_check": "in_range", "matched_range": "*", "fixed_versions": []string{}}
			if f := list.fixed[id]; f != "" {
				v["matched_range"], v["fixed_versions"] = "<"+f, []string{f}
			}
			vulns = append(vulns, v)
		}
		return map[string]any{"status": "ok", "vulnerabilities": vulns, "total_vulnerabilities": max(list.total, len(vulns)), "truncated": list.total > len(vulns)}
	}
	return r
}

func (r *kernelRig) know(ids ...string) {
	r.t.Helper()
	r.exec(`INSERT INTO vuln_cves (id, severity, doc) SELECT unnest($1::text[]), 'high', '{"known":true}' ON CONFLICT (id) DO UPDATE SET doc = EXCLUDED.doc, severity = 'high', fetched_at = NOW()`, ids)
}

// scan uploads inv and matches it, as an agent and the worker do. The host has reported the kernel that runs before.
func (r *kernelRig) scan(inv *Inventory) {
	t := r.t
	t.Helper()
	inv.Schema = 1
	raw, err := json.Marshal(inv)
	if err != nil {
		t.Fatal(err)
	}
	r.exec(`UPDATE hosts SET kernel_version = $1 WHERE id = 'h'`, inv.Kernel.Running)
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(string(raw))).WithContext(hostctx.WithDB(t.Context(), r.dayRig.d))
	req.Header.Set("X-API-ID", "h")
	req.Header.Set("X-API-KEY", "key")
	rec := httptest.NewRecorder()
	r.a.ingest(rec, req)
	var out map[string]any
	if json.Unmarshal(rec.Body.Bytes(), &out) != nil || out["scan_id"] == nil {
		t.Fatalf("not admitted: %d %s", rec.Code, rec.Body)
	}
	payload, _ := json.Marshal(matchPayload{HostID: "h", ScanID: out["scan_id"].(string)})
	_ = r.m.ProcessTask(t.Context(), asynq.NewTask(taskMatch, payload))
}

func (r *kernelRig) expect(when string, want map[string]string) {
	r.t.Helper()
	if got := r.cves("host_id=h"); !maps.Equal(got, want) {
		r.t.Errorf("%s: %v, want %v", when, got, want)
	}
}

func (r *kernelRig) expectCounts(when string, want map[string]int) {
	r.t.Helper()
	got := map[string]int{}
	rows, err := r.dayRig.d.Raw(r.t.Context(), `SELECT status, COUNT(DISTINCT cve_id)::int FROM host_vulnerabilities WHERE host_id = 'h' GROUP BY 1`)
	if err != nil {
		r.t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var s string
		var n int
		if err := rows.Scan(&s, &n); err != nil {
			r.t.Fatal(err)
		}
		got[s] = n
	}
	if !maps.Equal(got, want) {
		r.t.Errorf("%s: %v, want %v", when, got, want)
	}
}

// debKernel is a Debian or Ubuntu system with the names and versions of its packages, from the oldest kernel to the newest.
type debKernel struct {
	os           OSInfo
	meta, source string
	images       []kernelVersion
}

type kernelVersion struct{ release, version, meta string }

var ubuntuJammy = debKernel{os: OSInfo{ID: "ubuntu", VersionID: "22.04", Codename: "jammy", Family: "debian"}, meta: "linux-image-virtual", source: "linux-signed",
	images: []kernelVersion{{"5.15.0-198-generic", "5.15.0-198.208", "5.15.0.198.170"}, {"5.15.0-208-generic", "5.15.0-208.218", "5.15.0.208.180"}, {"5.15.0-217-generic", "5.15.0-217.227", "5.15.0.217.182"}}}

var ubuntuFirst = debKernel{os: ubuntuJammy.os, meta: "linux-image-virtual", source: "linux-signed",
	images: []kernelVersion{{"5.15.0-24-generic", "5.15.0-24.24", "5.15.0.24.26"}, {"5.15.0-25-generic", "5.15.0-25.25", "5.15.0.25.27"}, {"5.15.0-27-generic", "5.15.0-27.28", "5.15.0.27.30"}}}

var debianTrixie = debKernel{os: OSInfo{ID: "debian", VersionID: "13", Codename: "trixie", Family: "debian"}, meta: "linux-image-cloud-amd64", source: "linux-signed-amd64",
	images: []kernelVersion{{"6.12.111+deb13-cloud-amd64", "6.12.111-1", "6.12.111-1"}, {"6.12.118+deb13-cloud-amd64", "6.12.118-1", "6.12.118-1"}, {"6.12.124+deb13-cloud-amd64", "6.12.124-1", "6.12.124-1"}}}

var debKernels = map[string]debKernel{"Ubuntu 22.04": ubuntuJammy, "Ubuntu 22.04, first kernels": ubuntuFirst, "Debian 13": debianTrixie}

func (k debKernel) debian() bool { return k.os.ID == "debian" }

func (k debKernel) image(v kernelVersion) Package {
	p := Package{Name: "linux-image-" + v.release, Version: v.version, Source: k.source, SourceVersion: v.version, PURL: "pkg:deb/ubuntu/linux-image-" + v.release + "@" + v.version + "?arch=amd64&distro=jammy"}
	if k.debian() {
		p.SourceVersion = strings.Replace(v.version, "-", "+", 1)
		p.PURL = "pkg:deb/debian/" + k.source + "@" + p.SourceVersion + "?arch=amd64&distro=" + k.os.Codename
	}
	return p
}

// asked is the package URL that the CVE service is asked for v.
func (k debKernel) asked(v kernelVersion) string {
	if k.debian() {
		return "pkg:deb/debian/linux@" + v.version
	}
	return "pkg:deb/ubuntu/linux-image-" + v.release + "@" + v.version
}

// inventory has the kernels installed, the one of running, and the meta package of the newest. An offer is a pending update to that kernel whose
// changelog names cves.
func (k debKernel) inventory(running int, installed []int, offer int, cves ...string) *Inventory {
	inv := &Inventory{OS: k.os, Kernel: Kernel{Running: k.images[running].release}}
	if k.debian() {
		inv.Packages = append(inv.Packages, Package{Name: "bash", Version: "5.2", Source: "bash", SourceVersion: "5.2", PURL: "pkg:deb/debian/bash@5.2?arch=amd64&distro=" + k.os.Codename})
	}
	newest := running
	for _, i := range slices.Backward(installed) {
		inv.Kernel.Installed = append(inv.Kernel.Installed, k.images[i].release)
		inv.Packages = append(inv.Packages, k.image(k.images[i]))
		newest = max(newest, i)
	}
	inv.Kernel.RebootRequired = newest > running
	meta := k.image(k.images[newest])
	meta.Name, meta.Version = k.meta, k.images[newest].meta
	if !k.debian() {
		meta.Source, meta.SourceVersion, meta.PURL = strings.Replace(k.source, "linux-signed", "linux-meta", 1), meta.Version, "pkg:deb/ubuntu/"+k.meta+"@"+meta.Version+"?arch=amd64&distro=jammy"
	}
	inv.Packages = append(inv.Packages, meta, Package{Name: "linux-libc-dev", Version: k.images[newest].version, Source: "linux"})
	if offer >= 0 {
		inv.PendingFixCVEs = []PendingFix{{Package: k.meta, CandidateVersion: k.images[offer].meta}, {Package: "linux-libc-dev", CandidateVersion: k.images[offer].version, CVEs: cves}}
	}
	return inv
}

func (r *kernelRig) reportKernels(k debKernel, checked string, installed ...int) {
	var rows [][3]string
	for _, i := range installed {
		rows = append(rows, [3]string{"linux-image-" + k.images[i].release, k.images[i].version, ""})
	}
	if len(installed) > 0 {
		rows = append(rows, [3]string{k.meta, k.images[slices.Max(installed)].meta, ""})
	}
	r.report("h", checked, append(rows, [3]string{"bash", "5.2", ""})...)
}

func TestKernelCVEsStayUntilTheRestart(t *testing.T) {
	for name, k := range debKernels {
		t.Run(name, func(t *testing.T) {
			r := newKernelRig(t)
			r.know("CVE-2026-0001", "CVE-2026-0002", "CVE-2026-0003", "CVE-2026-0009")
			r.lists[k.asked(k.images[0])] = serviceList{fixed: map[string]string{"CVE-2026-0001": "", "CVE-2026-0009": ""}}
			all := func(one, three string) map[string]string {
				m := map[string]string{"CVE-2026-0001": one, "CVE-2026-0002": one, "CVE-2026-0009": statusUnconfirmed}
				if three != "" {
					m["CVE-2026-0003"] = three
				}
				return m
			}
			old := k.inventory(0, []int{0}, 1, "CVE-2026-0001", "CVE-2026-0002")
			r.scan(old)
			r.expect("first update offered", all(statusFixable, ""))
			r.scan(k.inventory(0, []int{0}, -1))
			r.expect("its changelog not read", all(statusNotOffered, ""))
			r.scan(old)

			r.reportKernels(k, "1 minute", 0, 1)
			r.restate("h")
			r.expect("first one installed, after the report", all(statusRebootRequired, ""))
			for _, checked := range []string{"-1 hour", "1 minute"} {
				r.reportKernels(k, checked, 0, 1)
				r.scan(k.inventory(0, []int{0, 1}, -1))
				r.expect("first one installed, after a scan, report "+checked, all(statusRebootRequired, ""))
			}
			if n := r.count(`SELECT cves_found FROM vuln_scans ORDER BY started_at DESC LIMIT 1`); n != 3 {
				t.Errorf("the scan found %d CVEs, want 3", n)
			}
			r.scan(k.inventory(0, []int{0, 1}, 2, "CVE-2026-0003"))
			r.expect("second update offered", all(statusRebootRequired, statusFixable))

			r.code = http.StatusBadGateway
			r.dayRig.exec(`DELETE FROM vuln_match_cache`)
			r.reportKernels(k, "1 minute", 0, 1, 2)
			r.scan(k.inventory(0, []int{0, 1, 2}, -1))
			r.expect("a failed scan", all(statusRebootRequired, statusFixable))
			r.code = 0
			r.restate("h")
			r.scan(k.inventory(0, []int{0, 1, 2}, -1))
			r.expect("second one installed", all(statusRebootRequired, statusRebootRequired))

			r.reportKernels(k, "1 minute", 0, 1)
			r.restate("h")
			r.expect("second one removed, after the report", all(statusRebootRequired, statusNotOffered))
			r.scan(k.inventory(0, []int{0, 1}, -1))
			r.expect("second one removed", all(statusRebootRequired, statusNotOffered))
			r.reportKernels(k, "-1 hour", 0, 1)
			r.scan(k.inventory(0, []int{0, 1}, 2))
			r.expect("second one removed and offered", all(statusRebootRequired, statusFixable))

			r.reportKernels(k, "1 minute", 0, 1)
			for range 2 {
				r.scan(k.inventory(1, []int{0, 1}, -1))
				r.expect("restarted into the first one", map[string]string{"CVE-2026-0003": statusNotOffered})
			}
			r.reportKernels(k, "1 minute", 0, 1, 2)
			r.scan(k.inventory(1, []int{0, 1, 2}, -1))
			r.expect("second one installed again", map[string]string{"CVE-2026-0003": statusRebootRequired})
			r.dayRig.exec(`UPDATE hosts SET kernel_version = $1, boot_time = NOW() + INTERVAL '30 seconds' WHERE id = 'h'`, k.images[2].release)
			r.restate("h")
			r.expect("restarted into the second one, after the report", map[string]string{})
			r.scan(k.inventory(2, []int{0, 1, 2}, -1))
			r.expect("restarted into the second one", map[string]string{})
		})
	}
}

func TestWhatTheKernelPackagesSayClosesNothing(t *testing.T) {
	for name, k := range debKernels {
		start := func(t *testing.T) *kernelRig {
			r := newKernelRig(t)
			r.know("CVE-2026-0001")
			r.scan(k.inventory(0, []int{0}, 2, "CVE-2026-0001"))
			r.expect("offered", map[string]string{"CVE-2026-0001": statusFixable})
			return r
		}
		t.Run(name+", package of the running kernel removed", func(t *testing.T) {
			r := start(t)
			for range 2 {
				r.reportKernels(k, "1 minute", 2)
				r.restate("h")
				r.expect("after the report", map[string]string{"CVE-2026-0001": statusRebootRequired})
				r.scan(k.inventory(0, []int{2}, -1))
				r.expect("after the scan", map[string]string{"CVE-2026-0001": statusRebootRequired})
			}
		})
		t.Run(name+", meta package held, then released and installed", func(t *testing.T) {
			r := start(t)
			held := k.inventory(0, []int{0}, 2, "CVE-2026-0001")
			for i := range held.Packages {
				held.Packages[i].Held = held.Packages[i].Name == k.meta
			}
			r.reportKernels(k, "-1 hour", 0)
			r.scan(held)
			r.expect("held", map[string]string{"CVE-2026-0001": statusNotOffered})
			r.scan(k.inventory(0, []int{0, 2}, -1))
			r.expect("installed", map[string]string{"CVE-2026-0001": statusRebootRequired})
		})
		t.Run(name+", meta package removed", func(t *testing.T) {
			r := start(t)
			r.report("h", "1 minute", [3]string{"linux-image-" + k.images[0].release, k.images[0].version, ""})
			r.restate("h")
			bare := k.inventory(0, []int{0}, -1)
			bare.Packages = slices.DeleteFunc(bare.Packages, func(p Package) bool { return p.Name == k.meta })
			r.scan(bare)
			r.expect("removed", map[string]string{"CVE-2026-0001": statusNotOffered})
		})
		t.Run(name+", a kernel of one's own", func(t *testing.T) {
			r := start(t)
			own := k.inventory(0, []int{0, 2}, -1)
			own.Kernel.Running = "6.9.3-own"
			r.reportKernels(k, "-1 hour", 0, 2)
			for range 2 {
				r.scan(own)
				r.expect("own kernel", map[string]string{"CVE-2026-0001": statusUnknown})
			}
			r.scan(k.inventory(0, []int{0, 2}, -1))
			r.expect("back", map[string]string{"CVE-2026-0001": statusRebootRequired})
			r.scan(k.inventory(2, []int{0, 2}, -1))
			r.expect("restarted", map[string]string{})
		})
		t.Run(name+", without system data", func(t *testing.T) {
			r := start(t)
			blind := k.inventory(0, []int{0, 2}, -1)
			blind.OS = OSInfo{}
			for i := range blind.Packages {
				blind.Packages[i].PURL, _, _ = strings.Cut(blind.Packages[i].PURL, "?")
			}
			r.scan(blind)
			r.expect("no os-release", map[string]string{"CVE-2026-0001": statusRebootRequired})
			r.scan(k.inventory(0, []int{0, 2}, -1))
			r.expect("with it again", map[string]string{"CVE-2026-0001": statusRebootRequired})
		})
		t.Run(name+", release upgrade", func(t *testing.T) {
			r := start(t)
			upgraded := func(running int) *Inventory {
				inv := k.inventory(running, []int{0, 2}, -1)
				inv.OS.Codename, inv.OS.VersionID = "next", "99"
				for i := range inv.Packages {
					path, _, _ := strings.Cut(inv.Packages[i].PURL, "?")
					inv.Packages[i].PURL = path + "?arch=amd64&distro=99.10"
				}
				return inv
			}
			r.scan(upgraded(0))
			r.expect("not restarted", map[string]string{"CVE-2026-0001": statusRebootRequired})
			r.scan(k.inventory(0, []int{0, 2}, -1))
			r.dayRig.exec(`DELETE FROM vuln_match_cache`)
			r.code = http.StatusBadGateway
			r.scan(upgraded(0))
			r.expect("not restarted, failed scan", map[string]string{"CVE-2026-0001": statusRebootRequired})
			if host := r.page("h")["host"].(map[string]any); host["cves"] != 1.0 {
				t.Errorf("the host counts %v CVEs and lists 1", host["cves"])
			}
			r.code = 0
			r.scan(upgraded(2))
			r.expect("restarted", map[string]string{})
		})
	}
}

func TestAKernelUpdatedInPlaceNeedsARestart(t *testing.T) {
	bookworm := debKernel{os: OSInfo{ID: "debian", VersionID: "12", Codename: "bookworm", Family: "debian"}, meta: "linux-image-amd64", source: "linux-signed-amd64",
		images: []kernelVersion{{"6.1.0-22-amd64", "6.1.98-1", "6.1.98-1"}, {"6.1.0-22-amd64", "6.1.99-1", "6.1.99-1"}}}
	for name, exact := range map[string]bool{"agent names the running version": true, "older agent": false} {
		t.Run(name, func(t *testing.T) {
			r := newKernelRig(t)
			r.know("CVE-2026-0001")
			inventory := func(installed, running int) *Inventory {
				inv := bookworm.inventory(0, []int{installed}, -1)
				if exact {
					inv.Kernel.RunningVersion = bookworm.images[running].version
				}
				return inv
			}
			r.lists[bookworm.asked(bookworm.images[0])] = serviceList{fixed: map[string]string{"CVE-2026-0001": "6.1.99-1"}}
			r.reportKernels(bookworm, "-1 hour", 0)
			r.scan(inventory(0, 0))
			r.expect("before", map[string]string{"CVE-2026-0001": statusNotOffered})
			r.report("h", "1 minute", [3]string{"linux-image-6.1.0-22-amd64", "6.1.99-1", ""})
			r.restate("h")
			r.expect("updated, after the report", map[string]string{"CVE-2026-0001": statusRebootRequired})
			for range 2 {
				r.scan(inventory(1, 0))
				r.expect("updated, after a scan", map[string]string{"CVE-2026-0001": statusRebootRequired})
			}
			r.dayRig.exec(`UPDATE hosts SET boot_time = NOW() + INTERVAL '1 second'`)
			r.scan(inventory(1, 1))
			r.expect("restarted", map[string]string{})
		})
	}
}

func TestOnlyTheRunningLineCounts(t *testing.T) {
	hwe := debKernel{os: ubuntuJammy.os, meta: "linux-image-generic-hwe-22.04", source: "linux-signed-hwe-6.8",
		images: []kernelVersion{{"6.8.0-151-generic", "6.8.0-151.151~22.04.1", "6.8.0-151.151~22.04.1"}, {"6.8.0-163-generic", "6.8.0-163.163~22.04.1", "6.8.0-163.163~22.04.1"}}}
	aws := debKernel{os: ubuntuJammy.os, meta: "linux-image-aws", source: "linux-signed-aws",
		images: []kernelVersion{{"5.15.0-1060-aws", "5.15.0-1060.66", "5.15.0.1060.60"}, {"5.15.0-1099-aws", "5.15.0-1099.106", "5.15.0.1099.99"}}}
	backports := debKernel{os: debianTrixie.os, meta: "linux-image-amd64", source: "linux-signed-amd64",
		images: []kernelVersion{{"6.18.9+deb13-amd64", "6.18.9-1~bpo13+1", "6.18.9-1~bpo13+1"}, {"6.18.20+deb13-amd64", "6.18.20-1~bpo13+1", "6.18.20-1~bpo13+1"}}}
	stable := debKernel{os: debianTrixie.os, meta: "linux-image-amd64", source: "linux-signed-amd64",
		images: []kernelVersion{{"6.12.111+deb13-amd64", "6.12.111-1", "6.12.111-1"}, {"6.12.124+deb13-amd64", "6.12.124-1", "6.12.124-1"}}}
	with := func(running *Inventory, others ...*Inventory) *Inventory {
		for _, o := range others {
			running.Packages = append(running.Packages, slices.DeleteFunc(o.Packages, func(p Package) bool { return !strings.HasPrefix(p.Name, "linux-image-") })...)
			running.Kernel.Installed = append(running.Kernel.Installed, o.Kernel.Installed...)
		}
		return running
	}
	for name, c := range map[string]struct{ from, to debKernel }{
		"HWE to GA": {hwe, ubuntuJammy}, "aws to generic": {aws, ubuntuJammy}, "backports to stable": {backports, stable},
	} {
		t.Run(name, func(t *testing.T) {
			r := newKernelRig(t)
			r.lists[c.from.asked(c.from.images[0])] = serviceList{fixed: map[string]string{"CVE-2026-0001": c.from.images[1].version, "CVE-2026-0002": c.from.images[1].version}}
			r.scan(c.from.inventory(0, []int{0}, 1))
			r.expect("unpatched", map[string]string{"CVE-2026-0001": statusFixable, "CVE-2026-0002": statusFixable})
			patched := len(c.to.images) - 1
			after := func() *Inventory {
				return with(c.to.inventory(patched, []int{patched}, -1), c.from.inventory(0, []int{0, 1}, -1))
			}
			r.code = http.StatusBadGateway
			r.dayRig.exec(`DELETE FROM vuln_match_cache`)
			r.scan(after())
			if got := len(r.cves("host_id=h")); got != 2 {
				t.Errorf("%d CVEs are left without a good scan of the new kernel, want 2", got)
			}
			r.code = 0
			r.scan(after())
			r.expect("another kernel, patched", map[string]string{})
		})
	}
	t.Run("cloud-amd64 to amd64 of the same version", func(t *testing.T) {
		r := newKernelRig(t)
		r.know("CVE-2026-0001")
		r.scan(debianTrixie.inventory(0, []int{0}, 2, "CVE-2026-0001"))
		r.expect("offered", map[string]string{"CVE-2026-0001": statusFixable})
		for range 2 {
			r.scan(with(stable.inventory(0, []int{0}, -1), debianTrixie.inventory(0, []int{0}, -1)))
			r.expect("same version", map[string]string{"CVE-2026-0001": statusNotOffered})
		}
		r.scan(with(stable.inventory(0, []int{0}, -1), debianTrixie.inventory(0, []int{0, 2}, -1)))
		r.expect("fixed one installed", map[string]string{"CVE-2026-0001": statusRebootRequired})
		r.scan(stable.inventory(1, []int{0, 1}, -1))
		r.expect("restarted", map[string]string{})
	})
	t.Run("GA without a fix beside HWE", func(t *testing.T) {
		r := newKernelRig(t)
		r.lists[ubuntuJammy.asked(ubuntuJammy.images[2])] = serviceList{fixed: map[string]string{"CVE-2026-0001": "5.15.0-220.230"}}
		r.scan(with(ubuntuJammy.inventory(2, []int{2}, -1), hwe.inventory(1, []int{1}, -1)))
		r.expect("both kept", map[string]string{"CVE-2026-0001": statusNotOffered})
		bare := with(ubuntuJammy.inventory(2, []int{2}, -1), hwe.inventory(1, []int{1}, -1))
		bare.Packages = slices.DeleteFunc(bare.Packages, func(p Package) bool { return p.Name == ubuntuJammy.meta })
		r.scan(bare)
		r.expect("only HWE is updated", map[string]string{"CVE-2026-0001": statusRebootRequired})
	})
	t.Run("the meta package moves to a newer series", func(t *testing.T) {
		old := debKernel{os: ubuntuJammy.os, meta: hwe.meta, source: "linux-signed-hwe-6.5", images: []kernelVersion{{"6.5.0-27-generic", "6.5.0-27.28~22.04.1", "6.5.0.27.28~22.04.1"}}}
		r := newKernelRig(t)
		r.lists[old.asked(old.images[0])] = serviceList{fixed: map[string]string{"CVE-2026-0001": "6.5.0-35.35~22.04.1"}}
		inv := old.inventory(0, []int{0}, -1)
		for i := range inv.Packages {
			if inv.Packages[i].Name == old.meta {
				inv.Packages[i].Source = "linux-meta-hwe-6.5"
			}
		}
		inv.PendingFixCVEs = []PendingFix{{Package: old.meta, CandidateVersion: "6.8.0-163.163~22.04.1"}}
		r.scan(inv)
		r.expect("offered", map[string]string{"CVE-2026-0001": statusFixable})
		r.report("h", "1 minute", [3]string{"linux-image-6.5.0-27-generic", old.images[0].version, ""}, [3]string{"linux-image-6.8.0-163-generic", "6.8.0-163.163~22.04.1", ""}, [3]string{old.meta, "6.8.0-163.163~22.04.1", ""})
		r.restate("h")
		r.expect("installed", map[string]string{"CVE-2026-0001": statusRebootRequired})
		after := with(old.inventory(0, []int{0}, -1), hwe.inventory(1, []int{1}, -1))
		after.Packages = slices.DeleteFunc(after.Packages, func(p Package) bool { return p.Name == hwe.meta && p.Version != hwe.images[1].meta })
		r.scan(after)
		r.expect("installed, after a scan", map[string]string{"CVE-2026-0001": statusRebootRequired})
	})
	t.Run("a newer series beside a patched kernel", func(t *testing.T) {
		r := newKernelRig(t)
		r.know("CVE-2026-0001")
		inv := with(ubuntuJammy.inventory(2, []int{2}, -1), hwe.inventory(0, []int{0}, -1))
		inv.Packages = append(inv.Packages, Package{Name: "linux-modules-6.8.0-151-generic", Version: "6.8.0-151.151~22.04.1", Source: "linux-hwe-6.8"})
		inv.PendingFixCVEs = []PendingFix{{Package: hwe.meta, CandidateVersion: hwe.images[1].meta},
			{Package: "linux-modules-6.8.0-151-generic", CandidateVersion: hwe.images[1].version, CVEs: []string{"CVE-2026-0001"}}}
		r.scan(inv)
		r.expect("patched", map[string]string{})
	})
	t.Run("an upload of the same ABI", func(t *testing.T) {
		r := newKernelRig(t)
		k := ubuntuJammy
		k.images = []kernelVersion{{"5.15.0-217-generic", "5.15.0-217.227", "5.15.0.217.182"}}
		r.lists[k.asked(k.images[0])] = serviceList{fixed: map[string]string{"CVE-2026-0001": "5.15.0-217.230"}}
		inv := k.inventory(0, []int{0}, -1)
		r.scan(inv)
		r.expect("not offered", map[string]string{"CVE-2026-0001": statusNotOffered})
		inv.PendingFixCVEs = []PendingFix{{Package: k.meta, CandidateVersion: "5.15.0.217.183"}}
		r.scan(inv)
		r.expect("offered", map[string]string{"CVE-2026-0001": statusFixable})
	})
}

// The agent has the same cases in TestKernelLine.
func TestLineOf(t *testing.T) {
	for _, c := range [][4]string{
		{"linux-signed", "5.15.0-217.227", "linux", ":5.15"},
		{"linux", "5.15.0-217.227", "linux", ":5.15"},
		{"linux-meta", "5.15.0.217.182", "linux", ":5.15"},
		{"linux-signed-hwe-6.8", "6.8.0-163.163~22.04.1", "linux-hwe-6.8", ":6.8"},
		{"linux-meta-aws-6.8", "6.8.0-1040.42~22.04.1", "linux-aws-6.8", ":6.8"},
		{"linux-restricted-signatures-aws", "6.8.0-1040.42", "linux-aws", ":6.8"},
		{"linux-signed-amd64", "6.12.111-1", "linux", ":6.12"},
		{"linux-signed-6.1-arm64", "6.1.140-1~deb11u1", "linux-6.1", ":6.1"},
		{"linux", "1:6.12.47-1+rpt1", "linux", "1:6.12"},
		{"linux", "0:6.12.47-1", "linux", ":6.12"},
	} {
		l := lineOf(c[0], c[1])
		if l.source != c[2] || l.epoch+":"+l.series != c[3] {
			t.Errorf("%s %s: %+v", c[0], c[1], l)
		}
	}
}

// The file has, for each release and series, every kernel meta package of the archives of Ubuntu 22.04 and 24.04 and Debian 11 to 13 on
// 1 January 2027, with the image that it installs.
func TestEveryMetaPackageOffersItsLine(t *testing.T) {
	raw, err := os.ReadFile("testdata/kernel-metas.tsv")
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for line := range strings.Lines(string(raw)) {
		f := strings.Split(strings.TrimSpace(line), "\t")
		if len(f) != 7 {
			t.Fatalf("%q", line)
		}
		system, meta, metaSource, metaVersion, image, source, version := f[0], f[1], f[2], f[3], f[4], f[5], f[6]
		n++
		release, ok := kernelImage(image)
		if !ok || !debKernelMeta(meta) || debKernelMeta(image) {
			t.Errorf("%s: %s is no image or %s no meta package", system, image, meta)
			continue
		}
		purl := "pkg:deb/" + strings.Split(system, "-")[0] + "/"
		older := series(version) + ".0-1"
		runs := series(version) + ".0-1-old"
		inv := &Inventory{Kernel: Kernel{Running: runs, Installed: []string{runs}}, Packages: []Package{
			{Name: "linux-image-" + runs, Version: older, Source: source, SourceVersion: older, PURL: purl + "old@" + older},
			{Name: meta, Version: older, Source: metaSource, SourceVersion: older, PURL: purl + "meta@" + older}},
			PendingFixCVEs: []PendingFix{{Package: meta, CandidateVersion: metaVersion}}}
		row := vulnRow{CVE: "CVE-2026-0001", Package: "linux-image-" + runs, SourcePkg: source, Installed: older, Fixed: version, Source: "kernel", Status: statusNotOffered}
		report := func(name, v string) *packageReport {
			return &packageReport{newer: true, running: runs, packages: map[string]reportedPackage{"linux-image-" + runs: {current: older}, name: {current: v}}}
		}
		if got := newOffers(inv, report(meta, older), priorKernel{}).restate([]vulnRow{row}); len(got) != 1 || got[0].Status != statusFixable {
			t.Errorf("%s: %s offers %s %s: %+v", system, meta, image, version, got)
		}
		if got := newOffers(inv, report(image, version), priorKernel{}).restate([]vulnRow{row}); len(got) != 1 || got[0].Status != statusRebootRequired {
			t.Errorf("%s: %s is installed: %+v", system, image, got)
		}
		inv.Kernel.Running = release
		inv.Packages = append(inv.Packages, Package{Name: image, Version: version, Source: source, SourceVersion: version, PURL: purl + "new@" + version})
		if got := newOffers(inv, &packageReport{}, priorKernel{}).restate([]vulnRow{row}); len(got) != 0 {
			t.Errorf("%s: %s runs: %+v", system, image, got)
		}
	}
	if n < 200 {
		t.Errorf("only %d meta packages", n)
	}
}

// What a host runs, has installed and is offered, each as "release or meta package | source | version", and the state of an earlier CVE.
func TestKernelStates(t *testing.T) {
	const (
		ga198, ga217   = "5.15.0-198-generic|linux-signed|5.15.0-198.208", "5.15.0-217-generic|linux-signed|5.15.0-217.227"
		ga217unsigned  = "unsigned-5.15.0-217-generic|linux|5.15.0-217.227"
		gaMeta         = "linux-image-generic|linux-meta|5.15.0.198.170"
		gaMetaNew      = "linux-image-generic|linux-meta|5.15.0.217.182"
		hwe151, hwe163 = "6.8.0-151-generic|linux-signed-hwe-6.8|6.8.0-151.151~22.04.1", "6.8.0-163-generic|linux-signed-hwe-6.8|6.8.0-163.163~22.04.1"
		hweMeta        = "linux-image-generic-hwe-22.04|linux-meta-hwe-6.8|6.8.0-163.163~22.04.1"
		hweFirst       = "linux-image-generic-hwe-22.04|linux-meta|5.15.0.217.182"
		oem            = "6.5.0-1020-oem|linux-signed-oem-6.5|6.5.0-1020.21"
		oemMeta        = "linux-image-oem-22.04|linux-meta-oem-6.5|6.5.0.1020.22"
		oemMetaNew     = "linux-image-oem-22.04|linux-meta-hwe-6.8|6.8.0-163.163~22.04.1"
		aws60, aws68   = "5.15.0-1060-aws|linux-signed-aws|5.15.0-1060.66", "6.8.0-1040-aws|linux-signed-aws-6.8|6.8.0-1040.42~22.04.1"
		awsMeta        = "linux-image-aws|linux-meta-aws|5.15.0.1060.60"
		awsMetaNew     = "linux-image-aws|linux-meta-aws-6.8|6.8.0-1040.42~22.04.1"
		azure          = "6.8.0-1040-azure|linux-signed-azure-6.8|6.8.0-1040.46~22.04.1"
		azureFDE       = "6.8.0-1050-azure-fde|linux-signed-azure-fde-6.8|6.8.0-1050.56~22.04.1"
		azureFDEMeta   = "linux-image-azure-fde|linux-meta-azure-fde-6.8|6.8.0-1050.56~22.04.1"
		cloud111       = "6.12.111+deb13-cloud-amd64|linux-signed-amd64|6.12.111-1"
		amd111, amd124 = "6.12.111+deb13-amd64|linux-signed-amd64|6.12.111-1", "6.12.124+deb13-amd64|linux-signed-amd64|6.12.124-1"
		debMeta        = "linux-image-amd64|linux-signed-amd64|6.12.111-1"
		bpo            = "6.18.20+deb13-amd64|linux-signed-amd64|6.18.20-1~bpo13+1"
		bpoMeta        = "linux-image-amd64|linux-signed-amd64|6.18.20-1~bpo13+1"
		rpi47, rpi60   = "6.12.47+rpt-rpi-v8|linux|1:6.12.47-1+rpt1", "6.12.60+rpt-rpi-v8|linux|1:6.12.60-1+rpt1"
		rpiMeta        = "linux-image-rpi-v8|linux|1:6.12.47-1+rpt1"
		gone           = ""
	)
	for _, c := range []struct {
		name    string
		running string
		// purged is whether the package of the running kernel is gone, stored the running kernel of the earlier CVE when it is another one.
		purged    bool
		stored    string
		installed []string
		// offered is the version on offer for the first meta package in installed.
		offered, fixed string
		// judged is whether the service answered for the running kernel.
		judged bool
		want   string
	}{
		{"GA, nothing newer", ga198, false, "", []string{gaMeta}, "", "5.15.0-217.227", true, statusNotOffered},
		{"GA, offered", ga198, false, "", []string{gaMeta}, "5.15.0.217.182", "5.15.0-217.227", true, statusFixable},
		{"GA, installed", ga198, false, "", []string{gaMetaNew, ga217}, "", "5.15.0-217.227", true, statusRebootRequired},
		{"GA, installed as an unsigned image", ga198, false, "", []string{gaMetaNew, ga217unsigned}, "", "5.15.0-217.227", true, statusRebootRequired},
		{"GA, running", ga217, false, ga198, []string{gaMetaNew, ga198}, "", "5.15.0-217.227", true, gone},
		{"GA, running under its unsigned name", ga217unsigned, false, ga198, []string{gaMetaNew}, "", "5.15.0-217.227", true, gone},
		{"GA, package purged, installed", ga198, true, "", []string{gaMetaNew, ga217}, "", "5.15.0-217.227", true, statusRebootRequired},
		{"GA without a fix beside HWE", ga217, false, "", []string{gaMetaNew, hweMeta, hwe163}, "", "5.15.0-220.230", true, statusNotOffered},
		{"GA without its meta package beside HWE", ga217, false, "", []string{hweMeta, hwe163}, "", "5.15.0-220.230", true, statusRebootRequired},
		{"GA without a meta package, a newer image beside it", ga217, false, "", []string{hwe163}, "", "5.15.0-220.230", true, statusUnknown},
		{"HWE while it is the GA kernel, a newer series offered", ga217, false, "", []string{hweFirst}, "6.8.0-163.163~22.04.1", "5.15.0-220.230", true, statusFixable},
		{"OEM, offered as HWE", oem, false, "", []string{oemMeta}, "6.8.0-163.163~22.04.1", "6.5.0-1030.31", true, statusFixable},
		{"OEM, installed as HWE", oem, false, "", []string{oemMetaNew, hwe163}, "", "6.5.0-1030.31", true, statusRebootRequired},
		{"OEM, runs as HWE", hwe163, false, oem, []string{oemMetaNew}, "", "6.5.0-1030.31", true, gone},
		{"HWE to GA", ga217, false, hwe151, []string{gaMetaNew, hweMeta, hwe163}, "", "6.8.0-163.163~22.04.1", true, gone},
		{"HWE to GA, kernel not answered", ga217, false, hwe151, []string{gaMetaNew, hweMeta, hwe163}, "", "6.8.0-163.163~22.04.1", false, statusUnknown},
		{"HWE to GA, package purged", ga217, true, hwe151, []string{gaMetaNew, hweMeta, hwe163}, "", "6.8.0-163.163~22.04.1", true, statusUnknown},
		{"HWE to a kernel of one's own", "6.9.3-own||", true, hwe151, []string{hweMeta, hwe163}, "", "6.8.0-163.163~22.04.1", true, statusUnknown},
		{"aws to generic", ga217, false, aws60, []string{gaMetaNew, awsMeta}, "", "5.15.0-1099.106", true, gone},
		{"aws, the meta package offers a newer series", aws60, false, "", []string{awsMeta}, "6.8.0-1040.42~22.04.1", "5.15.0-1099.106", true, statusFixable},
		{"aws, a newer series installed", aws60, false, "", []string{awsMetaNew, aws68}, "", "5.15.0-1099.106", true, statusRebootRequired},
		{"aws, a newer series runs", aws68, false, aws60, []string{awsMetaNew}, "", "5.15.0-1099.106", true, gone},
		{"aws, a newer series runs, not answered", aws68, false, aws60, []string{awsMetaNew}, "", "5.15.0-1099.106", false, statusUnknown},
		{"azure beside a newer azure-fde of the same series", azure, false, "", []string{azureFDEMeta, azureFDE}, "", "6.8.0-1050.56~22.04.1", true, statusNotOffered},
		{"azure to azure-fde, the same series", azureFDE, false, azure, []string{azureFDEMeta}, "", "6.8.0-1050.56~22.04.1", true, gone},
		{"Debian, cloud-amd64 to amd64, same version", amd111, false, cloud111, []string{debMeta}, "", "6.12.124-1", true, statusNotOffered},
		{"Debian, cloud-amd64 to amd64, fixed", amd124, false, cloud111, []string{debMeta}, "", "6.12.124-1", true, gone},
		{"Debian, backports offered", amd111, false, "", []string{debMeta}, "6.18.20-1~bpo13+1", "6.12.124-1", true, statusFixable},
		{"Debian, backports installed", amd111, false, "", []string{bpoMeta, bpo}, "", "6.12.124-1", true, statusRebootRequired},
		{"Debian, backports to stable", amd124, false, bpo, []string{debMeta}, "", "6.18.30-1~bpo13+1", true, gone},
		{"Raspberry Pi, a fix of Debian", rpi47, false, "", []string{rpiMeta}, "", "6.12.48-1", true, statusUnknown},
		{"Raspberry Pi, its own fix offered", rpi47, false, "", []string{rpiMeta}, "1:6.12.60-1+rpt1", "1:6.12.60-1+rpt1", true, statusFixable},
		{"Raspberry Pi, its own fix running", rpi60, false, rpi47, []string{rpiMeta}, "", "1:6.12.60-1+rpt1", true, gone},
		{"Debian beside a Raspberry Pi kernel", amd111, false, "", []string{debMeta, rpi60}, "", "6.12.124-1", true, statusNotOffered},
	} {
		t.Run(c.name, func(t *testing.T) {
			pkg := func(s string) Package {
				f := strings.Split(s, "|")
				name := f[0]
				if !strings.HasPrefix(name, "linux-") {
					name = "linux-image-" + name
				}
				return Package{Name: name, Version: f[2], Source: f[1], SourceVersion: f[2], PURL: "pkg:deb/x/" + name + "@" + f[2]}
			}
			running := pkg(c.running)
			release, _ := kernelImage(running.Name)
			inv := &Inventory{Kernel: Kernel{Running: release}}
			if running.Version != "" {
				inv.Kernel.RunningVersion = running.Version
			}
			if !c.purged {
				inv.Packages = append(inv.Packages, running)
			}
			for _, s := range c.installed {
				inv.Packages = append(inv.Packages, pkg(s))
			}
			if c.offered != "" {
				inv.PendingFixCVEs = []PendingFix{{Package: pkg(c.installed[0]).Name, CandidateVersion: c.offered}}
			}
			stored := running
			if c.stored != "" {
				stored = pkg(c.stored)
			}
			storedRelease, _ := kernelImage(stored.Name)
			row := vulnRow{CVE: "CVE-2026-0001", Package: stored.Name, SourcePkg: stored.Source, Installed: stored.Version, Fixed: c.fixed, Source: "kernel", Status: statusNotOffered}
			o := newOffers(inv, &packageReport{packages: map[string]reportedPackage{}}, priorKernel{release: storedRelease, version: stored.Version, source: stored.Source})
			for round := range 2 {
				rows := o.kernelRows([]vulnRow{row}, nil, c.judged)
				got := gone
				if len(rows) > 0 {
					got = rows[0].Status
				}
				if got != c.want {
					t.Errorf("round %d: %q, want %q", round, got, c.want)
				}
				if len(rows) == 0 {
					break
				}
				row = rows[0]
			}
		})
	}
}

func TestTheOldLineEndsOnlyWhenTheNewKernelWasAnswered(t *testing.T) {
	r := newKernelRig(t)
	r.know("CVE-2026-0001")
	old := debKernel{os: ubuntuJammy.os, meta: "linux-image-aws", source: "linux-signed-aws", images: []kernelVersion{{"5.15.0-1060-aws", "5.15.0-1060.66", "5.15.0.1060.60"}, {"5.15.0-1099-aws", "5.15.0-1099.106", "5.15.0.1099.99"}}}
	r.lists[old.asked(old.images[0])] = serviceList{fixed: map[string]string{"CVE-2026-0001": "5.15.0-1099.106"}}
	r.scan(old.inventory(0, []int{0}, 1))
	r.expect("before", map[string]string{"CVE-2026-0001": statusFixable})
	inv := ubuntuJammy.inventory(2, []int{2}, -1)
	for i := range 4 {
		inv.Packages = append(inv.Packages, Package{Name: fmt.Sprint("p", i), Version: "1", PURL: fmt.Sprintf("pkg:deb/ubuntu/p%d@1?distro=jammy", i)})
	}
	answer := r.answer
	r.answer = func(it matchItem) map[string]any {
		if strings.Contains(it.PURL, "/linux") {
			return nil
		}
		return answer(it)
	}
	r.scan(inv)
	r.expect("the kernel not answered", map[string]string{"CVE-2026-0001": statusUnknown})
	r.answer = func(it matchItem) map[string]any {
		got := answer(it)
		if strings.Contains(it.PURL, "/linux") {
			got["coverage_gap"] = []string{"ubuntu"}
		}
		return got
	}
	r.scan(inv)
	r.expect("the kernel answered without a data source", map[string]string{"CVE-2026-0001": statusUnknown})
	r.answer = answer
	r.dayRig.exec(`DELETE FROM vuln_match_cache`)
	now := ubuntuJammy.asked(ubuntuJammy.images[2])
	r.lists[now] = serviceList{fixed: map[string]string{"CVE-2026-0009": ""}, total: 900}
	r.know("CVE-2026-0009")
	r.scan(inv)
	r.expect("the kernel answered with a cut list", map[string]string{"CVE-2026-0009": statusUnconfirmed})
}

var oddVersions = []string{"", " ", "-", ".", ":", "~", "+", "0", "1:", ":1", "1:5.15.0.217.182", "5.15.0.rc1.2", "5.15.0.217", "5.15", "5", "5.15.0-", "5.15.0-.1", "-1", "5.15.0-217.", "5.15.0-217-217.227",
	"....", "5....", "5.15.0..182", "999999999999999999999999.1.1.1.1", "5.15.0.217.182~22.04.1", "5.15.0-217.227~22.04.1", "6.1.140+1", "6.1.140+1~bpo12+1", "+1", "é.ü.ß.1.1", "5.15.0.217.182-1", "1:1:1.1.1.1.1",
	"5.15.0-217.227\x00", strings.Repeat("9.", 300), strings.Repeat("1", 600), "linux", "v5.15.0.1.1"}

func checkKernelParsers(a, b string) {
	for _, f := range []func(string) string{series, unsignedKernel, metaABI, metaKernelVersion, kernelABIOf} {
		_ = f(a)
	}
	_, _ = kernelImage(a)
	_, _ = kernelImage("linux-image-" + a)
	_ = debKernelMeta("linux-image-" + a)
	_, _ = kernelPURL(a)
	_, _ = kernelPURL("pkg:deb/debian/linux-signed-amd64@" + a)
	_ = imagePackages(a)
	_ = kernelReaches(a, b)
	_ = lineOf("linux-signed-"+a, b)
	_ = lineOf(a, b)
	inv := &Inventory{OS: OSInfo{ID: a, VersionID: b}, Kernel: Kernel{Running: a, RunningVersion: b, Installed: []string{a, b}, Fixes: []KernelFix{{a, []string{"CVE-2026-0001"}}, {b, nil}}},
		Packages:       []Package{{Name: "linux-image-" + a, Version: b, Source: a, SourceVersion: a, PURL: "pkg:deb/debian/linux-signed-amd64@" + a}, {Name: "linux-image-amd64", Version: a, Source: "linux-meta", PURL: "pkg:deb/ubuntu/x@" + b}},
		PendingFixCVEs: []PendingFix{{Package: "linux-image-amd64", CandidateVersion: b, CVEs: []string{"CVE-2026-0002"}}}}
	items := planItems(inv)
	hits := map[string][]cachedHit{}
	for _, it := range items {
		hits[it.key] = []cachedHit{{ID: "CVE-2026-0003", Fixed: []string{a, b}}}
	}
	rows := classify(items, hits, newestKernel(inv), nil)
	_ = buildFindings(inv, rows, time.Now())
	for _, newer := range []bool{false, true} {
		o := newOffers(inv, &packageReport{newer: newer, running: b, packages: map[string]reportedPackage{"linux-image-" + a: {current: b, available: a}, "linux-image-amd64": {current: a, available: b}}}, priorKernel{release: a, version: b, source: a})
		left := o.restate(slices.Clone(rows))
		_ = o.kernelRows(left, map[string]int{"linux-image-" + a: 1}, newer)
		_ = o.cutRows(left, map[string]int{"linux-image-amd64": 1})
	}
}

func TestOddVersionsDoNotPanic(t *testing.T) {
	for _, a := range oddVersions {
		for _, b := range oddVersions {
			checkKernelParsers(a, b)
		}
	}
}

func FuzzKernelVersions(f *testing.F) {
	for i, a := range oddVersions {
		f.Add(a, oddVersions[len(oddVersions)-1-i])
	}
	f.Fuzz(func(_ *testing.T, a, b string) { checkKernelParsers(a, b) })
}

func TestAPanicEndsTheScanAsFailed(t *testing.T) {
	r := newKernelRig(t)
	r.answer = func(matchItem) map[string]any { return map[string]any{"status": "ok", "vulnerabilities": []any{}} }
	r.scan(ubuntuJammy.inventory(0, []int{0}, -1))
	r.m.api = nil
	r.dayRig.exec(`DELETE FROM vuln_match_cache`)
	r.scan(ubuntuJammy.inventory(0, []int{0}, -1))
	if last := r.page("h")["last_scan"].(map[string]any); last["status"] != "failed" || last["reason"] != problemError {
		t.Errorf("after a panic: %v", last)
	}
}

func TestCutListsOfOrdinaryPackagesStay(t *testing.T) {
	r := newKernelRig(t)
	inventory := func(version string) *Inventory {
		return &Inventory{OS: debianTrixie.os, Packages: []Package{
			{Name: "chromium", Version: version, Source: "chromium", SourceVersion: version, PURL: "pkg:deb/debian/chromium@" + version + "?distro=trixie"},
			{Name: "libfoo1", Version: version + "+b1", Source: "foo", SourceVersion: version, PURL: "pkg:deb/debian/foo@" + version + "?distro=trixie"}}}
	}
	const chromium, foo = "pkg:deb/debian/chromium@", "pkg:deb/debian/foo@"
	r.lists[chromium+"1-1"] = serviceList{fixed: map[string]string{"CVE-2026-0001": "2-1", "CVE-2026-0002": "4-1", "CVE-2026-0003": ""}, total: 900}
	r.lists[foo+"1-1"] = serviceList{fixed: map[string]string{"CVE-2026-0011": "2-1"}, total: 900}
	r.scan(inventory("1-1"))
	first := map[string]string{"CVE-2026-0001": statusUnknown, "CVE-2026-0002": statusUnknown, "CVE-2026-0003": statusUnconfirmed, "CVE-2026-0011": statusUnknown}
	r.expect("first list", first)

	moved := serviceList{fixed: map[string]string{"CVE-2026-0004": "3-1"}, total: 900}
	r.lists[chromium+"1-1"], r.lists[foo+"1-1"] = moved, serviceList{fixed: map[string]string{"CVE-2026-0012": ""}, total: 900}
	r.dayRig.exec(`DELETE FROM vuln_match_cache`)
	r.scan(inventory("1-1"))
	first["CVE-2026-0004"], first["CVE-2026-0012"] = statusUnknown, statusUnconfirmed
	r.expect("the cut moved", first)

	r.lists[chromium+"2-1"], r.lists[foo+"2-1"] = moved, serviceList{fixed: map[string]string{"CVE-2026-0012": ""}, total: 900}
	r.scan(inventory("2-1"))
	r.expect("updated to 2-1", map[string]string{"CVE-2026-0002": statusUnknown, "CVE-2026-0004": statusUnknown, "CVE-2026-0012": statusUnconfirmed})

	r.lists[chromium+"2-1"] = serviceList{fixed: map[string]string{"CVE-2026-0004": "3-1"}}
	r.dayRig.exec(`DELETE FROM vuln_match_cache`)
	r.scan(inventory("2-1"))
	r.expect("a full list", map[string]string{"CVE-2026-0004": statusUnknown, "CVE-2026-0012": statusUnconfirmed})
}

func TestTheInstalledKernelsChangelogTellsWhatIsMissing(t *testing.T) {
	for name, k := range debKernels {
		t.Run(name, func(t *testing.T) {
			r := newKernelRig(t)
			r.know("CVE-2026-0001", "CVE-2026-0002")
			inv := k.inventory(0, []int{0, 1, 2}, -1)
			r.scan(inv)
			r.expect("without its changelog", map[string]string{})
			var actions struct{ Items []action }
			getJSON(t, r.pages, "/actions", &actions)
			var finding string
			if err := r.dayRig.d.RawQueryRow(t.Context(), `SELECT title FROM host_security_findings WHERE host_id = 'h' AND kind = 'kernel'`).Scan(&finding); err != nil || !strings.Contains(finding, k.images[2].release) {
				t.Errorf("kernel finding %q, %v", finding, err)
			}
			if !slices.ContainsFunc(actions.Items, func(a action) bool { return a.Kind == "reboot" && a.Impact.Hosts == 1 }) {
				t.Errorf("no restart among the actions: %+v", actions.Items)
			}

			fixes := []KernelFix{{k.images[2].version, []string{"CVE-2026-0002", "CVE-2026-0777"}}, {k.images[1].version, []string{"CVE-2026-0001"}}}
			inv.Kernel.Fixes = fixes
			r.scan(inv)
			r.expect("with its changelog", map[string]string{"CVE-2026-0001": statusRebootRequired, "CVE-2026-0002": statusRebootRequired})
			r.scan(k.inventory(1, []int{0, 1, 2}, -1))
			r.expect("restarted into the middle one", map[string]string{"CVE-2026-0002": statusRebootRequired})
			r.scan(k.inventory(2, []int{0, 1, 2}, -1))
			r.expect("restarted into the newest", map[string]string{})
			inv.Kernel.Fixes = fixes
			r.scan(inv)
			r.expect("restarted back into the oldest", map[string]string{"CVE-2026-0001": statusRebootRequired, "CVE-2026-0002": statusRebootRequired})
		})
	}
}

func TestOtherKernelsKeepTheirStates(t *testing.T) {
	for _, system := range []string{"rocky", "almalinux"} {
		t.Run(system, func(t *testing.T) {
			r := newKernelRig(t)
			pkg := func(version string) Package {
				return Package{Name: "kernel-core", Version: version, Source: "kernel", PURL: "pkg:rpm/" + system + "/kernel-core@" + version + "?distro=" + system + "-9.8"}
			}
			const old, fixed = "5.14.0-687.el9", "5.14.0-741.38.1.el9_9"
			r.lists["pkg:rpm/"+system+"/kernel-core@"+old] = serviceList{fixed: map[string]string{"CVE-2026-0001": "0:5.14.0-741.37.1.el9_9", "CVE-2026-0002": ""}}
			inventory := func(running string, installed ...string) *Inventory {
				inv := &Inventory{OS: OSInfo{ID: system, VersionID: "9.8", Family: "rhel"}, Kernel: Kernel{Running: running + ".x86_64"}}
				for _, v := range installed {
					inv.Kernel.Installed = append(inv.Kernel.Installed, v+".x86_64")
					inv.Packages = append(inv.Packages, pkg(v))
				}
				return inv
			}
			states := func(one string) map[string]string {
				return map[string]string{"CVE-2026-0001": one, "CVE-2026-0002": statusUnconfirmed}
			}
			r.report("h", "-1 hour", [3]string{"kernel-core", old, fixed})
			r.scan(inventory(old, old))
			r.expect("offered", states(statusFixable))
			r.report("h", "1 minute", [3]string{"kernel-core", fixed, ""})
			r.restate("h")
			r.expect("installed", states(statusRebootRequired))
			for _, checked := range []string{"-1 hour", "1 minute"} {
				r.report("h", checked, [3]string{"kernel-core", fixed, ""})
				r.scan(inventory(old, old, fixed))
				r.expect("installed, after a scan", states(statusRebootRequired))
			}
			r.scan(inventory(fixed, old, fixed))
			r.expect("restarted", map[string]string{})
		})
	}
	t.Run("Proxmox VE and Raspberry Pi OS", func(t *testing.T) {
		pve := &Inventory{Kernel: Kernel{Running: "6.8.4-2-pve", Installed: []string{"6.8.12-15-pve", "6.8.4-2-pve"}}, Packages: []Package{
			{Name: "proxmox-kernel-6.8.12-15-pve-signed", Version: "6.8.12-15", Source: "proxmox-kernel-signed-6.8", SourceVersion: "6.8.12+15", PURL: "pkg:deb/debian/proxmox-kernel-signed-6.8@6.8.12+15"},
			{Name: "proxmox-kernel-6.8", Version: "6.8.12-15", Source: "proxmox-kernel-6.8", SourceVersion: "6.8.12-15", PURL: "pkg:deb/debian/proxmox-kernel-6.8@6.8.12-15"}}}
		rpi := &Inventory{Kernel: Kernel{Running: "6.12.47+rpt-rpi-v8"}, Packages: []Package{
			{Name: "linux-image-6.12.47+rpt-rpi-v8", Version: "1:6.12.47-1+rpt1", Source: "linux", SourceVersion: "1:6.12.47-1+rpt1", PURL: "pkg:deb/debian/linux@1:6.12.47-1+rpt1"}}}
		for name, want := range map[*Inventory][]string{pve: {"pkg:deb/debian/proxmox-kernel-signed-6.8@6.8.12+15", "pkg:deb/debian/proxmox-kernel-6.8@6.8.12-15"}, rpi: {"pkg:deb/debian/linux@1:6.12.47-1+rpt1"}} {
			var got []string
			for _, it := range planItems(name) {
				got = append(got, it.key)
			}
			if !slices.Equal(got, want) {
				t.Errorf("looked up %q, want %q", got, want)
			}
		}
	})
}

func TestDebianKernelsAreLookedUpByTheirSource(t *testing.T) {
	for purl, want := range map[string]string{
		"pkg:deb/debian/linux-signed-amd64@6.12.111+1?arch=amd64&distro=trixie":              "pkg:deb/debian/linux@6.12.111-1?arch=amd64&distro=trixie",
		"pkg:deb/debian/linux-signed-arm64@6.1.140+1?arch=arm64&distro=bookworm":             "pkg:deb/debian/linux@6.1.140-1?arch=arm64&distro=bookworm",
		"pkg:deb/debian/linux-signed-i386@6.1.140+1?arch=i386":                               "pkg:deb/debian/linux@6.1.140-1?arch=i386",
		"pkg:deb/debian/linux-signed-amd64@6.12.9+1~bpo12+1?arch=amd64&distro=bookworm":      "pkg:deb/debian/linux@6.12.9-1~bpo12+1?arch=amd64&distro=bookworm",
		"pkg:deb/debian/linux-signed-6.1-amd64@6.1.180+1~deb11u1?arch=amd64&distro=bullseye": "pkg:deb/debian/linux-6.1@6.1.180-1~deb11u1?arch=amd64&distro=bullseye",
		"pkg:deb/debian/linux-signed-6.12-arm64@6.12.90+1~deb12u1?arch=arm64":                "pkg:deb/debian/linux-6.12@6.12.90-1~deb12u1?arch=arm64",
		"pkg:deb/debian/linux-base@4.12?arch=all":                                            "",
		"pkg:deb/debian/linux-atm@2.5.1+1?arch=amd64":                                        "",
		"pkg:deb/debian/linux-signed-tools@1+1?arch=amd64":                                   "",
		"pkg:deb/debian/proxmox-kernel-signed-6.8@6.8.12+15":                                 "",
		"pkg:deb/ubuntu/linux-image-5.15.0-198-generic@5.15.0-198.208?arch=amd64":            "",
		"pkg:deb/ubuntu/linux-signed-amd64@5.15.0+1":                                         "",
	} {
		got, renamed := kernelPURL(purl)
		if renamed != (want != "") || renamed && got != want || !renamed && got != purl {
			t.Errorf("%s: %s, want %s", purl, got, want)
		}
	}
	inv := debianTrixie.inventory(0, []int{0, 1, 2}, -1)
	inv.Packages = append(inv.Packages, Package{Name: "linux-kbuild-6.12.124+deb13", Version: "6.12.124-1", Source: "linux", SourceVersion: "6.12.124-1", PURL: "pkg:deb/debian/linux@6.12.124-1?arch=amd64&distro=trixie"})
	var roles []string
	for _, it := range planItems(inv) {
		roles = append(roles, fmt.Sprintf("%s %d", it.pkg, it.role))
	}
	if want := []string{"bash 0", "linux-image-6.12.124+deb13-cloud-amd64 2", "linux-image-6.12.111+deb13-cloud-amd64 1"}; !slices.Equal(roles, want) {
		t.Errorf("items %q, want %q", roles, want)
	}
}

// The numbers are from the CVE service for Debian 13 on 1 January 2027: 200 of 4,774 CVEs of 6.12.111-1, 88 of them with a fix, and 200 of 598 of
// 6.12.124-1, none with one.
func TestACutListIsALowerLimit(t *testing.T) {
	k := debianTrixie
	running, installed := k.images[0], k.images[2]
	list := func(from, withFix, open, total int, fixes ...string) serviceList {
		l := serviceList{fixed: map[string]string{}, total: total}
		for i := range withFix + open {
			fixed := ""
			if i < withFix {
				fixed = fixes[i%len(fixes)]
			}
			l.fixed[fmt.Sprintf("CVE-2026-%d", from+i)] = fixed
		}
		return l
	}
	versions := []string{"6.12.123-1", "6.12.122-1", "6.12.121-1", "6.12.120-1"}
	for name, l := range map[string]struct {
		list  serviceList
		fixed int
	}{"newest first": {list(160000, 88, 112, 4774, versions...), 88}, "fixed first": {list(150000, 200, 0, 4774, versions...), 200}} {
		t.Run(name, func(t *testing.T) {
			r := newKernelRig(t)
			counts := func(status string) map[string]int {
				m := map[string]int{status: l.fixed}
				if open := 200 - l.fixed; open > 0 {
					m[statusUnconfirmed] = open
				}
				return m
			}
			r.lists[k.asked(running)] = l.list
			r.lists[k.asked(installed)] = list(170000, 0, 200, 598)
			r.scan(k.inventory(0, []int{0}, 2))
			r.expectCounts("offered", counts(statusFixable))
			r.scan(k.inventory(0, []int{0, 2}, -1))
			r.expectCounts("installed", counts(statusRebootRequired))

			page := r.page("h")
			want := []any{map[string]any{"package": "linux-image-" + running.release, "listed": 200.0, "total": 4774.0}}
			if got := page["last_scan"].(map[string]any)["cut_lists"]; fmt.Sprint(got) != fmt.Sprint(want) {
				t.Errorf("cut lists %v, want %v", got, want)
			}
			host := page["host"].(map[string]any)
			if host["counts_incomplete"] != true || fmt.Sprint(host["cut_lists"]) != fmt.Sprint(want) || host["cves"] != float64(l.fixed) {
				t.Errorf("host %v", host)
			}
			for _, path := range []string{"/summary", "/cves", "/packages", "/hosts", "/actions"} {
				if r.read(path)["counts_incomplete"] != true {
					t.Errorf("%s does not say that its counts are a lower limit", path)
				}
			}
			pkg := r.read("/packages")["items"].([]any)[0].(map[string]any)
			if pkg["service_total"] != 4774.0 || pkg["counts_incomplete"] != true {
				t.Errorf("package %v", pkg)
			}

			moved := list(140000, 200, 0, 4700, versions...)
			r.lists[k.asked(running)] = moved
			r.dayRig.exec(`DELETE FROM vuln_match_cache`)
			r.scan(k.inventory(0, []int{0, 2}, -1))
			after := counts(statusRebootRequired)
			after[statusRebootRequired] += 200
			r.expectCounts("the cut moved", after)
			if got := fmt.Sprint(r.page("h")["last_scan"].(map[string]any)["cut_lists"]); !strings.Contains(got, "listed:400") {
				t.Errorf("cut lists %s", got)
			}

			r.scan(k.inventory(2, []int{0, 2}, -1))
			r.expectCounts("restarted", map[string]int{statusUnconfirmed: 200})
			r.lists[k.asked(installed)] = list(170000, 0, 150, 150)
			r.dayRig.exec(`DELETE FROM vuln_match_cache`)
			r.scan(k.inventory(2, []int{0, 2}, -1))
			r.expectCounts("a full list", map[string]int{statusUnconfirmed: 150})
			if r.page("h")["host"].(map[string]any)["counts_incomplete"] != false || r.read("/summary")["counts_incomplete"] != false {
				t.Error("a full list is called a lower limit")
			}
		})
	}
}

func TestACVEFromTheChangelogAndTheServiceHasOneState(t *testing.T) {
	k := debianTrixie
	r := newKernelRig(t)
	r.know("CVE-2026-0001")
	r.lists[k.asked(k.images[0])] = serviceList{fixed: map[string]string{"CVE-2026-0001": "6.12.118-1"}}
	inv := k.inventory(0, []int{0, 1, 2}, -1)
	inv.Kernel.Fixes = []KernelFix{{"6.12.124-1", []string{"CVE-2026-0001"}}}
	r.scan(inv)
	if n := r.count(`SELECT COUNT(*) FROM host_vulnerabilities WHERE fixed_version = '6.12.118-1' AND status = 'reboot_required'`); n != 1 || r.count(`SELECT COUNT(*) FROM host_vulnerabilities`) != 1 {
		t.Errorf("%d rows", r.count(`SELECT COUNT(*) FROM host_vulnerabilities`))
	}
}
