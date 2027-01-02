package commands

import (
	"context"
	"errors"
	"slices"
	"strings"

	"patchmon-agent/internal/packages"
)

var (
	dnfLocalLocks = packages.DNFLocalLocks
	dnfIsDNF5     = packages.DNFIsDNF5
)

// dnfSkipIO is what dnfPatchAllSkip needs from a patch run, kept narrow so tests can fake dnf.
type dnfSkipIO struct {
	bin      string
	security bool
	dnf5     bool
	locks    func(bin string) bool
	show     func(args ...string)
	plan     func(args ...string) (string, error)
	note     func(msg string)
}

// dnfPatchAllSkip returns a skip flag only when the upgrade resolves with every lock and
// exclude set aside, so the flag can never hide a broken repository.
func dnfPatchAllSkip(io dnfSkipIO) string {
	if io.dnf5 || !io.locks(io.bin) {
		return ""
	}
	io.note("This host has " + io.bin + " version locks or excludes. Checking that the upgrade can be planned with them set aside:")
	var out string
	var err error
	for _, excludes := range []string{"--disableexcludes=main", "--disableexcludes=all"} {
		args := []string{"upgrade", "--assumeno"}
		if io.security {
			args = append(args, "--security")
		}
		args = append(args, "--disableplugin=versionlock", excludes)
		io.show(args...)
		out, err = io.plan(args...)
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return ""
		}
		if err == nil || isDryRunExit1Success(err, out) {
			io.note("It can, so Patch all skips what the locks and excludes hold back and installs the rest.")
			if io.bin == "yum" {
				return "--skip-broken"
			}
			return "--nobest"
		}
	}
	msg := "The upgrade could not be planned with the locks and excludes set aside, so the run goes ahead as normal."
	if line := firstDNFErrorLine(out); line != "" {
		msg += " " + io.bin + " said: " + line
	}
	io.note(msg)
	return ""
}

func firstDNFErrorLine(out string) string {
	found := ""
	for line := range strings.Lines(out) {
		l := strings.TrimSpace(line)
		if found != "" {
			if strings.HasPrefix(l, "- ") {
				found += " " + l
			}
			break
		}
		if strings.HasPrefix(l, "Problem") || (strings.HasPrefix(l, "Error:") && len(l) > len("Error:")) {
			found = l
		}
	}
	if len(found) > 300 {
		found = strings.ToValidUTF8(found[:300], "") + "..."
	}
	return found
}

var dnfSkipSections = map[string]bool{
	"Skipping packages with conflicts:":           true,
	"Skipping packages with broken dependencies:": true,
	"Skipped (dependency problems):":              true,
}

// dnfSkippedPackages returns the packages a dnf4 --nobest or yum --skip-broken run
// listed in its transaction table as skipped.
func dnfSkippedPackages(output string) []string {
	var out []string
	add := func(name string) {
		if !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	in := false
	wrapped := ""
	for line := range strings.Lines(output) {
		line = strings.TrimRight(line, "\r\n")
		f := strings.Fields(line)
		pending := wrapped
		wrapped = ""
		switch {
		case dnfSkipSections[line]:
			in = true
		case !in, strings.HasPrefix(line, "("):
		case !strings.HasPrefix(line, " "):
			in = false
		case strings.HasPrefix(line, "  "):
			if pending != "" && len(f) >= 2 && packages.IsRPMArch(f[0]) {
				add(pending)
			}
		case len(f) == 1:
			wrapped = f[0]
		case len(f) >= 2 && packages.IsRPMArch(f[1]):
			add(f[0])
		}
	}
	return out
}

func noteDNFSkipped(sink patchSink, output string, dryRun bool) {
	skipped := dnfSkippedPackages(output)
	if len(skipped) == 0 {
		return
	}
	verb := "Not updated"
	if dryRun {
		verb = "Would not be updated"
	}
	sink.WriteString("[patchmon] " + verb + ", held back by a local version lock or exclude: " + strings.Join(skipped, ", ") + "\n")
	sink.Flush()
}
