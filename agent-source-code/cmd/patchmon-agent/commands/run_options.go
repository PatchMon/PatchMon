package commands

import (
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"

	"patchmon-agent/internal/privileged"
)

// capabilityPatchRunOptions tells the server this agent applies run_options on run_patch.
const capabilityPatchRunOptions = "patch-run-options"

// minAptLockTimeout is the first apt release with DPkg::Lock::Timeout.
const minAptLockTimeout = "1.9.11"

// runOptions are the package manager options a host policy sends with a patch run.
type runOptions struct {
	Autoremove         bool `json:"autoremove"`
	Purge              bool `json:"purge"`
	CleanCache         bool `json:"clean_cache"`
	AptLockWaitSeconds *int `json:"apt_lock_wait_seconds"`
}

func (o *runOptions) apply(req *privileged.Request) {
	if o == nil {
		return
	}
	req.Autoremove, req.Purge, req.CleanCache = o.Autoremove, o.Purge, o.CleanCache
	if o.AptLockWaitSeconds != nil {
		req.AptLockWaitSeconds = min(max(*o.AptLockWaitSeconds, 0), privileged.MaxAptLockWaitSeconds)
	}
}

// cleanupStep is one command run after a successful patch. A step with list runs first to find the
// packages to remove, and remove builds the removal from them.
type cleanupStep struct {
	label    string
	bin      string
	args     []string
	simulate bool
	announce bool
	list     func(output string) []string
	remove   func(names []string) []string
	// dryRemove prints the removal a list step found instead of running it.
	dryRemove bool
}

func runOptionsNote(msg string) string {
	return "\n[run options] " + msg + "\n"
}

// cleanupPlan lists the cleanup steps req asks for on manager, and notes for options that do nothing there.
func cleanupPlan(manager, bin string, req *privileged.Request, lockArgs []string) ([]cleanupStep, []string) {
	var steps []cleanupStep
	var notes []string
	dry := req.DryRun
	noop := func(option, why string) {
		notes = append(notes, fmt.Sprintf("%s does nothing on %s: %s.", option, manager, why))
	}
	if req.AptLockWaitSeconds > 0 && manager != "apt" {
		noop("apt_lock_wait_seconds", "it applies only to apt")
	}
	switch manager {
	case "apt":
		if req.Autoremove {
			args := []string{"autoremove", "-y"}
			if dry {
				args = []string{"-s", "autoremove"}
			}
			if req.Purge {
				args = append(args, "--purge")
			}
			steps = append(steps, cleanupStep{label: "apt-get autoremove", bin: "apt-get", args: append(append([]string{}, lockArgs...), args...)})
		} else if req.Purge {
			noop("purge", "it only applies to packages autoremove removes, and autoremove is off")
		}
		if req.CleanCache {
			steps = append(steps, cleanupStep{label: "apt-get clean", bin: "apt-get", args: append(append([]string{}, lockArgs...), "clean"), announce: dry})
		}
	case "dnf", "yum":
		if req.Autoremove {
			step := cleanupStep{label: bin + " autoremove", bin: bin, args: []string{"autoremove", "-y"}}
			if dry {
				step.args, step.simulate = []string{"autoremove", "--assumeno"}, true
			}
			steps = append(steps, step)
		}
		if req.Purge {
			noop("purge", "RPM removes configuration files that were not changed and keeps changed ones as .rpmsave")
		}
		if req.CleanCache {
			steps = append(steps, cleanupStep{label: bin + " clean all", bin: bin, args: []string{"clean", "all"}, announce: dry})
		}
	case "zypper":
		if req.Autoremove {
			steps = append(steps, cleanupStep{label: "zypper packages --unneeded", bin: "zypper", args: []string{"--non-interactive", "--no-refresh", "packages", "--unneeded"},
				list: parseZypperUnneeded, dryRemove: dry, remove: func(names []string) []string {
					return append([]string{"--non-interactive", "--no-refresh", "remove"}, names...)
				}})
		}
		if req.Purge {
			noop("purge", "RPM removes configuration files that were not changed and keeps changed ones as .rpmsave")
		}
		if req.CleanCache {
			steps = append(steps, cleanupStep{label: "zypper clean", bin: "zypper", args: []string{"--non-interactive", "clean"}, announce: dry})
		}
	case "apk":
		if req.Autoremove {
			noop("autoremove", "apk removes packages nothing depends on itself")
		}
		if req.Purge {
			noop("purge", "apk has no separate purge")
		}
		if req.CleanCache {
			steps = append(steps, cleanupStep{label: "apk cache clean", bin: "apk", args: []string{"cache", "clean"}, announce: dry})
		}
	case "pacman":
		if req.Autoremove {
			steps = append(steps, cleanupStep{label: "pacman -Qdtq", bin: "pacman", args: []string{"-Qdtq"},
				list: parseLines, dryRemove: dry, remove: func(names []string) []string {
					return append([]string{"-Rns", "--noconfirm"}, names...)
				}})
		}
		if req.Purge {
			noop("purge", "pacman -Rns already removes the packages' configuration files")
		}
		if req.CleanCache {
			steps = append(steps, cleanupStep{label: "pacman -Sc", bin: "pacman", args: []string{"-Sc", "--noconfirm"}, announce: dry})
		}
	case "pkg":
		if req.Autoremove {
			step := cleanupStep{label: "pkg autoremove", bin: bin, args: []string{"autoremove", "-y"}}
			if dry {
				step.args, step.simulate = []string{"autoremove", "-n"}, true
			}
			steps = append(steps, step)
		}
		if req.Purge {
			noop("purge", "pkg has no separate purge")
		}
		if req.CleanCache {
			step := cleanupStep{label: "pkg clean", bin: bin, args: []string{"clean", "-y"}}
			if dry {
				step.args, step.simulate = []string{"clean", "-n"}, true
			}
			steps = append(steps, step)
		}
	default:
		if req.WantsCleanup() {
			noop("package cleanup", "it is not supported for this package manager")
		}
	}
	return steps, notes
}

