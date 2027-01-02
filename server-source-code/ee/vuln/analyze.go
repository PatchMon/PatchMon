package vuln

import (
	"cmp"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

type itemRole int

const (
	rolePackage itemRole = iota
	roleKernelRunning
	roleKernelNewest
	roleUnmanaged
	roleWebsite
	roleApplication
)

type plannedItem struct {
	key       string
	kind      string
	role      itemRole
	pkg       string
	sourcePkg string
	installed string
	family    string
	macOS     bool
	exposed   bool
	candidate string
	// offered is the candidate in the versions that installed counts in, or "" when they cannot be compared.
	offered   string
	changelog changelogSet
	// loaded holds what the installed kernel fixes that does not run yet.
	loaded *idSet
	owners []owner
}

// idSet is a set of CVE ids that items share.
type idSet struct{ ids map[string]bool }

func (s *idSet) has(id string) bool { return s != nil && s.ids[id] }

func (s *idSet) add(id string) { s.ids[id] = true }

func newIDSet() *idSet { return &idSet{ids: map[string]bool{}} }

// changelogSet is what an update of an item fixes: the ids of its own changelog and those of every package of its source.
type changelogSet struct{ own, source *idSet }

func (c changelogSet) has(id string) bool { return c.own.has(id) || c.source.has(id) }

func (c changelogSet) sets() []*idSet {
	out := make([]*idSet, 0, 2)
	for _, s := range []*idSet{c.source, c.own} {
		if s != nil && len(s.ids) > 0 {
			out = append(out, s)
		}
	}
	return out
}

// owner is one running binary that carries an unmanaged component.
type owner struct {
	path    string
	exposed bool
}

type cachedHit struct {
	ID    string   `json:"id"`
	Fixed []string `json:"fixed,omitempty"`
	Range string   `json:"range,omitempty"`
	// NotMacOS marks a CPE hit whose criteria or required platform name only other operating systems.
	NotMacOS bool `json:"not_macos,omitempty"`
}

type vulnRow struct {
	CVE       string
	Package   string
	SourcePkg string
	Installed string
	Fixed     string
	Candidate string
	Source    string
	Status    string
	Exposed   bool
	// offered is plannedItem.offered, known only during a scan.
	offered string
}

type finding struct {
	Kind     string
	Ref      string
	Severity string
	Title    string
	Detail   string
	Data     map[string]any
}

type cveInfo struct {
	Severity string
	EPSS     float64
	KEV      bool
}

const (
	statusFixable        = "fixable"
	statusRebootRequired = "reboot_required"
	// statusNotOffered: a fixed version exists, but the host's repositories do not offer it.
	statusNotOffered = "not_offered"
	// statusUnknown: a fixed version exists, but nothing says what the host is offered.
	statusUnknown     = "unknown"
	statusNoFix       = "no_fix"
	statusUnconfirmed = "unconfirmed"
)

var kernelABIPackage = regexp.MustCompile(`^linux-(image|image-unsigned|modules|modules-extra|headers|tools|cloud-tools|buildinfo)-\d+\.\d+\.\d`)

var debKernelUserland = map[string]bool{"linux-libc-dev": true, "linux-tools-common": true, "linux-cloud-tools-common": true, "linux-doc": true}

var rpmKernelPackages = map[string]bool{"kernel": true, "kernel-core": true, "kernel-default": true}

var webServerPackages = map[string]string{
	"nginx": "nginx", "nginx-core": "nginx", "nginx-full": "nginx", "nginx-light": "nginx", "nginx-extras": "nginx",
	"apache2": "apache", "apache2-bin": "apache", "httpd": "apache", "httpd-core": "apache",
}

func purlFamily(purl string) string {
	switch {
	case strings.HasPrefix(purl, "pkg:rpm/"):
		return "rpm"
	case strings.HasPrefix(purl, "pkg:golang/"):
		return "golang"
	case strings.HasPrefix(purl, "pkg:apk/"):
		return "apk"
	case strings.HasPrefix(purl, "pkg:alpm/"):
		return "alpm"
	default:
		return "deb"
	}
}

func parsePURL(purl string) (name, version string) {
	s := strings.TrimPrefix(purl, "pkg:")
	if i := strings.IndexAny(s, "?#"); i >= 0 {
		s = s[:i]
	}
	at := strings.LastIndexByte(s, '@')
	if at >= 0 {
		version, _ = url.PathUnescape(s[at+1:])
		s = s[:at]
	}
	if i := strings.IndexByte(s, '/'); i >= 0 {
		typ, rest := s[:i], s[i+1:]
		if typ != "golang" {
			if j := strings.LastIndexByte(rest, '/'); j >= 0 {
				rest = rest[j+1:]
			}
		}
		name, _ = url.PathUnescape(rest)
	}
	return name, version
}

func hasVersion(purl string) bool {
	_, version := parsePURL(purl)
	return version != "" && version != "(devel)"
}

func builtWithoutVersion(u Unmanaged) bool {
	switch u.Kind {
	case "go":
		return u.Version == "" || strings.HasPrefix(u.Version, "go")
	case "container":
		return strings.HasPrefix(u.Version, "go") || u.Version == "" && len(u.PURLs) > 0
	}
	return false
}

const shownUnversioned = 10

func unversioned(inv *Inventory) any {
	seen, names := map[string]bool{}, []string{}
	note := func(key, name string) {
		if seen[key] {
			return
		}
		seen[key] = true
		if len(names) < shownUnversioned {
			names = append(names, name)
		}
	}
	notePURL := func(purl string) {
		if purl != "" && !hasVersion(purl) {
			name, _ := parsePURL(purl)
			note(purl, name)
		}
	}
	for _, p := range inv.Packages {
		notePURL(p.PURL)
	}
	for _, u := range inv.Unmanaged {
		if builtWithoutVersion(u) {
			note(u.Path, u.Path)
		}
		for _, purl := range u.PURLs {
			notePURL(purl)
		}
	}
	if len(seen) == 0 {
		return nil
	}
	return map[string]any{"count": len(seen), "names": names}
}

// newestKernel is the newest installed kernel when it is newer than the one that runs: in its line, or of a later series.
func newestKernel(inv *Inventory) string {
	k := inv.Kernel
	images := map[string]Package{}
	for _, p := range inv.Packages {
		if release, ok := kernelImage(p.Name); ok {
			images[release] = p
		}
	}
	running, packaged := images[k.Running]
	newest, version := "", cmp.Or(k.RunningVersion, running.Version)
	if packaged {
		newest = k.Running
	}
	line := lineOf(running.Source, version)
	for _, release := range k.Installed {
		p, ok := images[release]
		switch {
		case !packaged:
			if newest == "" || dpkgCompare(release, newest) > 0 {
				newest = release
			}
		case !ok || dpkgCompare(p.Version, version) <= 0:
		case lineOf(p.Source, p.Version) == line || dpkgCompare(series(p.Version), series(version)) > 0:
			newest, version = release, p.Version
		}
	}
	return newest
}

func firewallOff(fw Firewall) bool {
	return !fw.Active || fw.Backend == "" || fw.Backend == "none"
}

func reachable(fw Firewall, l Listener) bool {
	if !l.Public {
		return false
	}
	if firewallOff(fw) || (fw.DefaultInbound != "deny" && fw.DefaultInbound != "reject" && fw.DefaultInbound != "drop") {
		return true
	}
	port := strconv.Itoa(l.Port)
	for _, r := range fw.Rules {
		if r.Action != "allow" && r.Action != "accept" {
			continue
		}
		p := strings.TrimSpace(r.Port)
		if p == port || strings.HasPrefix(p, port+"/") || slices.Contains(strings.Split(p, ","), port) {
			return true
		}
	}
	return false
}

// planItems turns an inventory into the distinct match items to look up, with the context each hit is classified in.
func planItems(inv *Inventory) []plannedItem {
	candidates := map[string]string{}
	changelog := map[string]*idSet{}
	kernelCandidate := ""
	held, installedAs := map[string]bool{}, map[string]Package{}
	var line kernelLine
	for _, p := range inv.Packages {
		if p.Held {
			held[p.Name] = true
		}
		installedAs[p.Name] = p
		if slices.Contains(imagePackages(inv.Kernel.Running), p.Name) {
			line = lineOf(p.Source, p.Version)
		}
	}
	offersLine := func(f PendingFix) bool {
		p, ok := installedAs[f.Package]
		return series(f.CandidateVersion) == line.series && (!ok || lineOf(p.Source, p.Version) == line)
	}
	for _, p := range inv.PendingFixCVEs {
		if !held[p.Package] {
			candidates[p.Package] = p.CandidateVersion
		}
		if debKernelMeta(p.Package) && !held[p.Package] && offersLine(p) {
			if v := p.CandidateVersion; kernelCandidate == "" || dpkgCompare(metaABI(v), metaABI(kernelCandidate)) > 0 {
				kernelCandidate = v
			}
		}
		if len(p.CVEs) > 0 {
			set := newIDSet()
			for _, c := range p.CVEs {
				set.add(strings.ToUpper(c))
			}
			changelog[p.Package] = set
		}
	}
	scheme := newVersionScheme(inv.Packages)
	sourceOf := map[string]string{}
	for _, p := range inv.Packages {
		if p.Source != "" {
			sourceOf[p.Name] = p.Source
		}
	}
	bySource := map[string]*idSet{}
	kernelFixes := newIDSet()
	for name, set := range changelog {
		src := sourceOf[name]
		if src == "" {
			continue
		}
		if bySource[src] == nil {
			bySource[src] = newIDSet()
		}
		for c := range set.ids {
			bySource[src].add(c)
			if kernelSource(src) && lineOf(src, candidates[name]) == line {
				kernelFixes.add(c)
			}
		}
	}
	exposedPkg := map[string]bool{}
	exposedPID := map[int]bool{}
	for _, l := range inv.Listening {
		if reachable(inv.Firewall, l) {
			if l.Package != "" {
				exposedPkg[l.Package] = true
			} else if l.PID > 0 {
				exposedPID[l.PID] = true
			}
		}
	}
	running := inv.Kernel.Running
	newest := newestKernel(inv)
	if newest == running {
		newest = ""
	}

	var out []plannedItem
	index := map[string]int{}
	add := func(it plannedItem) {
		if it.key == "" || (it.kind == "purl" && !hasVersion(it.key)) {
			return
		}
		i, ok := index[it.key]
		if !ok {
			index[it.key] = len(out)
			out = append(out, it)
			return
		}
		if it.role != roleUnmanaged || out[i].role != roleUnmanaged {
			return
		}
		for _, o := range it.owners {
			j := slices.IndexFunc(out[i].owners, func(x owner) bool { return x.path == o.path })
			if j < 0 {
				out[i].owners = append(out[i].owners, o)
			} else if o.exposed {
				out[i].owners[j].exposed = true
			}
		}
	}
	installedServers := map[string]bool{}
	macOS := inv.OS.Family == "darwin"
	runningImage := slices.ContainsFunc(inv.Packages, func(p Package) bool {
		return running != "" && slices.Contains(imagePackages(running), p.Name)
	})
	for _, p := range inv.Packages {
		if srv, ok := webServerPackages[p.Name]; ok {
			installedServers[srv] = true
		}
		if p.PURL == "" {
			if p.CPE != "" {
				role := roleApplication
				if p.Source == "homebrew" {
					role = rolePackage
				}
				add(plannedItem{key: p.CPE, kind: "cpe", role: role, pkg: p.Name, sourcePkg: p.Name, installed: p.Version, family: "generic",
					macOS: macOS, exposed: exposedPkg[p.Name], candidate: candidates[p.Name], offered: candidates[p.Name]})
			}
			continue
		}
		role := rolePackage
		fam := purlFamily(p.PURL)
		switch {
		case fam == "deb" && (debKernelUserland[p.Name] || strings.HasPrefix(p.Name, "linux-source-")):
			continue
		case fam == "deb" && runningImage && !kernelABIPackage.MatchString(p.Name) && (debKernelMeta(p.Name) || debianKernelSource(p)):
			// Their versions say which kernel is installed. The image that runs has the CVEs.
			continue
		case kernelABIPackage.MatchString(p.Name):
			switch p.Name {
			case "linux-image-" + running, "linux-image-unsigned-" + running:
				role = roleKernelRunning
			case "linux-image-" + newest, "linux-image-unsigned-" + newest:
				if newest == "" {
					continue
				}
				role = roleKernelNewest
			default:
				continue
			}
		case fam == "rpm" && strings.HasPrefix(p.Name, "kernel-modules"):
			continue
		case fam == "rpm" && rpmKernelPackages[p.Name]:
			switch {
			case running != "" && strings.HasPrefix(running, p.Version):
				role = roleKernelRunning
			case newest != "" && strings.HasPrefix(newest, p.Version):
				role = roleKernelNewest
			default:
				continue
			}
		}
		src := p.Source
		if src == "" {
			src = p.Name
		}
		cand := candidates[p.Name]
		if role == roleKernelRunning && fam == "deb" {
			cand = kernelCandidate
		}
		key, installed, offered := p.PURL, p.Version, cand
		if fam == "deb" && role != rolePackage {
			cand, offered = metaKernelVersion(cand), metaABI(cand)
			if v := inv.Kernel.RunningVersion; role == roleKernelRunning && v != "" {
				key, installed = withPURLVersion(key, v), v
			}
			key, _ = kernelPURL(key)
		}
		if fam == "deb" && role == rolePackage && p.SourceVersion != "" && p.SourceVersion != p.Version {
			if k := withPURLVersion(p.PURL, p.SourceVersion); k != "" {
				key, installed = k, p.SourceVersion
				offered = scheme.offer(p, cand, func(name string) string { return candidates[name] })
			}
		}
		var loaded *idSet
		if role == roleKernelRunning && fam == "deb" && len(inv.Kernel.Fixes) > 0 {
			loaded = newIDSet()
			for _, f := range inv.Kernel.Fixes {
				for _, c := range f.CVEs {
					loaded.add(c)
				}
			}
		}
		add(plannedItem{
			key: key, kind: "purl", role: role, loaded: loaded, pkg: p.Name, sourcePkg: src, installed: installed,
			family: fam, exposed: exposedPkg[p.Name], candidate: cand, offered: offered, changelog: itemChangelog(role, changelog[p.Name], bySource[src], kernelFixes),
		})
	}
	for _, u := range inv.Unmanaged {
		exposed := exposedPID[u.PID]
		for _, purl := range u.PURLs {
			name, ver := parsePURL(purl)
			add(plannedItem{key: purl, kind: "purl", role: roleUnmanaged, pkg: name, sourcePkg: u.Path, installed: ver, family: purlFamily(purl), exposed: exposed, owners: []owner{{u.Path, exposed}}})
		}
		if u.CPE != "" {
			add(plannedItem{key: u.CPE, kind: "cpe", role: roleUnmanaged, pkg: u.Process, sourcePkg: u.Path, installed: u.Version, family: "generic", exposed: exposed, owners: []owner{{u.Path, exposed}}})
		}
	}
	for _, w := range inv.Websites {
		if w.ServerVersion == "" || installedServers[w.Server] {
			continue
		}
		var cpe string
		switch w.Server {
		case "nginx":
			cpe = "cpe:2.3:a:f5:nginx:" + w.ServerVersion + ":*:*:*:*:*:*:*"
		case "apache":
			cpe = "cpe:2.3:a:apache:http_server:" + w.ServerVersion + ":*:*:*:*:*:*:*"
		}
		if cpe != "" {
			add(plannedItem{key: cpe, kind: "cpe", role: roleWebsite, pkg: w.Server, sourcePkg: w.Server, installed: w.ServerVersion, family: "generic", exposed: true})
		}
	}
	return out
}

// withPURLVersion swaps the version of a purl; binary versions that differ from their source
// (transitional packages) are compared against source-version advisories.
func withPURLVersion(purl, version string) string {
	at := strings.LastIndexByte(purl, '@')
	if at < 0 {
		return ""
	}
	q := ""
	if j := strings.IndexByte(purl[at:], '?'); j >= 0 {
		q = purl[at+j:]
	}
	return purl[:at+1] + url.PathEscape(version) + q
}

func kernelSource(src string) bool {
	switch src {
	case "linux-base", "linux-firmware", "linux-atm", "linux-sysctl-defaults":
		return false
	}
	return src == "linux" || strings.HasPrefix(src, "linux-")
}

func itemChangelog(role itemRole, own, source, kernel *idSet) changelogSet {
	if role == roleKernelRunning {
		return changelogSet{own: kernel}
	}
	return changelogSet{own: own, source: source}
}

func debKernelMeta(name string) bool {
	if kernelABIPackage.MatchString(name) || strings.HasSuffix(name, "-dbg") || strings.HasPrefix(name, "linux-image-uc-") {
		return false
	}
	return strings.HasPrefix(name, "linux-image-") || name == "linux-generic" || name == "linux-virtual" ||
		strings.HasPrefix(name, "linux-generic-") || strings.HasPrefix(name, "linux-virtual-")
}

// metaKernelVersion turns an Ubuntu meta package version (6.8.0.149.149) into the kernel package form (6.8.0-149.149).
func metaKernelVersion(v string) string {
	if v == "" || strings.Contains(v, "-") {
		return v
	}
	parts := strings.Split(v, ".")
	if len(parts) < 5 {
		return v
	}
	return strings.Join(parts[:3], ".") + "-" + strings.Join(parts[3:], ".")
}

func pickFixed(family, installed string, fixed []string) string {
	best := ""
	for _, f := range fixed {
		f = strings.TrimSpace(f)
		if f == "" || (installed != "" && compareVersions(family, f, installed) <= 0) {
			continue
		}
		if best == "" || compareVersions(family, f, best) < 0 {
			best = f
		}
	}
	return best
}

func compareFamily(family string) string {
	switch family {
	case "rpm", "golang", "apk", "alpm":
		return family
	}
	return "deb"
}

// classifier turns cached hits into host vulnerability rows. It takes the items in any number of parts.
type classifier struct {
	// newestKernel is the version of a newer installed, not running, kernel.
	newestKernel string
	// known, when not nil, holds the ids the CVE service knows: a CVE that only a changelog names needs to be in it.
	known map[string]bool
	// keep, when not nil, holds the ids that become rows. max, when not 0, ends the rows.
	keep map[string]bool
	max  int
	// full is set when max left a row out.
	full bool

	rows  []vulnRow
	seen  map[string]bool
	named map[*idSet][]string
}

func classify(items []plannedItem, hits map[string][]cachedHit, newestKernel string, known map[string]bool) []vulnRow {
	c := &classifier{newestKernel: newestKernel, known: known}
	c.add(items, hits)
	return c.sorted()
}

func (c *classifier) kept(id string) bool { return c.keep == nil || c.keep[id] }

func (c *classifier) knows(id string) bool { return c.known == nil || c.known[id] }

// skipHit reports a hit that does not apply to the item.
func skipHit(it *plannedItem, h *cachedHit) bool {
	return it.macOS && it.kind == "cpe" && (h.NotMacOS || (h.Range == "*" && it.role == roleApplication))
}

func (it *plannedItem) allOwners() []owner {
	if len(it.owners) > 0 {
		return it.owners
	}
	return []owner{{it.sourcePkg, it.exposed}}
}

func (it *plannedItem) source() string {
	switch it.role {
	case roleKernelRunning:
		return "kernel"
	case roleUnmanaged:
		return "unmanaged"
	case roleWebsite:
		return "website"
	case roleApplication:
		return "application"
	}
	return "package"
}

// namedBy returns the ids of a changelog that become rows, worked out once for all items that share it.
func (c *classifier) namedBy(s *idSet) []string {
	ids, ok := c.named[s]
	if !ok {
		for id := range s.ids {
			if c.knows(id) && c.kept(id) {
				ids = append(ids, id)
			}
		}
		c.named[s] = ids
	}
	return ids
}

func (c *classifier) row(key string, r vulnRow) {
	if c.seen[key] {
		return
	}
	if c.max > 0 && len(c.rows) >= c.max {
		c.full = true
		return
	}
	c.seen[key] = true
	c.rows = append(c.rows, r)
}

func (c *classifier) add(items []plannedItem, hits map[string][]cachedHit) {
	if c.seen == nil {
		c.seen, c.named = map[string]bool{}, map[*idSet][]string{}
	}
	for i := range items {
		it := &items[i]
		if it.role == roleKernelNewest {
			continue
		}
		source, owners, fam := it.source(), it.allOwners(), compareFamily(it.family)
		matched := map[string]bool{}
		for j := range hits[it.key] {
			h := &hits[it.key][j]
			if skipHit(it, h) {
				continue
			}
			matched[h.ID] = true
			if !c.kept(h.ID) {
				continue
			}
			fixed := pickFixed(fam, strings.TrimPrefix(it.installed, "v"), trimV(h.Fixed))
			reached := func(v string) bool { return fixed != "" && v != "" && compareVersions(fam, v, fixed) >= 0 }
			if it.role == roleKernelRunning && fam == "deb" {
				fixed = pickKernelFix(it.installed, h.Fixed)
				reached = func(v string) bool { return kernelReaches(v, fixed) }
			}
			status := statusNotOffered
			distro := it.kind == "purl" && (it.role == rolePackage || it.role == roleKernelRunning)
			switch {
			case it.role == roleKernelRunning && reached(c.newestKernel):
				status = statusRebootRequired
			case reached(it.offered):
				status = statusFixable
			case it.candidate != "" && it.changelog.has(h.ID):
				fixed, status = it.offered, statusFixable
			case fixed == "" && distro:
				status = statusUnconfirmed
			case fixed == "":
				status = statusNoFix
			}
			for _, o := range owners {
				k := h.ID + "\x00" + it.pkg
				if it.role == roleUnmanaged {
					k += "\x00" + o.path
				}
				c.row(k, vulnRow{CVE: h.ID, Package: it.pkg, SourcePkg: o.path, Installed: it.installed, Fixed: fixed, Candidate: it.candidate, Source: source, Status: status, Exposed: o.exposed, offered: it.offered})
			}
		}
		if it.candidate == "" {
			continue
		}
		for _, set := range it.changelog.sets() {
			for _, cve := range c.namedBy(set) {
				if !matched[cve] {
					c.row(cve+"\x00"+it.pkg, vulnRow{CVE: cve, Package: it.pkg, SourcePkg: it.sourcePkg, Installed: it.installed, Fixed: it.offered, Candidate: it.candidate, Source: source, Status: statusFixable, Exposed: it.exposed, offered: it.offered})
				}
			}
		}
	}
}

func (c *classifier) sorted() []vulnRow {
	slices.SortFunc(c.rows, func(a, b vulnRow) int {
		return cmp.Or(strings.Compare(a.CVE, b.CVE), strings.Compare(a.Package, b.Package), strings.Compare(a.SourcePkg, b.SourcePkg))
	})
	return c.rows
}

func trimV(in []string) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = strings.TrimPrefix(s, "v")
	}
	return out
}

