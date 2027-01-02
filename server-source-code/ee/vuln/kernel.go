package vuln

import (
	"cmp"
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
)

// Debian and Ubuntu install every kernel beside the others. Only the kernel that runs closes a CVE: what is installed or on offer decides
// which state an open one shows. Versions say something about each other only within one line of kernels.

var (
	kernelImageName = regexp.MustCompile(`^linux-image-(?:unsigned-)?(\d+\.\d+\.\d+.*)$`)
	kernelABI       = regexp.MustCompile(`^(\d+\.\d+\.\d+-\d+)\.\d`)
	abiOnly         = regexp.MustCompile(`^\d+\.\d+\.\d+-\d+$`)
	kernelWrapper   = regexp.MustCompile(`^linux-(?:signed|meta|restricted-signatures)(-|$)`)
	// signedKernel is the source of a signed kernel image in Debian: linux-signed-amd64, or linux-signed-6.1-arm64 for a kernel of a later release.
	signedKernel = regexp.MustCompile(`^linux-signed(-\d+\.\d+)?-(amd64|arm64|i386)$`)
	// releaseKind is the end of a release name that is not its version, such as -generic or -cloud-amd64.
	releaseKind      = regexp.MustCompile(`-[a-z][^.+~]*$`)
	kernelSourceName = regexp.MustCompile(`^linux(-\d+\.\d+)?$`)
)

// kernelLine is a series of kernels from one source, such as linux-hwe-6.8 6.8. Versions of another epoch are of another line: Raspberry Pi OS
// builds its kernels from a source linux too, and all of them would be above Debian's.
type kernelLine struct{ source, series, epoch string }

// lineOf returns the line of a kernel image or meta package from its source and version.
func lineOf(source, version string) kernelLine {
	if m := signedKernel.FindStringSubmatch(source); m != nil {
		source = "linux" + m[1]
	} else {
		source = kernelWrapper.ReplaceAllString(source, "linux$1")
	}
	return kernelLine{source, series(version), kernelEpoch(version)}
}

func kernelEpoch(version string) string {
	epoch, _, _ := dpkgSplit(version)
	return strings.TrimLeft(epoch, "0")
}

// rowLine is the line of the kernel that a stored row is about, or false when the row does not tell.
func rowLine(r *vulnRow) (kernelLine, bool) {
	return lineOf(r.SourcePkg, r.Installed), r.Installed != "" && strings.HasPrefix(r.SourcePkg, "linux") && r.SourcePkg != r.Package
}

// series is the 5.15 of 5.15.0-217.227.
func series(version string) string {
	if _, v, ok := strings.Cut(version, ":"); ok {
		version = v
	}
	parts := strings.SplitN(version, ".", 3)
	return strings.Join(parts[:min(len(parts), 2)], ".")
}

// kernelImage returns the release name that the kernel of an image package runs under.
func kernelImage(name string) (release string, ok bool) {
	m := kernelImageName.FindStringSubmatch(name)
	if m == nil || strings.HasSuffix(name, "-dbg") {
		return "", false
	}
	return strings.TrimSuffix(m[1], "-unsigned"), true
}

func imagePackages(release string) []string {
	return []string{"linux-image-" + release, "linux-image-unsigned-" + release, "linux-image-" + release + "-unsigned"}
}

// unsignedKernel turns the version of Debian's source of signed kernels (6.1.140+1) into that of its packages (6.1.140-1).
func unsignedKernel(v string) string {
	if strings.Contains(v, "-") {
		return v
	}
	return strings.Replace(v, "+", "-", 1)
}

// metaABI is the kernel that a version of a meta package installs. Ubuntu's end in an upload number of their own (5.15.0.217.182 installs
// 5.15.0-217.227), so only the ABI (5.15.0-217) is known.
func metaABI(v string) string {
	return kernelABIOf(metaKernelVersion(v))
}

// kernelReaches is whether kernel v is at or above fixed. Where one of them is only an ABI, the ABIs are compared.
func kernelReaches(v, fixed string) bool {
	if v == "" || fixed == "" || kernelEpoch(v) != kernelEpoch(fixed) {
		return false
	}
	if abiOnly.MatchString(v) != abiOnly.MatchString(fixed) {
		v, fixed = kernelABIOf(v), kernelABIOf(fixed)
	}
	return dpkgCompare(v, fixed) >= 0
}