func parseLines(output string) []string {
	var out []string
	for line := range strings.Lines(output) {
		if f := strings.TrimSpace(line); f != "" && !strings.ContainsAny(f, " \t") {
			out = append(out, f)
		}
	}
	return out
}

// parseZypperUnneeded reads the Name column of zypper packages --unneeded.
func parseZypperUnneeded(output string) []string {
	var out []string
	nameCol := -1
	for line := range strings.Lines(output) {
		cols := strings.Split(line, "|")
		if len(cols) < 3 {
			continue
		}
		for i := range cols {
			cols[i] = strings.TrimSpace(cols[i])
		}
		if nameCol < 0 {
			for i, c := range cols {
				if c == "Name" {
					nameCol = i
				}
			}
			continue
		}
		if nameCol < len(cols) && cols[nameCol] != "" && !strings.ContainsAny(cols[nameCol], " \t") && !strings.HasPrefix(cols[nameCol], "-") {
			out = append(out, cols[nameCol])
		}
	}
	return out
}

// cleanupRefusal is why the host policy refuses req's cleanup options, or empty. The helper decides
// for its requests; an agent running a request itself enforces policy.yaml only when the file exists.
func cleanupRefusal(req *privileged.Request, grant privileged.Grant) string {
	if !req.WantsCleanup() {
		return ""
	}
	if grant.PolicyPath != "" {
		return grant.CleanupRefusal
	}
	pol, _ := loadHostPolicy()
	if !pol.FromFile {
		return ""
	}
	if err := pol.CheckCleanup(); err != nil {
		return err.Error()
	}
	return ""
}

