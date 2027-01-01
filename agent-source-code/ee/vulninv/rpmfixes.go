package vulninv

import (
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"slices"
	"strings"

	"patchmon-agent/internal/packages"
)

// checkUpdateFound is the exit code of check-update when there are updates.
const checkUpdateFound = 100

var rpmVersionRe = regexp.MustCompile(`^(\d+:)?[^-:\s]+-[^-:\s]+$`)

// rpmPendingFixes lists the updates the host's repositories offer, each with the CVEs their advisories name. runner runs dnf or yum.
func rpmPendingFixes(runner func(args ...string) (string, error)) ([]PendingFix, error) {
	run := func(args ...string) (string, error) {
		out, err := runner(args...)
		if first := strings.ToLower(strings.TrimSpace(out)); err == nil && strings.HasPrefix(first, "usage:") {
			err = fmt.Errorf("%s: the package manager only printed its usage", strings.Join(args, " "))
		}
		return out, err
	}
	out, err := run("-q", "check-update")
	var exit *exec.ExitError
	if err != nil && (!errors.As(err, &exit) || exit.ExitCode() != checkUpdateFound) {
		return nil, err
	}
	offered := ParseCheckUpdate(out)
	if len(offered) == 0 {
		return nil, nil
	}
	cves, err := advisoryCVEs(run, offered)
	names := make([]string, 0, len(offered))
	for name := range offered {
		names = append(names, name)
	}
	slices.Sort(names)
	fixes := make([]PendingFix, 0, len(names))
	for _, name := range names {
		f := PendingFix{Package: name, CandidateVersion: offered[name], CVEs: []string{}, Source: "unchecked"}
		if err == nil {
			f.Source = "updateinfo"
		}
		if len(cves[name]) > 0 {
			f.CVEs = cves[name]
		}
		fixes = append(fixes, f)
	}
	return fixes, err
}

func advisoryCVEs(run func(args ...string) (string, error), offered map[string]string) (map[string][]string, error) {
	version, err := run("--version")
	if err != nil {
		return nil, err
	}
	dnf5 := strings.Contains(version, "dnf5")
	var cves map[string][]string
	if dnf5 {
		out, err := run("-q", "advisory", "info", "--updates", "--security")
		if err != nil {
			return nil, err
		}
		cves = ParseAdvisoryInfo(out, offered)
	} else {
		// An unknown option prints the usage on stdout, so output alone does not mean success.
		out, err := run("-q", "updateinfo", "list", "cves")
		if err != nil {
			return nil, err
		}
		cves = ParseUpdateinfoCVEs(out, offered)
	}
	if len(cves) > 0 {
		return cves, nil
	}
	list := []string{"-q", "updateinfo", "list"}
	if dnf5 {
		list = []string{"-q", "advisory", "list"}
	}
	out, err := run(list...)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(out) == "" {
		return nil, fmt.Errorf("the repositories publish no advisories for the %d pending updates, so their CVEs are unknown", len(offered))
	}
	return nil, nil
}

// ParseCheckUpdate reads the packages and versions that `dnf check-update` or `yum check-update` offers.
func ParseCheckUpdate(out string) map[string]string {
	offered := map[string]string{}
	name := ""
	for line := range strings.Lines(out) {
		if strings.HasPrefix(strings.ToLower(line), "obsoleting packages") {
			break
		}
		f := strings.Fields(line)
		wrapped := line[0] == ' ' || line[0] == '\t'
		if !wrapped {
			name = ""
			if len(f) == 0 {
				continue
			}
			i := strings.LastIndexByte(f[0], '.')
			if i <= 0 || !packages.IsRPMArch(f[0][i+1:]) {
				continue
			}
			name, f = f[0][:i], f[1:]
		}
		if name == "" || len(f) < 2 || !rpmVersionRe.MatchString(f[0]) {
			continue
		}
		if offered[name] == "" || packages.CompareRPMVersions(f[0], offered[name]) > 0 {
			offered[name] = f[0]
		}
		name = ""
	}
	return offered
}

// ParseUpdateinfoCVEs reads `updateinfo list cves` of dnf 4 and yum: the CVEs by package, without those whose fix is newer than the offered version.
func ParseUpdateinfoCVEs(out string, offered map[string]string) map[string][]string {
	found := map[string][]string{}
	for line := range strings.Lines(out) {
		f := strings.Fields(line)
		if len(f) < 3 || !cveRe.MatchString(f[0]) {
			continue
		}
		name, evr := SplitNEVRA(f[len(f)-1])
		noteCVE(found, offered, name, evr, f[0])
	}
	return sortedCVEs(found)
}

// ParseAdvisoryInfo reads `advisory info` of dnf 5, which names CVEs only in the references of an advisory.
func ParseAdvisoryInfo(out string, offered map[string]string) map[string][]string {
	found := map[string][]string{}
	var ids []string
	section := ""
	for line := range strings.Lines(out) {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		if k := strings.TrimSpace(key); k != "" {
			section = k
			if k == "Name" {
				ids = nil
			}
		}
		indented := strings.HasPrefix(key, " ")
		switch {
		case indented && (section == "Title" || section == "Id"):
			ids = append(ids, cveRe.FindAllString(value, -1)...)
		case indented && section == "Packages":
			name, evr := SplitNEVRA(value)
			for _, id := range ids {
				noteCVE(found, offered, name, evr, id)
			}
		}
	}
	return sortedCVEs(found)
}

func noteCVE(found map[string][]string, offered map[string]string, name, evr, id string) {
	if v := offered[name]; v != "" && packages.CompareRPMVersions(evr, v) <= 0 {
		found[name] = append(found[name], id)
	}
}

func sortedCVEs(found map[string][]string) map[string][]string {
	for name, ids := range found {
		slices.Sort(ids)
		found[name] = slices.Compact(ids)
	}
	return found
}