func kernelABIOf(v string) string {
	if m := kernelABI.FindStringSubmatch(v); m != nil {
		return m[1]
	}
	return v
}

// kernels is what a Debian or Ubuntu host runs, has installed and is offered.
type kernels struct {
	release string
	// version is that of the kernel that runs, or "" when nothing proves it.
	version string
	line    kernelLine
	// image is the package of the kernel that runs, source its source.
	image, source string
	// installed is the newest kernel of the line that runs, offered the one its update brings, shown that as the package manager names it.
	installed, offered, shown string
	// nextInstalled and nextOffered are kernels of a newer series from the meta package that the line that runs came with. They never close a CVE.
	nextInstalled, nextOffered, nextShown string
	// left is whether only kernels of other lines are updated.
	left bool
}

// priorKernel is the kernel that ran at the last scan that stored CVEs of it.
type priorKernel struct {
	release, version, source string
	seen                     time.Time
}

func newKernels(o *offers, inv *Inventory, prior priorKernel) kernels {
	report := o.report
	k := kernels{release: inv.Kernel.Running}
	// A package report proves a restart by another release name or by a boot after the last look.
	restarted := report.booted.After(report.inventory) || report.newer && report.running != "" && report.running != k.release
	if restarted {
		k.release = cmp.Or(report.running, k.release)
	}
	if k.release == "" {
		return k
	}
	current := func(name string) string {
		if report.newer && len(report.packages) > 0 {
			return report.packages[name].current
		}
		if len(o.packages) > 0 {
			return o.packages[name].Version
		}
		return report.packages[name].current
	}
	for _, name := range imagePackages(k.release) {
		if v := current(name); v != "" && k.image == "" {
			k.image, k.version = name, v
		}
	}
	sameBoot := prior.release == k.release && !report.booted.After(prior.seen)
	switch {
	case !restarted && inv.Kernel.RunningVersion != "":
		k.version = inv.Kernel.RunningVersion
	case sameBoot && prior.version != "":
		// An update under the same package name changes what is installed, not what runs.
		k.version = prior.version
	}
	if k.image == "" {
		k.image = imagePackages(k.release)[0]
	}
	switch {
	case o.packages[k.image].Source != "":
		k.source = o.packages[k.image].Source
	case prior.release == k.release && prior.source != "":
		k.source = prior.source
	case releaseKind.FindString(k.release) == releaseKind.FindString(inv.Kernel.Running):
		// Only the package report knows this kernel yet. It is of the line before when its name ends alike.
		for _, name := range imagePackages(inv.Kernel.Running) {
			k.source = cmp.Or(k.source, o.packages[name].Source)
		}
	}
	if !strings.HasPrefix(k.source, "linux") {
		// Without its line, nothing says which fixes the kernel has.
		k.version, k.source = "", k.image
	}
	k.line = lineOf(k.source, k.version)
	k.look(o, current)
	return k
}

// look finds what is installed and offered in the line that runs.
func (k *kernels) look(o *offers, current func(name string) string) {
	names := map[string]bool{}
	for name := range o.report.packages {
		names[name] = true
	}
	for name := range o.packages {
		names[name] = true
	}
	kept, newer, followed := false, false, ""
	for name := range names {
		// A package that only the package report knows has no source there, so the series has to do.
		source, version := cmp.Or(o.packages[name].Source, k.source), current(name)
		if _, ok := kernelImage(name); ok && version != "" {
			if lineOf(source, version) == k.line {
				if dpkgCompare(version, k.installed) > 0 {
					k.installed = version
				}
			} else if dpkgCompare(series(version), k.line.series) > 0 {
				newer = true
			}
			continue
		}
		if !debKernelMeta(name) {
			continue
		}
		line := lineOf(source, cmp.Or(o.packages[name].Version, o.report.packages[name].current))
		if line != k.line {
			if version != "" && line.epoch == k.line.epoch && dpkgCompare(series(version), k.line.series) > 0 {
				followed = newerKernel(followed, metaABI(version))
			}
			continue
		}
		if version != "" && series(version) != k.line.series {
			k.nextInstalled = newerKernel(k.nextInstalled, metaABI(version))
			continue
		}
		kept = true
		if o.packages[name].Held {
			continue
		}
		v := cmp.Or(o.report.packages[name].available, o.keptBack(name))
		switch {
		case v == "":
		case series(v) != k.line.series:
			if abi := metaABI(v); k.nextOffered == "" || dpkgCompare(abi, k.nextOffered) > 0 {
				k.nextOffered, k.nextShown = abi, metaKernelVersion(v)
			}
		case k.offered == "" || dpkgCompare(metaABI(v), k.offered) > 0:
			k.offered, k.shown = metaABI(v), metaKernelVersion(v)
		}
	}
	if !kept {
		// No meta package keeps the line that runs, so the host moves to the newer one it has installed.
		k.nextInstalled = newerKernel(k.nextInstalled, followed)
		k.left = newer && k.nextInstalled == ""
	}
}