// runCleanup runs the cleanup steps after a successful patch. A failed step is reported and does not
// fail the run, whose packages are already updated.
func runCleanup(ctx context.Context, sink patchSink, env []string, steps []cleanupStep) {
	for _, st := range steps {
		if ctx.Err() != nil {
			return
		}
		if st.announce {
			sink.WriteString(runOptionsNote("dry run: would run " + strings.TrimSpace(strings.TrimPrefix(formatCmd(st.bin, st.args...), "$ "))))
			continue
		}
		sink.WriteString(formatCmd(st.bin, st.args...))
		sink.Flush()
		out, err := runStreamingPatchStep(ctx, sink, env, st.bin, st.args...)
		if st.list == nil {
			if err != nil && (!st.simulate || !isDryRunExit1Success(err, out)) {
				sink.WriteString(runOptionsNote(fmt.Sprintf("%s failed: %v. The patch run itself succeeded.", st.label, err)))
			}
			continue
		}
		names := st.list(out)
		if err != nil && len(names) > 0 {
			sink.WriteString(runOptionsNote(fmt.Sprintf("%s failed: %v. The patch run itself succeeded.", st.label, err)))
			continue
		}
		if len(names) == 0 {
			sink.WriteString(runOptionsNote("no unused packages to remove"))
			continue
		}
		args := st.remove(names)
		if st.dryRemove {
			sink.WriteString(runOptionsNote("dry run: would run " + strings.TrimSpace(strings.TrimPrefix(formatCmd(st.bin, args...), "$ "))))
			continue
		}
		sink.WriteString(formatCmd(st.bin, args...))
		sink.Flush()
		if _, err := runStreamingPatchStep(ctx, sink, env, st.bin, args...); err != nil {
			sink.WriteString(runOptionsNote(fmt.Sprintf("removing unused packages failed: %v. The patch run itself succeeded.", err)))
		}
	}
}

// aptLockArgs returns the option that makes apt wait for the dpkg lock, or a note when this apt is too old.
func aptLockArgs(seconds int, aptVersion string) ([]string, string) {
	if seconds <= 0 {
		return nil, ""
	}
	if !versionAtLeast(aptVersion, minAptLockTimeout) {
		return nil, fmt.Sprintf("apt_lock_wait_seconds needs apt %s or later; this host has apt %s, so apt does not wait for the lock.", minAptLockTimeout, orUnknown(aptVersion))
	}
	return []string{"-o", "DPkg::Lock::Timeout=" + strconv.Itoa(seconds)}, ""
}

func orUnknown(s string) string {
	if s == "" {
		return "of an unknown version"
	}
	return s
}

// installedAptVersion reads the version from apt-get --version, e.g. "apt 2.4.11 (amd64)".
func installedAptVersion(ctx context.Context) string {
	out, err := exec.CommandContext(ctx, "apt-get", "--version").Output()
	if err != nil {
		return ""
	}
	return parseAptVersion(string(out))
}

func parseAptVersion(out string) string {
	line, _, _ := strings.Cut(out, "\n")
	f := strings.Fields(line)
	if len(f) < 2 || f[0] != "apt" {
		return ""
	}
	return f[1]
}

// versionAtLeast compares dotted numeric versions, ignoring any suffix after the numbers.
func versionAtLeast(have, want string) bool {
	if have == "" {
		return false
	}
	h, w := numericParts(have), numericParts(want)
	for i := range max(len(h), len(w)) {
		a, b := 0, 0
		if i < len(h) {
			a = h[i]
		}
		if i < len(w) {
			b = w[i]
		}
		if a != b {
			return a > b
		}
	}
	return true
}

func numericParts(v string) []int {
	var out []int
	for p := range strings.SplitSeq(v, ".") {
		end := 0
		for end < len(p) && p[end] >= '0' && p[end] <= '9' {
			end++
		}
		if end == 0 {
			break
		}
		n, _ := strconv.Atoi(p[:end])
		out = append(out, n)
		if end < len(p) {
			break
		}
	}
	return out
}