var severityWeight = map[string]float64{"critical": 10, "high": 5, "medium": 2, "low": 0.5, "unknown": 1}

var severityRank = map[string]int{"critical": 4, "high": 3, "medium": 2, "low": 1, "unknown": 0}

// hostRisk is the host risk score 0..100.
func hostRisk(rows []vulnRow, info map[string]cveInfo, fwOff bool) float64 {
	perCVE := map[string]float64{}
	for _, r := range rows {
		if r.Status == statusUnconfirmed {
			continue
		}
		ci, ok := info[r.CVE]
		if !ok {
			ci = cveInfo{Severity: "unknown"}
		}
		w := severityWeight[ci.Severity]
		if w == 0 {
			w = severityWeight["unknown"]
		}
		if ci.KEV {
			w *= 3
		}
		w *= 1 + 2*ci.EPSS
		if r.Exposed {
			w *= 2
		}
		if w > perCVE[r.CVE] {
			perCVE[r.CVE] = w
		}
	}
	raw := 0.0
	for _, w := range perCVE {
		raw += w
	}
	if fwOff {
		raw *= 1.5
	}
	return math.Round(1000*(1-math.Exp(-raw/150))) / 10
}

func fleetRisk(scores []float64) float64 {
	if len(scores) == 0 {
		return 0
	}
	maxS, sum := 0.0, 0.0
	for _, s := range scores {
		sum += s
		maxS = math.Max(maxS, s)
	}
	return math.Round(10*(0.6*maxS+0.4*sum/float64(len(scores)))) / 10
}