func newerKernel(a, b string) string {
	if a == "" || b != "" && dpkgCompare(b, a) > 0 {
		return b
	}
	return a
}

// of is whether a stored row is about a kernel of Debian or Ubuntu.
func (k *kernels) of(r *vulnRow) bool {
	_, image := kernelImage(r.Package)
	return image && r.Source == "kernel" || r.Source == "package" && debKernelMeta(r.Package)
}

// apply updates a CVE of a kernel, and returns false when the kernel that runs is proven to have its fix.
func (k *kernels) apply(r *vulnRow) bool {
	if r.Status == statusFixable && (r.Fixed == "" || r.Fixed == r.Candidate) {
		// Earlier releases stored the version of a meta package as if it were that of a kernel.
		r.Fixed = kernelABIOf(r.Candidate)
	}
	r.Fixed = unsignedKernel(r.Fixed)
	if r.Source == "package" {
		r.Fixed = metaABI(r.Fixed)
	}
	line, known := rowLine(r)
	if k.version == "" || known && line != k.line || !known && r.Package != k.image || r.Fixed != "" && kernelEpoch(r.Fixed) != k.line.epoch {
		r.Candidate = ""
		if r.Status != statusUnconfirmed {
			r.Status = statusUnknown
		}
		return true
	}
	if kernelReaches(k.version, r.Fixed) {
		return false
	}
	r.Candidate = k.shown
	if r.Source == "kernel" {
		r.Installed = k.version
	}
	switch {
	case r.Fixed == "":
		if r.Status != statusUnconfirmed {
			r.Status = statusUnknown
		}
	case kernelReaches(k.installed, r.Fixed):
		r.Status = statusRebootRequired
	case kernelReaches(k.offered, r.Fixed):
		r.Status = statusFixable
	case kernelReaches(k.nextInstalled, r.Fixed):
		r.Status = statusRebootRequired
	case kernelReaches(k.nextOffered, r.Fixed):
		r.Status, r.Candidate = statusFixable, k.nextShown
	case k.left:
		r.Status = statusUnknown
	default:
		r.Status = statusNotOffered
	}
	return true
}

// merge adds the earlier rows that a scan did not find. Where it found a CVE without its fix, the earlier fix stays.
func merge(rows, earlier []vulnRow) []vulnRow {
	at := make(map[rowKey]int, len(rows))
	for i, r := range rows {
		at[keyOf(r)] = i
	}
	for _, r := range earlier {
		i, ok := at[keyOf(r)]
		switch {
		case ok && rows[i].Fixed == "" && r.Fixed != "":
			r.Exposed = rows[i].Exposed
			rows[i] = r
		case !ok && len(rows) < maxHostRows:
			at[keyOf(r)] = len(rows)
			rows = append(rows, r)
		}
	}
	return rows
}

// kernelRows are the earlier CVEs of the kernel that are still open: a scan no longer finds those that only the changelog of an update named
// that is installed now. judged is whether the CVE service answered for the kernel that runs, which ends the CVEs of another line.
func (o *offers) kernelRows(earlier []vulnRow, cut map[string]int, judged bool) []vulnRow {
	var out []vulnRow
	k := &o.kernels
	for _, r := range earlier {
		if k.release == "" || !k.of(&r) {
			continue
		}
		_, short := cut[r.Package]
		if r.Fixed == "" && r.Status != statusFixable && (!short || r.Installed != k.version) {
			continue
		}
		line, known := rowLine(&r)
		same := !known && r.Package == k.image || known && line == k.line
		if k.version != "" && known && !same && judged || !k.apply(&r) {
			continue
		}
		if k.version != "" && same {
			r.Package, r.SourcePkg, r.Source, r.Installed = k.image, k.source, "kernel", k.version
		}
		out = append(out, r)
	}
	return out
}

