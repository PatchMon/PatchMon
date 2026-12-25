package commands

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"patchmon-agent/internal/logutil"
	"patchmon-agent/internal/privileged"
	"patchmon-agent/internal/proxmox"

	"github.com/spf13/cobra"
)

// aptRemovalsMarker must match the server's, which reads the names after it for the run page.
const aptRemovalsMarker = "[patchmon] Packages to be removed: "

// aptCleanupMarker must match the server's, which then takes clean-up removals only from aptRemovalsMarker.
const aptCleanupMarker = "[patchmon] Clean-up plans to remove: "

const proxmoxEnterpriseRefused = "the Proxmox enterprise repository refused this host (401 Unauthorized), so the package lists could not be updated and nothing was changed. That repository needs a subscription. Add a subscription key to this host, or disable the enterprise repositories (including Ceph) and add the no-subscription repository. On a Proxmox host, both are under Repositories in its web interface. Then run the patch again"

const proxmoxPartialUpgrade = "[patchmon] Proxmox only supports full upgrades, and updating selected packages can leave this host partly upgraded. Use Patch all to bring it up to date.\n"

var proxmoxProtected = []string{
	"proxmox-ve", "pve-manager", "qemu-server", "pve-container", "pve-cluster", "corosync",
	"proxmox-backup", "proxmox-backup-server",
	"pmg-api", "pmg-gui", "proxmox-mailgateway", "proxmox-mailgateway-container",
	"ifupdown2", "zfsutils-linux", "openssh-server",
	"ceph", "ceph-base", "ceph-exporter", "ceph-immutable-object-cache", "ceph-mds", "ceph-mgr", "ceph-mon",
	"ceph-osd", "ceph-volume", "cephfs-mirror", "libcephfs-daemon", "radosgw", "rbd-mirror",
}

var runningKernelPath = "/proc/sys/kernel/osrelease"

var aptRemoveCount = regexp.MustCompile(`(?m)^\d+ upgraded, .*\b(\d+) to remove\b`)

