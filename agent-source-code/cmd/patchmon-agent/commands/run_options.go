package commands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"

	"patchmon-agent/internal/privileged"
)

// Capabilities this agent announces: it applies run_options, and installs the exact package_versions on apt, dnf and yum.
const (
	capabilityPatchRunOptions = "patch-run-options"
	capabilityPinnedVersions  = "patch-pinned-versions"
	// capabilityMacOSConfirmedUpdates tells the server this macOS agent posts confirmed softwareupdate items.
	capabilityMacOSConfirmedUpdates = "macos-confirmed-updates"
)

// minAptLockTimeout is the first apt release with DPkg::Lock::Timeout.
const minAptLockTimeout = "1.9.11"

// apkCacheDir is where apk keeps downloaded packages when a cache is configured.
var apkCacheDir = "/etc/apk/cache"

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

func hasRunOptions(req *privileged.Request) bool {
	return req.WantsCleanup() || req.AptLockWaitSeconds > 0 || len(req.Versions) > 0
}

// pinRefusal is why a run sent with package_versions cannot install exactly those versions here, or empty.
// Such a run is refused rather than run unpinned.
func pinRefusal(req *privileged.Request, versions map[string]string) string {
	if req.Kind != privileged.KindNamed || !privileged.PinsVersions(req.Manager) {
		return "This rollout run must install the exact versions an earlier ring verified, which PatchMon does only for selected packages on apt, dnf and yum; this host uses " + orUnknown(req.Manager) + "."
	}
	for _, n := range req.Packages {
		if v, ok := versions[n]; !ok || !privileged.ValidPinnedVersion(req.Manager, v) {
			return "This rollout run must install the exact versions an earlier ring verified, and the version sent for " + n + " is missing or not valid."
		}
	}
	return ""
}

const helperCannotPin = "the privileged helper on this host is older than the agent and cannot install pinned versions, so this rollout run is refused rather than run without them. Restart the PatchMon service to update the helper, then resume the rollout."

// pinned lists the request's packages with their pinned version joined by sep (apt name=version, dnf
// name-epoch:version-release, with epoch 0 added so the spec cannot match a longer package name).
func pinned(req *privileged.Request, sep string) []string {
	if len(req.Versions) == 0 {
		return req.Packages
	}
	out := make([]string, len(req.Packages))
	for i, n := range req.Packages {
		out[i] = n
		if v, ok := req.Versions[n]; ok {
			if (req.Manager == "dnf" || req.Manager == "yum") && !strings.Contains(v, ":") {
				v = "0:" + v
			}
			out[i] = n + sep + v
		}
	}
	return out
}

// cleanupStep is one command run after a successful patch. A step with list runs first to find the
// packages to remove, and remove builds the removal from them.
type cleanupStep struct {
	label    string
	bin      string
	args     []string
	simulate bool
	announce bool
	list     func(stdout string) []string
	remove   func(entries []string) []string
	// dryRemove prints the removal a list step found instead of running it.
	dryRemove bool
	// noneExit1 means exit status 1 with nothing on stdout is "nothing to remove" (pacman -Qdtq).
	noneExit1 bool
	// needsDir skips the step with a note when this directory does not exist.
	needsDir, missingDir string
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
	purgeAlone := func() {
		if req.Purge && !req.Autoremove {
			noop("purge", "it only applies to packages autoremove removes, and autoremove is off")
		}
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
		}
		purgeAlone()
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
				list: parseZypperUnneeded, dryRemove: dry, remove: func(entries []string) []string {
					return append([]string{"--non-interactive", "--no-refresh", "remove", "--"}, entries...)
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
			steps = append(steps, cleanupStep{label: "apk cache clean", bin: "apk", args: []string{"cache", "clean"}, announce: dry,
				needsDir: apkCacheDir, missingDir: "no package cache configured, so there is nothing to clean"})
		}
	case "pacman":
		if req.Autoremove {
			flag := "-Rs"
			if req.Purge {
				flag = "-Rns"
			}
			steps = append(steps, cleanupStep{label: "pacman -Qdtq", bin: "pacman", args: []string{"-Qdtq"},
				list: func(out string) []string { return validNames("pacman", parseLines(out)) }, dryRemove: dry, noneExit1: true,
				remove: func(names []string) []string {
					return append([]string{flag, "--noconfirm", "--"}, names...)
				}})
		}
		purgeAlone()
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

func validNames(manager string, names []string) []string {
	var out []string
	for _, n := range names {
		if privileged.ValidPackageName(manager, n) {
			out = append(out, n)
		}
	}
	return out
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

var (
	zypperVersionPattern = regexp.MustCompile(`^[A-Za-z0-9._+~^]+(-[A-Za-z0-9._+~^]+)?$`)
	zypperArchPattern    = regexp.MustCompile(`^[A-Za-z0-9_]+$`)
)

// parseZypperUnneeded turns the rows of zypper packages --unneeded into name.arch=version entries, so a
// removal takes exactly the listed version of a multiversion package or one architecture of a library.
func parseZypperUnneeded(output string) []string {
	var out []string
	seen := map[string]bool{}
	nameCol, verCol, archCol := -1, -1, -1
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
				switch c {
				case "Name":
					nameCol = i
				case "Version":
					verCol = i
				case "Arch":
					archCol = i
				}
			}
			if verCol < 0 || archCol < 0 {
				nameCol = -1
			}
			continue
		}
		if max(nameCol, verCol, archCol) >= len(cols) {
			continue
		}
		name, ver, arch := cols[nameCol], cols[verCol], cols[archCol]
		if !privileged.ValidPackageName("zypper", name) || !zypperVersionPattern.MatchString(ver) || !zypperArchPattern.MatchString(arch) {
			continue
		}
		entry := name + "." + arch + "=" + ver
		if !seen[entry] {
			seen[entry] = true
			out = append(out, entry)
		}
	}
	return out
}

