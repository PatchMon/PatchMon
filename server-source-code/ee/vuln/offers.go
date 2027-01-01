package vuln

import (
	"context"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
)

// versionScheme translates versions of binary packages to those of their source, which Debian and Ubuntu advisories count in.
type versionScheme struct {
	// named is, for each source, a binary package that has the version of its source.
	named map[string]string
}

func newVersionScheme(packages []Package) versionScheme {
	s := versionScheme{named: map[string]string{}}
	for _, p := range packages {
		if p.Source != "" && p.Version == p.SourceVersion && !kernelABIPackage.MatchString(p.Name) {
			s.named[p.Source] = p.Name
		}
	}
	return s
}

var rebuildSuffix = regexp.MustCompile(`\+b\d+$`)

// hasOwnVersion is whether a Debian or Ubuntu package counts in other versions than its source.
func hasOwnVersion(p Package) bool { return p.SourceVersion != "" && p.SourceVersion != p.Version }

// toSource returns version, one of p's own, in the versions of p's source, or "" when p's versions do not contain those of its source.
func toSource(p Package, version string) string {
	if version == "" || !hasOwnVersion(p) {
		return version
	}
	epoch, upstream := "", p.SourceVersion
	if i := strings.IndexByte(upstream, ':'); i >= 0 {
		epoch, upstream = upstream[:i+1], upstream[i+1:]
	}
	own, version := rebuildSuffix.ReplaceAllString(p.Version, ""), rebuildSuffix.ReplaceAllString(version, "")
	if own == p.SourceVersion {
		return version
	}
	before, ok := strings.CutSuffix(own, upstream)
	if !ok || before == "" || strings.ContainsRune("0123456789.-", rune(before[len(before)-1])) {
		return ""
	}
	rest, ok := strings.CutPrefix(version, before)
	if !ok || rest == "" || !isDigit(rest[0]) {
		return ""
	}
	return epoch + rest
}

// offer is toSource for a version on offer. Where that is not possible, it takes the offer of a package with the version of the source from of.
// That is no proof of what is installed: the packages of a source can be updated one by one.
func (s versionScheme) offer(p Package, version string, of func(name string) string) string {
	if v := toSource(p, version); v != "" || version == "" || s.named[p.Source] == "" {
		return v
	}
	return of(s.named[p.Source])
}

type reportedPackage struct {
	current, available, category string
}

// packageReport is what the host's last package report says.
type packageReport struct {
	// newer is whether it came after the inventory.
	newer    bool
	running  string
	packages map[string]reportedPackage
}

type rowQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func loadPackageReport(ctx context.Context, tx rowQuerier, hostID string) (*packageReport, error) {
	r := &packageReport{packages: map[string]reportedPackage{}}
	err := tx.QueryRow(ctx, `SELECT COALESCE(h.kernel_version, ''), COALESCE((SELECT MAX(hp.last_checked)::timestamptz FROM host_packages hp WHERE hp.host_id = h.id)
			>= (SELECT i.received_at FROM vuln_inventories i WHERE i.host_id = h.id), FALSE)
		FROM hosts h WHERE h.id = $1`, hostID).Scan(&r.running, &r.newer)
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT p.name, hp.current_version, CASE WHEN hp.needs_update THEN COALESCE(hp.available_version, '') ELSE '' END, COALESCE(hp.category, '')
		FROM host_packages hp JOIN packages p ON p.id = hp.package_id WHERE hp.host_id = $1`, hostID)
	if err != nil {
		return nil, err
	}
	var name string
	var p reportedPackage
	_, err = pgx.ForEachRow(rows, []any{&name, &p.current, &p.available, &p.category}, func() error {
		r.packages[name] = p
		return nil
	})
	return r, err
}

// offers decides from the inventory and the package report what the repositories of a host offer, and what it has installed since.
type offers struct {
	report   *packageReport
	scheme   versionScheme
	packages map[string]Package
	several  map[string]bool
	// pending is what the inventory lists as the update of a package.
	pending  map[string]string
	rebooted bool
	// listed is whether the inventory names any update, so that no update for a package means something.
	listed bool
	// kernel is the newest kernel that Debian or Ubuntu has installed, kernelOffer the one its update brings.
	kernel, kernelOffer string
}

func newOffers(inv *Inventory, report *packageReport) *offers {
	o := &offers{report: report, scheme: newVersionScheme(inv.Packages), packages: make(map[string]Package, len(inv.Packages)), several: map[string]bool{}, pending: map[string]string{}, listed: len(inv.PendingFixCVEs) > 0,
		rebooted: report.newer && report.running != "" && inv.Kernel.Running != "" && report.running != inv.Kernel.Running}
	for _, p := range inv.Packages {
		if first, ok := o.packages[p.Name]; ok {
			if first.Version != p.Version {
				o.several[p.Name] = true
			}
			continue
		}
		o.packages[p.Name] = p
	}
	for _, f := range inv.PendingFixCVEs {
		o.pending[f.Package] = f.CandidateVersion
	}
	newest := func(a, b string) string {
		if a == "" || b != "" && dpkgCompare(b, a) > 0 {
			return b
		}
		return a
	}
	for name, p := range report.packages {
		switch {
		case strings.HasPrefix(name, "linux-image-") && kernelABIPackage.MatchString(name):
			o.kernel = newest(o.kernel, p.current)
		case debKernelMeta(name) && p.available != "":
			o.kernelOffer = newest(o.kernelOffer, metaKernelVersion(p.available))
		}
	}
	for name := range o.pending {
		if v := o.keptBack(name); v != "" && debKernelMeta(name) {
			o.kernelOffer = newest(o.kernelOffer, metaKernelVersion(v))
		}
	}
	return o
}

// keptBack is the update of an unchanged Debian or Ubuntu package that only the inventory lists: apt keeps back an update that needs new
// packages, and its simulation in the package report leaves it out.
func (o *offers) keptBack(name string) string {
	p, rep := o.packages[name], o.report.packages[name]
	if p.Held || purlFamily(p.PURL) != "deb" || p.PURL == "" || rep.available != "" || rep.current != "" && rep.current != p.Version {
		return ""
	}
	return o.pending[name]
}

// restate brings rows up to date with the package report and drops those whose fix is installed.
func (o *offers) restate(rows []vulnRow) []vulnRow {
	out := rows[:0]
	for _, r := range rows {
		if o.apply(&r) {
			out = append(out, r)
		}
	}
	return out
}

// apply updates r. It returns false only when the installed version is proven to reach the fix, both in the same kind of version.
func (o *offers) apply(r *vulnRow) bool {
	p, known := o.packages[r.Package]
	if r.Source != "package" && r.Source != "kernel" || !known {
		if v := o.managerOffer(r); v != "" && isDigit(v[0]) {
			r.Candidate = v
		}
		version, _, _ := strings.Cut(r.Candidate, ",")
		r.decide("deb", version)
		return true
	}
	fam := "deb"
	if p.PURL != "" {
		fam = compareFamily(purlFamily(p.PURL))
	}
	reached := func(v, want string) bool { return v != "" && want != "" && compareVersions(fam, v, want) >= 0 }
	if r.Source == "kernel" {
		return o.applyKernel(r, p, fam, reached)
	}
	if r.Status == statusFixable && (r.Fixed == "" || r.Fixed == r.Candidate) {
		r.Fixed = toSource(p, r.Candidate)
	}
	// named is a fix that only a changelog names, in a version that says nothing about the source.
	before, named := r.Candidate, r.Status == statusFixable && r.Fixed == ""
	rep, reported := o.report.packages[r.Package]
	current := toSource(p, rep.current)
	// An update of an rpm kernel package leaves the old version installed beside it.
	replaced := fam == "rpm" && strings.HasPrefix(r.Package, "kernel")
	if reported && (o.report.newer && !o.several[r.Package] || o.several[r.Package] && replaced) {
		if reached(current, r.Fixed) || named && reached(rep.current, r.Candidate) {
			return false
		}
	}
	if o.report.newer && current != "" {
		r.Installed = current
	}
	switch {
	case p.Held:
		r.Candidate = ""
	case o.keptBack(r.Package) != "":
		r.Candidate = o.keptBack(r.Package)
	case reported && o.report.newer || reached(rep.available, r.Candidate) || r.Candidate == "" && !reached(p.Version, rep.available):
		r.Candidate = rep.available
	}
	offered := o.scheme.offer(p, r.Candidate, func(name string) string { return o.report.packages[name].available })
	if offered == "" && r.Candidate == before {
		offered = r.offered
	}
	r.decide(fam, offered)
	switch {
	case named && reached(r.Candidate, before):
		r.Status = statusFixable
	case named:
		r.Status = statusUnknown
	case r.Status != statusNotOffered || p.Held:
	case r.Candidate != "" && offered == "",
		r.Candidate == "" && !reported && !o.listed,
		reported && o.report.newer && rep.current != p.Version && current == "":
		r.Status = statusUnknown
	}
	return true
}

// managerOffer is the version of an application that a package manager of a Mac offers.
func (o *offers) managerOffer(r *vulnRow) string {
	if r.Source != "application" {
		return ""
	}
	if r.Package == "macOS" {
		best := ""
		for name, p := range o.report.packages {
			if p.category == "macos-update" && strings.HasPrefix(name, "macOS ") && (best == "" || dpkgCompare(p.available, best) > 0) {
				best = p.available
			}
		}
		return best
	}
	if p := o.report.packages[r.Package]; p.category == "app-store" {
		return p.available
	}
	token := strings.ReplaceAll(strings.ToLower(r.Package), " ", "-")
	for _, name := range []string{token, token + " (cask)"} {
		if p := o.report.packages[name]; p.category == "cask" {
			return p.available
		}
	}
	return ""
}

func (o *offers) applyKernel(r *vulnRow, p Package, fam string, reached func(v, want string) bool) bool {
	if r.Status == statusFixable && r.Fixed == "" {
		r.Fixed = r.Candidate
	}
	sameVersions := !hasOwnVersion(p)
	if fam == "deb" {
		r.Fixed = unsignedKernel(r.Fixed)
		sameVersions = sameVersions || unsignedKernel(p.SourceVersion) == p.Version
	}
	rep := o.report.packages[r.Package]
	installed, offer := o.kernel, o.kernelOffer
	if fam == "rpm" {
		installed, offer = rep.current, rep.available
	}
	if o.rebooted {
		running := o.report.running
		if fam == "rpm" {
			if i := strings.LastIndexByte(running, '.'); i > 0 {
				running = running[:i]
			}
		} else if running = o.report.packages["linux-image-"+o.report.running].current; running == "" {
			running = o.report.packages["linux-image-unsigned-"+o.report.running].current
		}
		if sameVersions && reached(running, r.Fixed) {
			return false
		}
	}
	if o.report.newer || r.Candidate == "" || reached(offer, r.Candidate) {
		r.Candidate = offer
	}
	if r.Status == statusRebootRequired && !o.rebooted || reached(installed, r.Fixed) {
		r.Status = statusRebootRequired
		return true
	}
	r.decide(fam, r.Candidate)
	if r.Status == statusNotOffered && r.Candidate == "" && !o.listed && len(o.report.packages) == 0 {
		r.Status = statusUnknown
	}
	return true
}

// decide sets the status from the fixed version and the version on offer, offered in the same scheme.
func (r *vulnRow) decide(family, offered string) {
	switch {
	case r.Fixed == "":
		if r.Status != statusUnconfirmed && r.Status != statusUnknown {
			r.Status = statusNoFix
		}
	case offered != "" && compareVersions(family, offered, r.Fixed) >= 0:
		r.Status = statusFixable
	default:
		r.Status = statusNotOffered
	}
}