// aptPlannedRemovals returns the packages an apt-get simulation removes.
func aptPlannedRemovals(output string) []string {
	var names []string
	for line := range strings.Lines(output) {
		f := strings.Fields(line)
		if len(f) < 2 || (f[0] != "Remv" && f[0] != "Purg") {
			continue
		}
		if name := logutil.Sanitize(f[1]); !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

// checkAptPlan refuses a simulation that lists fewer removals than apt counts.
func checkAptPlan(output string) error {
	m := aptRemoveCount.FindStringSubmatch(output)
	if m == nil {
		return errors.New("apt-get printed no summary")
	}
	lines := 0
	for line := range strings.Lines(output) {
		if strings.HasPrefix(line, "Remv ") || strings.HasPrefix(line, "Purg ") {
			lines++
		}
	}
	if want, err := strconv.Atoi(m[1]); err != nil || lines < want {
		return fmt.Errorf("apt-get counts %s packages to remove and lists %d", m[1], lines)
	}
	return nil
}

// aptPlan simulates an apt-get command and returns the packages it would remove.
func aptPlan(ctx context.Context, env []string, args ...string) ([]string, error) {
	cmd := exec.CommandContext(ctx, "apt-get", append([]string{"-s", "-o", "quiet=0"}, args...)...)
	cmd.Env = append(slices.Clone(env), "LC_ALL=C")
	cmd.WaitDelay = patchStepWaitDelay
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && len(exitErr.Stderr) > 0 {
			return nil, fmt.Errorf("%w: %s", err, logutil.Sanitize(strings.TrimSpace(string(exitErr.Stderr))))
		}
		return nil, err
	}
	if err := checkAptPlan(string(out)); err != nil {
		return nil, err
	}
	return aptPlannedRemovals(string(out)), nil
}

func runningKernel() string {
	b, err := os.ReadFile(runningKernelPath)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// protectedRemovals returns the removals that would break a Proxmox host.
func protectedRemovals(removals []string, kernel string) []string {
	var out []string
	for _, full := range removals {
		name, _, _ := strings.Cut(full, ":")
		if slices.Contains(proxmoxProtected, name) || isKernelPackage(name, kernel) {
			out = append(out, full)
		}
	}
	return out
}

// isKernelPackage matches the running kernel's package, or any kernel's when the release is unknown.
func isKernelPackage(name, release string) bool {
	for _, prefix := range []string{"proxmox-kernel-", "pve-kernel-", "linux-image-", "linux-image-unsigned-"} {
		if rest, ok := strings.CutPrefix(name, prefix); ok && (release == "" || rest == release || rest == release+"-signed" || rest == release+"-unsigned") {
			return true
		}
	}
	return false
}

func protectedRefusal(p proxmox.Product, protected []string) error {
	return fmt.Errorf("this upgrade would remove %s, which this %s host needs, so PatchMon stopped before changing anything. Check the host's package repositories, then run apt-get dist-upgrade on the host to see the full plan", strings.Join(protected, ", "), p.Name)
}

// aptGuard names what an apt-get command would remove and, on a Proxmox host, refuses a plan that
// takes a protected package. It returns the planned removals.
type aptGuard struct {
	sink    patchSink
	env     []string
	proxmox *proxmox.Product
}

func (g aptGuard) report(removals []string) {
	if len(removals) > 0 {
		g.sink.WriteString(aptRemovalsMarker + strings.Join(removals, ", ") + "\n")
		g.sink.Flush()
	}
}

func (g aptGuard) verdict(removals []string) error {
	if g.proxmox == nil {
		return nil
	}
	if protected := protectedRemovals(removals, runningKernel()); len(protected) > 0 {
		return protectedRefusal(*g.proxmox, protected)
	}
	return nil
}

func (g aptGuard) check(ctx context.Context, args ...string) ([]string, error) {
	removals, err := aptPlan(ctx, g.env, args...)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		if g.proxmox != nil {
			return nil, fmt.Errorf("PatchMon could not work out what this upgrade would remove, so nothing was changed: %w", err)
		}
		g.sink.WriteString("[patchmon] Could not check which packages this run would remove: " + err.Error() + "\n")
		return nil, nil
	}
	g.report(removals)
	return removals, g.verdict(removals)
}

// checkDryRun is check for a dry run, whose simulation has already been streamed.
func (g aptGuard) checkDryRun(ctx context.Context, output string, args ...string) error {
	if g.proxmox != nil {
		_, err := g.check(ctx, args...)
		return err
	}
	removals := aptPlannedRemovals(output)
	g.report(removals)
	return nil
}

func proxmoxEnterpriseRefusal(output string) bool {
	for line := range strings.Lines(output) {
		if strings.Contains(line, "enterprise.proxmox.com") && strings.Contains(strings.Join(strings.Fields(line), " "), "401 Unauthorized") {
			return true
		}
	}
	return false
}

// guardAptAutoremove names and returns what the clean-up after a run would remove, and on a Proxmox host leaves
// the clean-up out when it would take a protected package.
func guardAptAutoremove(ctx context.Context, g aptGuard, req *privileged.Request) []string {
	if req.Manager != "apt" || !req.Autoremove || req.DryRun {
		return nil
	}
	args := []string{"autoremove"}
	if req.Purge {
		args = append(args, "--purge")
	}
	removals, err := aptPlan(ctx, g.env, args...)
	if ctx.Err() != nil {
		return nil
	}
	why := ""
	if err != nil {
		why = "PatchMon could not work out what it would remove: " + err.Error()
	} else if g.proxmox != nil {
		if protected := protectedRemovals(removals, runningKernel()); len(protected) > 0 {
			why = "it would remove " + strings.Join(protected, ", ") + ", which this " + g.proxmox.Name + " host needs"
		}
	}
	if why != "" && g.proxmox != nil {
		g.sink.WriteString(runOptionsNote("autoremove skipped: " + why))
		req.Autoremove, req.Purge = false, false
		return nil
	}
	if err != nil {
		g.sink.WriteString(aptCleanupMarker + "not known, because apt could not simulate it: " + err.Error() + "\n")
		return nil
	}
	if len(removals) > 0 {
		g.sink.WriteString(aptCleanupMarker + strings.Join(removals, ", ") + "\n")
	}
	return removals
}

// aptRemovedPackages reads the removals from a real apt-get run's output.
func aptRemovedPackages(output string) []string {
	var names []string
	inBlock := false
	for line := range strings.Lines(output) {
		if inBlock && strings.HasPrefix(line, "  ") {
			for _, n := range strings.Fields(line) {
				names = append(names, logutil.Sanitize(strings.TrimSuffix(n, "*")))
			}
			continue
		}
		inBlock = strings.HasPrefix(line, "The following packages will be REMOVED:")
	}
	return names
}

const aptGuardRefused = "[patchmon] Refused: "

// aptGuardCommand is the hook apt runs with its final transaction before dpkg changes anything.
var aptGuardCommand = func() (string, error) {
	path, err := os.Executable()
	if err != nil {
		return "", err
	}
	if strings.ContainsAny(path, " \t'\"") {
		return "", fmt.Errorf("cannot run %q as an apt hook", path)
	}
	return path + " " + aptGuardCmdName, nil
}

// hookArgs makes apt check its own final transaction, which can differ from the simulated one when the
// package lists change in between or apt waits for the dpkg lock.
func (g aptGuard) hookArgs() ([]string, error) {
	if g.proxmox == nil {
		return nil, nil
	}
	hook, err := aptGuardCommand()
	if err != nil {
		return nil, fmt.Errorf("PatchMon could not protect this %s host's packages, so nothing was changed: %w", g.proxmox.Name, err)
	}
	path, _, _ := strings.Cut(hook, " ")
	return []string{"-o", "DPkg::Pre-Install-Pkgs::=" + hook, "-o", "DPkg::Tools::Options::" + path + "::Version=3"}, nil
}

// aptGuardRefusal returns the hook's refusal from a failed run's output, or "".
func aptGuardRefusal(output string) string {
	for line := range strings.Lines(output) {
		if why, ok := strings.CutPrefix(strings.TrimSpace(line), aptGuardRefused); ok {
			return why
		}
	}
	return ""
}

func aptStepError(err error, output string) error {
	if why := aptGuardRefusal(output); why != "" {
		return errors.New(why)
	}
	return err
}

// checkAptTransaction reads apt's version 3 hook input and returns why it must not go ahead, or nil.
func checkAptTransaction(r io.Reader) error {
	data, err := io.ReadAll(r)
	if err != nil {
		return fmt.Errorf("the package changes could not be read: %w", err)
	}
	if !strings.HasPrefix(string(data), "VERSION 3\n") {
		return errors.New("apt described its package changes in a format PatchMon does not know")
	}
	var removals []string
	for line := range strings.Lines(string(data)) {
		if f := strings.Fields(line); len(f) > 1 && f[len(f)-1] == "**REMOVE**" {
			removals = append(removals, f[0])
		}
	}
	if protected := protectedRemovals(removals, runningKernel()); len(protected) > 0 {
		return fmt.Errorf("the package changes would remove %s, which this Proxmox host needs. Nothing was changed. Check the host's package repositories", strings.Join(protected, ", "))
	}
	return nil
}

var aptGuardCmd = &cobra.Command{
	Use:          aptGuardCmdName,
	Short:        "Check an apt transaction on a Proxmox host",
	Hidden:       true,
	Args:         cobra.NoArgs,
	SilenceUsage: true,
	RunE: func(cmd *cobra.Command, _ []string) error {
		err := checkAptTransaction(cmd.InOrStdin())
		if err != nil {
			fmt.Println(aptGuardRefused + err.Error())
		}
		return err
	},
}

func init() {
	rootCmd.AddCommand(aptGuardCmd)
}

func aptUpgradeMethod() string {
	p, ok, err := proxmox.Detect()
	switch {
	case err != nil:
		return "Unknown, " + err.Error()
	case ok:
		return p.UpgradeMethod()
	}
	return "Standard upgrade (upgrade --with-new-pkgs). Patch all never removes packages"
}