func loginShell(shell string) bool {
	return shell != "" && !strings.HasSuffix(shell, "/nologin") && !strings.HasSuffix(shell, "/false") && !strings.HasSuffix(shell, "/sync") && !strings.HasSuffix(shell, "/halt") && !strings.HasSuffix(shell, "/shutdown")
}

func unmanagedTitle(path string) string { return fmt.Sprintf("Unmanaged binary %s is running", path) }

// buildFindings derives the non-CVE findings of one host.
func buildFindings(inv *Inventory, rows []vulnRow, now time.Time) []finding {
	var out []finding
	fw := inv.Firewall
	switch {
	case firewallOff(fw):
		out = append(out, finding{Kind: "firewall", Ref: "inactive", Severity: "high", Title: "Host firewall is not active",
			Detail: "No active firewall was found (ufw, firewalld, nftables, iptables, the macOS application firewall or pf). Every listening service is reachable from the network.",
			Data:   map[string]any{"backend": fw.Backend}})
	case fw.DefaultInbound == "allow" || fw.DefaultInbound == "accept":
		out = append(out, finding{Kind: "firewall", Ref: "default_allow", Severity: "medium", Title: "Firewall allows inbound traffic by default",
			Detail: fmt.Sprintf("%s is active but its default inbound policy is allow.", fw.Backend), Data: map[string]any{"backend": fw.Backend}})
	}

	for _, u := range inv.Users {
		shell := loginShell(u.Shell)
		data := map[string]any{"user": u.Name, "uid": u.UID, "shell": u.Shell, "sudo": u.Sudo, "password": u.Password, "last_login": u.LastLogin}
		switch {
		case u.UID == 0 && u.Name != "root":
			out = append(out, finding{Kind: "user", Ref: u.Name + ":uid0", Severity: "critical", Title: fmt.Sprintf("User %s has uid 0", u.Name),
				Detail: "A second account with uid 0 has full root rights and is a common backdoor.", Data: data})
		case u.Password == "empty" && shell:
			out = append(out, finding{Kind: "user", Ref: u.Name + ":empty_password", Severity: "critical", Title: fmt.Sprintf("User %s has an empty password", u.Name),
				Detail: "The account has a login shell and no password, so anyone with console or su access can log in as it.", Data: data})
		case u.Sudo && u.Password == "set" && u.LastLogin == nil && u.Name != "root":
			out = append(out, finding{Kind: "user", Ref: u.Name + ":unused_admin", Severity: "medium", Title: fmt.Sprintf("Administrator %s has never logged in", u.Name),
				Detail: "An unused account with sudo rights and a password is an easy target. Lock it if nobody needs it.", Data: data})
		case shell && u.Password == "set" && u.UID >= 1000 && u.LastLogin == nil:
			out = append(out, finding{Kind: "user", Ref: u.Name + ":never_logged_in", Severity: "low", Title: fmt.Sprintf("User %s has never logged in", u.Name),
				Detail: "The account can log in with a password but has never been used.", Data: data})
		case shell && u.Password == "set" && u.LastLogin != nil:
			if t, err := time.Parse(time.RFC3339, *u.LastLogin); err == nil && now.Sub(t) > 90*24*time.Hour {
				out = append(out, finding{Kind: "user", Ref: u.Name + ":stale", Severity: "low", Title: fmt.Sprintf("User %s has not logged in for %d days", u.Name, int(now.Sub(t).Hours()/24)),
					Detail: "Stale accounts with passwords should be locked or removed.", Data: data})
			}
		}
	}

	managedProc := map[string]bool{}
	for _, l := range inv.Listening {
		if l.Package != "" {
			managedProc[l.Process] = true
		}
	}
	seenPort := map[string]bool{}
	for _, l := range inv.Listening {
		if !reachable(fw, l) || l.Proto != "tcp" {
			continue
		}
		ref := fmt.Sprintf("%s/%d", l.Proto, l.Port)
		if seenPort[ref] {
			continue
		}
		seenPort[ref] = true
		sev := "low"
		if l.Package == "" {
			sev = "medium"
		} else if l.Port == 22 || l.Port == 80 || l.Port == 443 {
			continue
		}
		proc := l.Process
		if proc == "" {
			proc = "unknown process"
		}
		out = append(out, finding{Kind: "port", Ref: ref, Severity: sev, Title: fmt.Sprintf("Port %d (%s) is open to the network", l.Port, proc),
			Detail: "The service listens on a public address and no firewall rule blocks it.",
			Data:   map[string]any{"port": l.Port, "proto": l.Proto, "process": l.Process, "package": l.Package, "address": l.Address}})
	}

	for _, w := range inv.Websites {
		if w.TLS == nil || w.TLS.NotAfter == "" {
			continue
		}
		t, err := time.Parse(time.RFC3339, w.TLS.NotAfter)
		if err != nil {
			continue
		}
		name := w.TLS.CertPath
		if len(w.ServerNames) > 0 {
			name = w.ServerNames[0]
		}
		days := int(math.Floor(t.Sub(now).Hours() / 24))
		var sev, title string
		switch {
		case days < 0:
			sev, title = "critical", fmt.Sprintf("TLS certificate for %s expired %d days ago", name, -days)
		case days <= 14:
			sev, title = "high", fmt.Sprintf("TLS certificate for %s expires in %d days", name, days)
		case days <= 30:
			sev, title = "medium", fmt.Sprintf("TLS certificate for %s expires in %d days", name, days)
		default:
			continue
		}
		data := map[string]any{"server": w.Server, "server_names": w.ServerNames[:min(len(w.ServerNames), maxFindingNames)], "not_after": w.TLS.NotAfter, "issuer": w.TLS.Issuer, "cert_path": w.TLS.CertPath, "days_left": days}
		if n := len(w.ServerNames); n > maxFindingNames {
			data["server_names_total"] = n
		}
		out = append(out, finding{Kind: "website", Ref: w.TLS.CertPath, Severity: sev, Title: title,
			Detail: "Renew the certificate and reload the web server.",
			Data:   data})
	}

	unmanagedCVEs := map[string]int{}
	unmanagedExposed := map[string]bool{}
	for _, r := range rows {
		if r.Source == "unmanaged" {
			unmanagedCVEs[r.SourcePkg]++
			if r.Exposed {
				unmanagedExposed[r.SourcePkg] = true
			}
		}
	}
	seenPath := map[string]bool{}
	for _, u := range inv.Unmanaged {
		if seenPath[u.Path] || u.Kind == "container" {
			continue
		}
		seenPath[u.Path] = true
		sev := "low"
		n := unmanagedCVEs[u.Path]
		if n > 0 || unmanagedExposed[u.Path] {
			sev = "medium"
		}
		detail := "No package owns this running binary, so package updates never patch it."
		if n > 0 {
			detail = fmt.Sprintf("No package owns this running binary and it is built with components that have %d known CVEs. Rebuild or update it.", n)
		}
		out = append(out, finding{Kind: "unmanaged", Ref: u.Path, Severity: sev, Title: unmanagedTitle(u.Path), Detail: detail,
			Data: map[string]any{"path": u.Path, "process": u.Process, "user": u.User, "kind": u.Kind, "version": u.Version, "cves": n, "sha256": u.SHA256}})
	}

	if newest := newestKernel(inv); inv.Kernel.Running != "" && newest != "" && newest != inv.Kernel.Running {
		out = append(out, finding{Kind: "kernel", Ref: "reboot", Severity: "medium", Title: fmt.Sprintf("Kernel %s is installed but %s is still running", newest, inv.Kernel.Running),
			Detail: "Reboot the host to load the newer kernel and its security fixes.", Data: map[string]any{"running": inv.Kernel.Running, "newest": newest}})
	}
	return out
}
