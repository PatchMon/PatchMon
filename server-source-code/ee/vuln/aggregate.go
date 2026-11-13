package vuln

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
)

type hostRef struct {
	ID       string `json:"id"`
	Hostname string `json:"hostname"`
}

type cveAgg struct {
	ID             string     `json:"id"`
	Severity       string     `json:"severity"`
	CVSS           *float32   `json:"cvss"`
	EPSS           *float32   `json:"epss"`
	EPSSPercentile *float32   `json:"epss_percentile"`
	KEV            bool       `json:"kev"`
	HasExploit     bool       `json:"has_exploit"`
	Published      *time.Time `json:"published"`
	Summary        *string    `json:"summary"`
	Status         string     `json:"status"`
	FixedIn        *string    `json:"fixed_in"`
	HostCount      int        `json:"host_count"`
	Hosts          []hostRef  `json:"hosts"`
	Packages       []string   `json:"packages"`
	exposed        bool
	hostSet        map[string]bool
	pkgSet         map[string]bool
}

var statusRank = map[string]int{statusFixable: 4, statusRebootRequired: 3, statusNoFix: 2, statusUnconfirmed: 1}

func aggregateCVEs(rows []db.ListAllHostVulnerabilitiesRow) []*cveAgg {
	by := map[string]*cveAgg{}
	var order []string
	for _, r := range rows {
		a := by[r.CveID]
		if a == nil {
			a = &cveAgg{ID: r.CveID, Severity: r.Severity, CVSS: r.Cvss, EPSS: r.Epss, EPSSPercentile: r.EpssPercentile, KEV: r.Kev,
				HasExploit: r.HasExploit, Summary: r.Summary, Hosts: []hostRef{}, Packages: []string{}, hostSet: map[string]bool{}, pkgSet: map[string]bool{}}
			if r.Published.Valid {
				t := r.Published.Time
				a.Published = &t
			}
			by[r.CveID] = a
			order = append(order, r.CveID)
		}
		if statusRank[r.Status] > statusRank[a.Status] {
			a.Status = r.Status
		}
		if a.FixedIn == nil && r.FixedVersion != nil && *r.FixedVersion != "" {
			a.FixedIn = r.FixedVersion
		}
		if r.Exposed {
			a.exposed = true
		}
		if !a.hostSet[r.HostID] {
			a.hostSet[r.HostID] = true
			a.Hosts = append(a.Hosts, hostRef{ID: r.HostID, Hostname: r.Hostname})
		}
		if !a.pkgSet[r.PackageName] {
			a.pkgSet[r.PackageName] = true
			a.Packages = append(a.Packages, r.PackageName)
		}
	}
	out := make([]*cveAgg, 0, len(order))
	for _, id := range order {
		a := by[id]
		a.HostCount = len(a.Hosts)
		out = append(out, a)
	}
	slices.SortFunc(out, func(a, b *cveAgg) int {
		if a.KEV != b.KEV {
			if a.KEV {
				return -1
			}
			return 1
		}
		if c := cmp.Compare(severityRank[b.Severity], severityRank[a.Severity]); c != 0 {
			return c
		}
		if c := cmp.Compare(f32(b.CVSS), f32(a.CVSS)); c != 0 {
			return c
		}
		return strings.Compare(b.ID, a.ID)
	})
	return out
}

func f32(p *float32) float32 {
	if p == nil {
		return 0
	}
	return *p
}

type packageAgg struct {
	Name        string   `json:"name"`
	Binaries    []string `json:"binaries"`
	CVEs        int      `json:"cves"`
	Critical    int      `json:"critical"`
	High        int      `json:"high"`
	Medium      int      `json:"medium"`
	Low         int      `json:"low"`
	KEV         int      `json:"kev"`
	Hosts       int      `json:"hosts"`
	MaxSeverity string   `json:"max_severity"`
	FixVersion  *string  `json:"fix_version"`
	Fixable     int      `json:"fixable"`
	NoFix       int      `json:"no_fix"`
	Unconfirmed int      `json:"unconfirmed"`
	unconf      map[string]bool
	cves        map[string]string
	hosts       map[string]bool
	bins        map[string]bool
	fixable     map[string]bool
	noFix       map[string]bool
	kev         map[string]bool
}

func packageKey(r db.ListAllHostVulnerabilitiesRow) string {
	if (r.Source == "package" || r.Source == "kernel") && r.SourcePackage != "" {
		return r.SourcePackage
	}
	return r.PackageName
}

