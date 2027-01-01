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

// comparable returns version, one of p's own, in the versions of p's source, or "". of returns the same kind of version of another package.
func (s versionScheme) comparable(p Package, version string, of func(name string) string) string {
	switch {
	case version == "" || p.SourceVersion == "" || p.SourceVersion == p.Version:
		return version
	case rebuildSuffix.ReplaceAllString(p.Version, "") == p.SourceVersion:
		return rebuildSuffix.ReplaceAllString(version, "")
	case s.named[p.Source] != "":
		return of(s.named[p.Source])
	}
	return ""
}

type reportedPackage struct {
	current, available string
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
	rows, err := tx.Query(ctx, `SELECT p.name, hp.current_version, CASE WHEN hp.needs_update THEN COALESCE(hp.available_version, '') ELSE '' END
		FROM host_packages hp JOIN packages p ON p.id = hp.package_id WHERE hp.host_id = $1`, hostID)
	if err != nil {
		return nil, err
	}
	var name string
	var p reportedPackage
	_, err = pgx.ForEachRow(rows, []any{&name, &p.current, &p.available}, func() error {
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
	rebooted bool
	// listed is whether the inventory names any update, so that no update for a package means something.
	listed bool
	// kernel is the newest kernel that Debian or Ubuntu has installed, kernelOffer the one its update brings.
	kernel, kernelOffer string
}

func newOffers(inv *Inventory, report *packageReport) *offers {
	o := &offers{report: report, scheme: newVersionScheme(inv.Packages), packages: make(map[string]Package, len(inv.Packages)), several: map[string]bool{}, listed: len(inv.PendingFixCVEs) > 0,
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
	return o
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

func (o *offers) apply(r *vulnRow) bool {
	p, known := o.packages[r.Package]
	if r.Source != "package" && r.Source != "kernel" || !known {
		r.decide("deb", r.Candidate)
		return true
	}
	fam := "deb"
	if p.PURL != "" {
		fam = compareFamily(purlFamily(p.PURL))
	}
	if r.Status == statusFixable && r.Fixed == "" {
		r.Fixed = r.Candidate
	}
	reached := func(v, want string) bool { return v != "" && want != "" && compareVersions(fam, v, want) >= 0 }
	if r.Source == "kernel" {
		return o.applyKernel(r, fam, reached)
	}
	before, wasFixable := r.Candidate, r.Status == statusFixable
	rep, reported := o.report.packages[r.Package]
	current := o.scheme.comparable(p, rep.current, func(name string) string { return o.report.packages[name].current })
	// An update of an rpm kernel package leaves the old version installed beside it.
	if reported && (o.report.newer || fam == "rpm" && o.several[r.Package]) {
		if reached(current, r.Fixed) || r.Status == statusFixable && reached(rep.current, r.Candidate) {
			return false
		}
	}
	if o.report.newer && current != "" {
		r.Installed = current
	}
	if reported && o.report.newer || reached(rep.available, r.Candidate) || r.Candidate == "" && !reached(p.Version, rep.available) {
		r.Candidate = rep.available
	}
	offered := o.scheme.comparable(p, r.Candidate, func(name string) string { return o.report.packages[name].available })
	if offered == "" && r.Candidate == before {
		offered = r.offered
	}
	r.decide(fam, offered)
	switch {
	case r.Status != statusNotOffered:
	case wasFixable && reached(r.Candidate, before):
		r.Status = statusFixable
	case r.Candidate != "" && offered == "", r.Candidate == "" && !reported && !o.listed:
		r.Status = statusUnknown
	}
	return true
}

func (o *offers) applyKernel(r *vulnRow, fam string, reached func(v, want string) bool) bool {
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
		if reached(running, r.Fixed) {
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
		if r.Status != statusUnconfirmed {
			r.Status = statusNoFix
		}
	case offered != "" && compareVersions(family, offered, r.Fixed) >= 0:
		r.Status = statusFixable
	default:
		r.Status = statusNotOffered
	}
}