// cleanupVerdict is why the host policy refuses req's cleanup options and its purge option, empty when
// allowed. The helper's verdict is in grant; fresh re-reads the policy the helper used. An agent running
// a request itself enforces cleanup only when policy.yaml exists, and purge always.
func cleanupVerdict(req *privileged.Request, grant privileged.Grant, fresh bool) (string, string) {
	if !req.WantsCleanup() {
		return "", ""
	}
	if grant.PolicyPath != "" {
		if !fresh {
			return grant.CleanupRefusal, grant.PurgeRefusal
		}
		pol, _ := privileged.LoadPolicy(grant.PolicyPath)
		return privileged.CleanupVerdict(pol, req, true)
	}
	pol, _ := loadHostPolicy()
	return privileged.CleanupVerdict(pol, req, pol.FromFile)
}

// applyCleanupVerdict drops the options the host policy refuses, with a note in the run output.
func applyCleanupVerdict(req *privileged.Request, grant privileged.Grant, fresh bool, sink patchSink) {
	cleanup, purge := cleanupVerdict(req, grant, fresh)
	switch {
	case cleanup != "":
		sink.WriteString(runOptionsNote("package cleanup skipped: " + cleanup))
		req.DropCleanup()
	case purge != "":
		sink.WriteString(runOptionsNote("purge skipped: " + purge))
		req.Purge = false
	}
}

// runCleanup runs the cleanup steps after a successful patch. A failed step is reported and does not
// fail the run, whose packages are already updated.
func runCleanup(ctx context.Context, sink patchSink, env []string, manager string, steps []cleanupStep) {
	failed := func(what string, err error) {
		sink.WriteString(runOptionsNote(fmt.Sprintf("%s failed: %v. The patch run itself succeeded.", what, err)))
	}
	for _, st := range steps {
		if ctx.Err() != nil {
			return
		}
		if st.needsDir != "" {
			if fi, err := os.Stat(st.needsDir); err != nil || !fi.IsDir() {
				sink.WriteString(runOptionsNote(st.label + " skipped: " + st.missingDir))
				continue
			}
		}
		if st.announce {
			sink.WriteString(runOptionsNote("dry run: would run " + strings.TrimSpace(strings.TrimPrefix(formatCmd(st.bin, st.args...), "$ "))))
			continue
		}
		sink.WriteString(formatCmd(st.bin, st.args...))
		sink.Flush()
		if st.list == nil {
			out, err := runStreamingPatchStep(ctx, sink, env, st.bin, st.args...)
			if err != nil && (!st.simulate || !isDryRunExit1Success(err, out)) {
				failed(st.label, err)
			}
			continue
		}
		stdout, err := runStreamingPatchStepStdout(ctx, sink, env, st.bin, st.args...)
		if err != nil {
			var exitErr *exec.ExitError
			if !st.noneExit1 || !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 || strings.TrimSpace(stdout) != "" {
				failed(st.label, err)
				continue
			}
		}
		entries := st.list(stdout)
		if len(entries) == 0 {
			sink.WriteString(runOptionsNote("no unused packages to remove"))
			continue
		}
		args := st.remove(entries)
		if st.dryRemove {
			sink.WriteString(runOptionsNote("dry run: would run " + strings.TrimSpace(strings.TrimPrefix(formatCmd(st.bin, args...), "$ "))))
			continue
		}
		sink.WriteString(formatCmd(st.bin, args...))
		sink.Flush()
		if _, err := runStreamingPatchStep(ctx, sink, env, st.bin, args...); err != nil {
			failed("removing unused "+manager+" packages", err)
		}
	}
}

// runPatchRequest sends the patch to the helper or runs it here. A helper that predates run options
// refuses the request as malformed; the patch is then retried once without them.
func runPatchRequest(ctx context.Context, req *privileged.Request, sink patchSink) (json.RawMessage, error) {
	res, err := patchRunner().Run(ctx, req, sink, sink)
	var remote *privileged.RemoteError
	if err == nil || !hasRunOptions(req) || !errors.As(err, &remote) || remote.Code != privileged.ExitBadRequest || !strings.Contains(remote.Msg, "unknown field") {
		return res, err
	}
	if len(req.Versions) > 0 {
		sink.WriteString(runOptionsNote(helperCannotPin))
		return res, errors.New("the privileged helper cannot install pinned versions")
	}
	sink.WriteString(runOptionsNote("the privileged helper on this host is older than the agent and does not accept run options, so the patch runs without them. Restart the PatchMon service to update the helper."))
	req.DropCleanup()
	req.AptLockWaitSeconds = 0
	return patchRunner().Run(ctx, req, sink, sink)
}

var patchRunner = privRunner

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