// cutRows are the earlier CVEs of packages whose list the CVE service cut, as far as the installed version does not have their fix.
func (o *offers) cutRows(earlier []vulnRow, cut map[string]int) []vulnRow {
	var out []vulnRow
	for _, r := range earlier {
		_, short := cut[r.Package]
		p, ok := o.packages[r.Package]
		if !short || !ok || o.kernels.of(&r) || r.Source != "package" && r.Source != "kernel" {
			continue
		}
		version := p.Version
		if purlFamily(p.PURL) == "deb" {
			version = cmp.Or(p.SourceVersion, p.Version)
		}
		if r.Installed != version && r.Fixed == "" {
			continue
		}
		r.Installed = version
		if o.closed(&r, p) || !o.apply(&r) {
			continue
		}
		out = append(out, r)
	}
	return out
}

// closed is whether the version in the inventory has the fix of r.
func (o *offers) closed(r *vulnRow, p Package) bool {
	fam := "deb"
	if p.PURL != "" {
		fam = compareFamily(purlFamily(p.PURL))
	}
	return r.Fixed != "" && r.Installed != "" && compareVersions(fam, r.Installed, r.Fixed) >= 0
}

// installedFixes are the CVEs that the installed kernel fixes by its changelog and the running one lacks.
func installedFixes(ctx context.Context, q *db.Queries, inv *Inventory, k *kernels) ([]vulnRow, error) {
	fixed := map[string]string{}
	for _, f := range inv.Kernel.Fixes {
		for _, id := range f.CVEs {
			if fixed[id] == "" || dpkgCompare(f.Version, fixed[id]) > 0 {
				fixed[id] = f.Version
			}
		}
	}
	if len(fixed) == 0 || k.version == "" {
		return nil, nil
	}
	ids := make([]string, 0, len(fixed))
	for id := range fixed {
		ids = append(ids, id)
	}
	known, err := q.ListKnownVulnCveIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	rows := make([]vulnRow, 0, len(known))
	for _, id := range known {
		rows = append(rows, vulnRow{CVE: id, Package: k.image, SourcePkg: k.source, Installed: k.version, Fixed: fixed[id], Source: "kernel", Status: statusRebootRequired})
	}
	return rows, nil
}

// loadPriorKernel reads which kernel ran when its CVEs were stored last.
func loadPriorKernel(ctx context.Context, tx pgx.Tx, hostID string) (priorKernel, error) {
	rows, err := tx.Query(ctx, `SELECT DISTINCT ON (package_name) package_name, installed_version, source_package, last_seen FROM host_vulnerabilities
		WHERE host_id = $1 AND source = 'kernel' AND package_name LIKE 'linux-image-%' ORDER BY package_name, last_seen DESC`, hostID)
	if err != nil {
		return priorKernel{}, err
	}
	var latest, p priorKernel
	var name string
	_, err = pgx.ForEachRow(rows, []any{&name, &p.version, &p.source, &p.seen}, func() error {
		if release, ok := kernelImage(name); ok && (latest.release == "" || p.seen.After(latest.seen)) {
			p.release = release
			latest = p
		}
		return nil
	})
	return latest, err
}

// pickKernelFix is pickFixed for a kernel. A fix of another epoch stays when there is no other, because it cannot be compared.
func pickKernelFix(installed string, fixed []string) string {
	other := ""
	same := make([]string, 0, len(fixed))
	for _, f := range fixed {
		if kernelEpoch(f) == kernelEpoch(installed) {
			same = append(same, f)
		} else {
			other = f
		}
	}
	if len(same) > 0 {
		return pickFixed("deb", installed, same)
	}
	return other
}

// kernelPURL looks a signed kernel of Debian up under the source that Debian's advisories name, and returns false for any other package.
func kernelPURL(purl string) (string, bool) {
	name, version := parsePURL(purl)
	m := signedKernel.FindStringSubmatch(name)
	if m == nil || !strings.HasPrefix(purl, "pkg:deb/debian/") {
		return purl, false
	}
	return withPURLVersion(strings.Replace(purl, "/"+name+"@", "/linux"+m[1]+"@", 1), unsignedKernel(version)), true
}

// debianKernelSource is whether a package is built from a kernel of Debian.
func debianKernelSource(p Package) bool {
	return strings.HasPrefix(p.PURL, "pkg:deb/debian/") && (signedKernel.MatchString(p.Source) || kernelSourceName.MatchString(p.Source))
}
