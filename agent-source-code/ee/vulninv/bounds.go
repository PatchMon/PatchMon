package vulninv

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// The caps match the server's inventory validation; an inventory over them is rejected whole.
const (
	maxPackages         = 50000
	maxPendingFixes     = 20000
	maxCVEsPerFix       = 5000
	maxCVEsTotal        = 40000
	maxUnmanaged        = 2000
	maxPURLsTotal       = 20000
	maxListening        = 20000
	maxUsers            = 20000
	maxWebsites         = 5000
	maxNamesPerWebsite  = 100
	maxFirewallRules    = 20000
	maxCollectorErrors  = 200
	maxKernelsInstalled = 100
	maxKernelFixes      = 500
	maxShortField       = 512
	maxLongField        = 1024
)

var cveIDRe = regexp.MustCompile(`^CVE-\d{4}-\d{4,7}$`)

// KernelSourcesFirst moves kernel source packages to the front, keeping the order otherwise.
func KernelSourcesFirst(sources []string) []string {
	out := make([]string, 0, len(sources))
	for _, s := range sources {
		if kernelSource(s) {
			out = append(out, s)
		}
	}
	for _, s := range sources {
		if !kernelSource(s) {
			out = append(out, s)
		}
	}
	return out
}

func kernelSource(src string) bool {
	switch src {
	case "linux-base", "linux-firmware", "linux-atm", "linux-sysctl-defaults":
		return false
	}
	return src == "linux" || strings.HasPrefix(src, "linux-")
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

func capSlice[T any](s []T, n int, name string, notes *[]string) []T {
	if len(s) > n {
		*notes = append(*notes, fmt.Sprintf("%s %d>%d", name, len(s), n))
		return s[:n]
	}
	return s
}

// Bound applies the server's limits, so an oversized host still uploads a usable inventory.
func (inv *Inventory) Bound() {
	var notes []string
	clipped := 0
	sh := func(p *string) {
		if len(*p) > maxShortField {
			*p = clip(*p, maxShortField)
			clipped++
		}
	}
	lg := func(p *string) {
		if len(*p) > maxLongField {
			*p = clip(*p, maxLongField)
			clipped++
		}
	}
	inv.CollectedAt = clip(inv.CollectedAt, 64)
	for _, p := range []*string{&inv.AgentVersion, &inv.OS.ID, &inv.OS.VersionID, &inv.OS.Codename, &inv.OS.Family, &inv.Kernel.Running} {
		sh(p)
	}
	inv.Kernel.Installed = capSlice(inv.Kernel.Installed, maxKernelsInstalled, "kernels", &notes)
	for i := range inv.Kernel.Installed {
		sh(&inv.Kernel.Installed[i])
	}
	sh(&inv.Kernel.RunningVersion)
	inv.Kernel.Fixes = capSlice(inv.Kernel.Fixes, maxKernelFixes, "kernel fixes", &notes)
	room := maxCVEsPerFix
	for i := range inv.Kernel.Fixes {
		f := &inv.Kernel.Fixes[i]
		sh(&f.Version)
		f.CVEs = capSlice(f.CVEs, room, "kernel CVEs", &notes)
		room -= len(f.CVEs)
	}
	inv.Packages = capSlice(inv.Packages, maxPackages, "packages", &notes)
	for i := range inv.Packages {
		p := &inv.Packages[i]
		for _, f := range []*string{&p.Name, &p.Version, &p.Source, &p.SourceVersion, &p.Arch} {
			sh(f)
		}
		lg(&p.PURL)
		lg(&p.CPE)
	}
	inv.PendingFixCVEs = capSlice(inv.PendingFixCVEs, maxPendingFixes, "pending fixes", &notes)
	total, dropped := 0, 0
	for i := range inv.PendingFixCVEs {
		p := &inv.PendingFixCVEs[i]
		for _, f := range []*string{&p.Package, &p.CandidateVersion, &p.Source} {
			sh(f)
		}
		keep := p.CVEs[:0]
		for _, c := range p.CVEs {
			if !cveIDRe.MatchString(c) || len(keep) >= maxCVEsPerFix || total >= maxCVEsTotal {
				dropped++
				continue
			}
			keep = append(keep, c)
			total++
		}
		p.CVEs = keep
	}
	if dropped > 0 {
		notes = append(notes, fmt.Sprintf("%d CVE ids dropped", dropped))
	}
	inv.Unmanaged = capSlice(inv.Unmanaged, maxUnmanaged, "unmanaged", &notes)
	purls := 0
	for i := range inv.Unmanaged {
		u := &inv.Unmanaged[i]
		for _, f := range []*string{&u.Path, &u.Process, &u.User, &u.SHA256, &u.Kind, &u.Version} {
			sh(f)
		}
		lg(&u.CPE)
		if room := maxPURLsTotal - purls; len(u.PURLs) > room {
			notes = append(notes, fmt.Sprintf("purls of %s %d>%d", u.Path, len(u.PURLs), room))
			u.PURLs = u.PURLs[:room]
		}
		purls += len(u.PURLs)
		for j := range u.PURLs {
			lg(&u.PURLs[j])
		}
	}
	inv.Listening = capSlice(inv.Listening, maxListening, "listening", &notes)
	for i := range inv.Listening {
		l := &inv.Listening[i]
		for _, f := range []*string{&l.Proto, &l.Address, &l.Process, &l.Package} {
			sh(f)
		}
	}
	sh(&inv.Firewall.Backend)
	sh(&inv.Firewall.DefaultInbound)
	inv.Firewall.Rules = capSlice(inv.Firewall.Rules, maxFirewallRules, "firewall rules", &notes)
	for i := range inv.Firewall.Rules {
		r := &inv.Firewall.Rules[i]
		lg(&r.Raw)
		for _, f := range []*string{&r.Port, &r.Action, &r.Source} {
			sh(f)
		}
	}
	inv.Users = capSlice(inv.Users, maxUsers, "users", &notes)
	for i := range inv.Users {
		u := &inv.Users[i]
		for _, f := range []*string{&u.Name, &u.Shell, &u.Password} {
			sh(f)
		}
		if u.LastLogin != nil {
			v := clip(*u.LastLogin, 64)
			u.LastLogin = &v
		}
	}
	inv.Websites = capSlice(inv.Websites, maxWebsites, "websites", &notes)
	for i := range inv.Websites {
		w := &inv.Websites[i]
		for _, f := range []*string{&w.Server, &w.ServerVersion, &w.Root, &w.ConfigFile} {
			sh(f)
		}
		w.ServerNames = capSlice(w.ServerNames, maxNamesPerWebsite, "server names", &notes)
		w.Listen = capSlice(w.Listen, maxNamesPerWebsite, "listen", &notes)
		for j := range w.ServerNames {
			sh(&w.ServerNames[j])
		}
		for j := range w.Listen {
			sh(&w.Listen[j])
		}
		if w.TLS != nil {
			for _, f := range []*string{&w.TLS.CertPath, &w.TLS.NotAfter, &w.TLS.Issuer} {
				sh(f)
			}
		}
	}
	inv.CollectorErrors = capSlice(inv.CollectorErrors, maxCollectorErrors-1, "collector errors", &notes)
	for i := range inv.CollectorErrors {
		e := &inv.CollectorErrors[i]
		sh(&e.Collector)
		lg(&e.Error)
	}
	if clipped > 0 {
		notes = append(notes, fmt.Sprintf("%d fields truncated", clipped))
	}
	if len(notes) > 0 {
		inv.CollectorErrors = append(inv.CollectorErrors, CollectorError{Collector: "bounds", Error: clip(strings.Join(notes, "; "), maxLongField)})
	}
}