func aggregatePackages(rows []db.ListAllHostVulnerabilitiesRow) []*packageAgg {
	by := map[string]*packageAgg{}
	for _, r := range rows {
		k := packageKey(r)
		p := by[k]
		if p == nil {
			p = &packageAgg{Name: k, Binaries: []string{}, MaxSeverity: "unknown", cves: map[string]string{}, hosts: map[string]bool{}, bins: map[string]bool{}, fixable: map[string]bool{}, noFix: map[string]bool{}, kev: map[string]bool{}, unconf: map[string]bool{}}
			by[k] = p
		}
		p.hosts[r.HostID] = true
		if !p.bins[r.PackageName] {
			p.bins[r.PackageName] = true
			p.Binaries = append(p.Binaries, r.PackageName)
		}
		if r.Status == statusUnconfirmed {
			p.unconf[r.CveID] = true
			continue
		}
		p.cves[r.CveID] = r.Severity
		switch r.Status {
		case statusFixable, statusRebootRequired:
			p.fixable[r.CveID] = true
		case statusNoFix:
			p.noFix[r.CveID] = true
		}
		if r.Kev {
			p.kev[r.CveID] = true
		}
		if severityRank[r.Severity] > severityRank[p.MaxSeverity] {
			p.MaxSeverity = r.Severity
		}
		if r.FixedVersion != nil && *r.FixedVersion != "" {
			fv := *r.FixedVersion
			if p.FixVersion == nil || compareVersions(rowFamily(r), fv, *p.FixVersion) > 0 {
				p.FixVersion = &fv
			}
		}
	}
	out := make([]*packageAgg, 0, len(by))
	for _, p := range by {
		p.CVEs, p.Hosts, p.KEV = len(p.cves), len(p.hosts), len(p.kev)
		for _, sev := range p.cves {
			switch sev {
			case "critical":
				p.Critical++
			case "high":
				p.High++
			case "medium":
				p.Medium++
			case "low":
				p.Low++
			}
		}
		for id := range p.noFix {
			if !p.fixable[id] {
				p.NoFix++
			}
		}
		p.Fixable = len(p.fixable)
		for id := range p.unconf {
			if _, ok := p.cves[id]; !ok {
				p.Unconfirmed++
			}
		}
		slices.Sort(p.Binaries)
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b *packageAgg) int {
		if c := cmp.Compare(b.KEV, a.KEV); c != 0 {
			return c
		}
		if c := cmp.Compare(b.Critical, a.Critical); c != 0 {
			return c
		}
		if c := cmp.Compare(b.CVEs, a.CVEs); c != 0 {
			return c
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out
}

type actionImpact struct {
	CVEs          int `json:"cves"`
	NewCVEs       int `json:"new_cves"`
	NewKEV        int `json:"new_kev"`
	NewCritical   int `json:"new_critical"`
	KernelCVEs    int `json:"kernel_cves"`
	NewKernelCVEs int `json:"new_kernel_cves"`
	Critical      int `json:"critical"`
	KEV           int `json:"kev"`
	Hosts         int `json:"hosts"`
}

type action struct {
	ID       string       `json:"id"`
	Kind     string       `json:"kind"`
	Priority int          `json:"priority"`
	Title    string       `json:"title"`
	Why      string       `json:"why"`
	Impact   actionImpact `json:"impact"`
	Hosts    []hostRef    `json:"hosts"`
	Packages []string     `json:"packages"`
	CVEs     []string     `json:"cves"`
	CanPatch bool         `json:"can_patch"`
	exposed  bool
	allCVEs  []string
	cveInfo  map[string]db.ListAllHostVulnerabilitiesRow
}

type actionGroup struct {
	cves     map[string]db.ListAllHostVulnerabilitiesRow
	hosts    map[string]string
	pkgs     map[string]bool
	targets  map[string]bool
	exposed  bool
	fixKnown bool
	maxFixed string
}

func rowFamily(r db.ListAllHostVulnerabilitiesRow) string {
	if r.Source == "unmanaged" {
		return "golang"
	}
	return "deb"
}

func newGroup() *actionGroup {
	return &actionGroup{cves: map[string]db.ListAllHostVulnerabilitiesRow{}, hosts: map[string]string{}, pkgs: map[string]bool{}, targets: map[string]bool{}}
}

func (g *actionGroup) add(r db.ListAllHostVulnerabilitiesRow) {
	if old, ok := g.cves[r.CveID]; !ok || severityRank[r.Severity] > severityRank[old.Severity] {
		g.cves[r.CveID] = r
	}
	g.hosts[r.HostID] = r.Hostname
	g.pkgs[r.PackageName] = true
	if r.Exposed {
		g.exposed = true
	}
	target := ""
	if r.CandidateVersion != nil && *r.CandidateVersion != "" {
		target = *r.CandidateVersion
	} else if r.FixedVersion != nil {
		target = *r.FixedVersion
	}
	if r.FixedVersion != nil && *r.FixedVersion != "" {
		g.fixKnown = true
	}
	if target != "" {
		g.targets[target] = true
	}
	if target != "" && (g.maxFixed == "" || compareVersions(rowFamily(r), target, g.maxFixed) > 0) {
		g.maxFixed = target
	}
}

func (g *actionGroup) build(id, kind string) action {
	a := action{ID: id, Kind: kind, Hosts: hostList(g.hosts), Packages: sortedKeys(g.pkgs), exposed: g.exposed}
	a.cveInfo = g.cves
	for id := range g.cves {
		a.allCVEs = append(a.allCVEs, id)
	}
	type c struct {
		id  string
		sev int
		kev bool
	}
	var list []c
	for id, r := range g.cves {
		list = append(list, c{id, severityRank[r.Severity], r.Kev})
		if r.Severity == "critical" {
			a.Impact.Critical++
		}
		if r.Kev {
			a.Impact.KEV++
		}
	}
	slices.SortFunc(list, func(x, y c) int {
		if x.kev != y.kev {
			if x.kev {
				return -1
			}
			return 1
		}
		if d := cmp.Compare(y.sev, x.sev); d != 0 {
			return d
		}
		return strings.Compare(y.id, x.id)
	})
	for i, x := range list {
		if i >= 100 {
			break
		}
		a.CVEs = append(a.CVEs, x.id)
	}
	if a.CVEs == nil {
		a.CVEs = []string{}
	}
	a.Impact.CVEs = len(g.cves)
	a.Impact.Hosts = len(g.hosts)
	return a
}

func (g *actionGroup) maxSeverity() int {
	m := 0
	for _, r := range g.cves {
		m = max(m, severityRank[r.Severity])
	}
	return m
}

func hostList(m map[string]string) []hostRef {
	out := make([]hostRef, 0, len(m))
	for id, name := range m {
		out = append(out, hostRef{ID: id, Hostname: name})
	}
	slices.SortFunc(out, func(a, b hostRef) int { return strings.Compare(a.Hostname, b.Hostname) })
	return out
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

func impactWhy(a action) string {
	parts := []string{plural(a.Impact.CVEs, "CVE", "CVEs")}
	var extra []string
	if a.Impact.Critical > 0 {
		extra = append(extra, fmt.Sprintf("%d critical", a.Impact.Critical))
	}
	if a.Impact.KEV > 0 {
		extra = append(extra, fmt.Sprintf("%d known exploited", a.Impact.KEV))
	}
	s := parts[0]
	if len(extra) > 0 {
		s += " (" + strings.Join(extra, ", ") + ")"
	}
	return s
}

func cvePriority(a action, sev int) int {
	switch {
	case a.Impact.KEV > 0 || (a.Impact.Critical > 0 && a.exposed):
		return 1
	case sev >= 3:
		return 2
	case sev == 2:
		return 3
	default:
		return 4
	}
}

func buildActions(rows []db.ListAllHostVulnerabilitiesRow, findings []db.ListFindingsRow, states []db.ListVulnHostStatesRow) []action {
	upgrade := map[string]*actionGroup{}
	noFix := map[string]*actionGroup{}
	unmanaged := map[string]*actionGroup{}
	apps := map[string]*actionGroup{}
	reboot := newGroup()
	kernels := map[string]*actionGroup{}
	for _, r := range rows {
		switch {
		case r.Source == "kernel" && r.Status == statusFixable:
			k := ""
			if r.CandidateVersion != nil {
				k = *r.CandidateVersion
			}
			if kernels[k] == nil {
				kernels[k] = newGroup()
			}
			kernels[k].add(r)
		case r.Status == statusRebootRequired:
			reboot.add(r)
		case r.Source == "application" && r.Status == statusFixable:
			if apps[r.PackageName] == nil {
				apps[r.PackageName] = newGroup()
			}
			apps[r.PackageName].add(r)
		case r.Source == "unmanaged" || r.Source == "website":
			k := r.SourcePackage
			if unmanaged[k] == nil {
				unmanaged[k] = newGroup()
			}
			unmanaged[k].add(r)
		case r.Status == statusFixable:
			k := packageKey(r)
			if upgrade[k] == nil {
				upgrade[k] = newGroup()
			}
			upgrade[k].add(r)
		case r.Status == statusNoFix && severityRank[r.Severity] >= 3:
			k := packageKey(r)
			if noFix[k] == nil {
				noFix[k] = newGroup()
			}
			noFix[k].add(r)
		}
	}
	var out []action
	for name, g := range upgrade {
		a := g.build("upgrade_package:"+name, "upgrade_package")
		a.CanPatch = true
		a.Priority = cvePriority(a, g.maxSeverity())
		target := ""
		switch {
		case len(g.targets) > 1:
			target = " to each host's candidate version"
		case g.maxFixed != "":
			target = " to " + g.maxFixed
		}
		a.Title = fmt.Sprintf("Upgrade %s%s on %s", name, target, plural(a.Impact.Hosts, "host", "hosts"))
		a.Why = "Fixes " + impactWhy(a) + "."
		if g.exposed {
			a.Why += " The package serves a port that is reachable from the network."
		}
		out = append(out, a)
	}
	for name, g := range noFix {
		a := g.build("mitigate_no_fix:"+name, "mitigate_no_fix")
		a.Priority = 3
		if a.Impact.KEV > 0 || g.exposed {
			a.Priority = 2
		}
		a.Title = fmt.Sprintf("Mitigate %s in %s (no fix available)", plural(a.Impact.CVEs, "CVE", "CVEs"), name)
		a.Why = impactWhy(a) + " with no fixed version in the configured repositories. Limit network exposure, disable the affected feature or remove the package if it is not needed."
		if g.fixKnown {
			a.Title = fmt.Sprintf("Mitigate %s in %s (fix not offered by the host's repositories)", plural(a.Impact.CVEs, "CVE", "CVEs"), name)
			a.Why = impactWhy(a) + ". A fixed version exists upstream, but the configured repositories do not offer it: refresh the package lists, enable the security or ESM repository, or limit network exposure until it arrives."
		}
		out = append(out, a)
	}
	for name, g := range apps {
		a := g.build("update_application:"+name, "update_application")
		a.Priority = cvePriority(a, g.maxSeverity())
		target := ""
		if g.maxFixed != "" {
			target = " to " + g.maxFixed
		}
		a.Title = fmt.Sprintf("Update %s%s on %s", name, target, plural(a.Impact.Hosts, "host", "hosts"))
		a.Why = "Fixes " + impactWhy(a) + ". Update it with its own updater, the App Store, Homebrew or Software Update."
		out = append(out, a)
	}
	for path, g := range unmanaged {
		a := g.build("investigate_unmanaged:"+path, "investigate_unmanaged")
		a.Priority = cvePriority(a, g.maxSeverity())
		if a.Priority < 2 {
			a.Priority = 2
		}
		a.Title = fmt.Sprintf("Rebuild or update %s", path)
		a.Why = fmt.Sprintf("No package manager owns it, so normal patching never reaches it. Its components carry %s.", impactWhy(a))
		out = append(out, a)
	}

	for cand, g := range kernels {
		a := g.build("upgrade_kernel:"+cand, "upgrade_package")
		a.CanPatch = true
		a.Priority = cvePriority(a, g.maxSeverity())
		if a.Impact.CVEs >= 100 {
			a.Priority = 1
		}
		a.Impact.KernelCVEs = a.Impact.CVEs
		target := ""
		if cand != "" {
			target = " to " + cand
		}
		a.Title = fmt.Sprintf("Upgrade the kernel%s and reboot on %s", target, plural(a.Impact.Hosts, "host", "hosts"))
		a.Why = "The pending kernel update's changelog names " + impactWhy(a) + " fixed since the running kernel. Install it and reboot to load it."
		out = append(out, a)
	}

	rebootHosts := map[string]string{}
	for h, n := range reboot.hosts {
		rebootHosts[h] = n
	}
	for _, s := range states {
		if s.RebootRequired {
			rebootHosts[s.HostID] = s.Hostname
		}
	}
	if len(rebootHosts) > 0 {
		reboot.hosts = rebootHosts
		a := reboot.build("reboot", "reboot")
		a.Priority = 3
		if a.Impact.KEV > 0 || a.Impact.Critical > 0 {
			a.Priority = 1
		} else if a.Impact.CVEs > 0 {
			a.Priority = 2
		}
		a.Title = "Reboot " + plural(len(rebootHosts), "host", "hosts") + " to load installed updates"
		a.Why = "A newer kernel or updated libraries are installed but not running."
		if a.Impact.CVEs > 0 {
			a.Why += " Rebooting closes " + impactWhy(a) + "."
		}
		out = append(out, a)
	}

	exposedHosts := map[string]bool{}
	for _, s := range states {
		if s.Exposed || s.Critical > 0 {
			exposedHosts[s.HostID] = true
		}
	}
	type fgroup struct {
		kind, title, why string
		priority         int
		hosts            map[string]string
	}
	fgroups := map[string]*fgroup{}
	var fkeys []string
	for _, f := range findings {
		var key, kind, title, why string
		prio := 3
		switch f.Kind {
		case "firewall":
			key, kind = "enable_firewall:"+f.Ref, "enable_firewall"
			title, why = "Enable the host firewall", f.Title+". "+f.Detail
			prio = 2
			if exposedHosts[f.HostID] {
				prio = 1
			}
		case "port":
			key, kind = "close_port:"+f.Ref+":"+f.Title, "close_port"
			title, why = f.Title, f.Detail+" Close it or restrict it to trusted sources."
			if f.Severity == "low" {
				prio = 4
			}
		case "user":
			key, kind = "lock_user:"+f.HostID+":"+f.Ref, "lock_user"
			title, why = f.Title, f.Detail
			prio = findingPriority(f.Severity)
		case "website":
			key, kind = "renew_cert:"+f.HostID+":"+f.Ref, "renew_cert"
			title, why = f.Title, f.Detail
			prio = findingPriority(f.Severity)
		case "unmanaged":
			if _, ok := unmanaged[f.Ref]; ok {
				continue
			}
			key, kind = "investigate_unmanaged:"+f.Ref, "investigate_unmanaged"
			title, why = "Review "+f.Ref, f.Detail
			prio = 4
		default:
			continue
		}
		g := fgroups[key]
		if g == nil {
			g = &fgroup{kind: kind, title: title, why: why, priority: prio, hosts: map[string]string{}}
			fgroups[key] = g
			fkeys = append(fkeys, key)
		}
		g.hosts[f.HostID] = f.Hostname
		g.priority = min(g.priority, prio)
	}
	for _, k := range fkeys {
		g := fgroups[k]
		title := g.title
		if g.kind == "enable_firewall" && len(g.hosts) > 1 {
			title = fmt.Sprintf("Enable the host firewall on %d hosts", len(g.hosts))
		}
		out = append(out, action{ID: k, Kind: g.kind, Priority: g.priority, Title: title, Why: g.why,
			Impact: actionImpact{Hosts: len(g.hosts)}, Hosts: hostList(g.hosts), Packages: []string{}, CVEs: []string{}})
	}

	slices.SortFunc(out, func(a, b action) int {
		if c := cmp.Compare(a.Priority, b.Priority); c != 0 {
			return c
		}
		if c := cmp.Compare(b.Impact.KEV, a.Impact.KEV); c != 0 {
			return c
		}
		if c := cmp.Compare(b.Impact.Critical, a.Impact.Critical); c != 0 {
			return c
		}
		if c := cmp.Compare(b.Impact.CVEs, a.Impact.CVEs); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	seen := map[string]bool{}
	for i := range out {
		if out[i].Packages == nil {
			out[i].Packages = []string{}
		}
		for _, id := range out[i].allCVEs {
			if seen[id] {
				continue
			}
			seen[id] = true
			out[i].Impact.NewCVEs++
			if c := out[i].cveInfo[id]; c.Kev {
				out[i].Impact.NewKEV++
			}
			if out[i].cveInfo[id].Severity == "critical" {
				out[i].Impact.NewCritical++
			}
			if out[i].ID != "" && strings.HasPrefix(out[i].ID, "upgrade_kernel:") {
				out[i].Impact.NewKernelCVEs++
			}
		}
	}
	return out
}

func findingPriority(sev string) int {
	switch sev {
	case "critical":
		return 1
	case "high":
		return 2
	case "medium":
		return 3
	}
	return 4
}
