//go:build linux

package commands

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"patchmon-agent/internal/packages"
	"patchmon-agent/internal/privileged"
	"patchmon-agent/internal/system"
)

// These tests replace the machine's apt sources and install test packages, so they run only in a
// throwaway Debian container: PATCHMON_TEST_APT_CONTAINER=1 as root.

type testDeb struct{ name, version, fields string }

func aptSh(t *testing.T, script string) string {
	t.Helper()
	out, err := exec.Command("sh", "-ec", script).CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", script, err, out)
	}
	return string(out)
}

func buildDebs(t *testing.T, dir string, debs []testDeb) []string {
	t.Helper()
	var index strings.Builder
	var files []string
	for _, d := range debs {
		root := filepath.Join(t.TempDir(), "pkg")
		if err := os.MkdirAll(filepath.Join(root, "DEBIAN"), 0o755); err != nil {
			t.Fatal(err)
		}
		control := fmt.Sprintf("Package: %s\nVersion: %s\nArchitecture: all\nMaintainer: Test <test@example.com>\n%sDescription: test\n", d.name, d.version, d.fields)
		if err := os.WriteFile(filepath.Join(root, "DEBIAN", "control"), []byte(control), 0o644); err != nil {
			t.Fatal(err)
		}
		file := fmt.Sprintf("%s_%s.deb", d.name, d.version)
		aptSh(t, "dpkg-deb -b "+root+" "+filepath.Join(dir, file))
		data, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&index, "%sFilename: ./%s\nSize: %d\nSHA256: %x\n\n", control, file, len(data), sha256.Sum256(data))
		files = append(files, filepath.Join(dir, file))
	}
	if err := os.WriteFile(filepath.Join(dir, "Packages"), []byte(index.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return files
}

const aptGuardTestEnv = "PATCHMON_TEST_APT_GUARD"

func TestAptGuardHelper(t *testing.T) {
	path := os.Getenv(aptGuardTestEnv)
	if path == "" {
		t.Skip("runs as an apt hook")
	}
	runningKernelPath = path
	if err := checkAptTransaction(os.Stdin); err != nil {
		fmt.Println(aptGuardRefused + err.Error())
		os.Exit(1)
	}
	os.Exit(0)
}

func setRunningKernel(t *testing.T, release string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "osrelease")
	if err := os.WriteFile(path, []byte(release+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	prev := runningKernelPath
	runningKernelPath = path
	t.Cleanup(func() { runningKernelPath = prev })
	t.Setenv(aptGuardTestEnv, path)
}

func aptHost(t *testing.T, installed, available []testDeb) {
	t.Helper()
	if os.Getenv("PATCHMON_TEST_APT_CONTAINER") != "1" {
		t.Skip("PATCHMON_TEST_APT_CONTAINER is not set")
	}
	setRunningKernel(t, "6.14.11-2-pve")
	prevGuard := aptGuardCommand
	aptGuardCommand = func() (string, error) { return os.Args[0] + " -test.run=^TestAptGuardHelper$", nil }
	t.Cleanup(func() { aptGuardCommand = prevGuard })
	repo, err := os.MkdirTemp("/var/tmp", "patchmon-repo-")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, d := range append(append([]testDeb{}, installed...), available...) {
		names[d.name] = true
	}
	t.Cleanup(func() {
		for n := range names {
			_ = exec.Command("apt-mark", "unhold", n).Run()
			_ = exec.Command("dpkg", "--purge", "--force-all", n).Run()
		}
		_ = os.RemoveAll(repo)
	})
	old := t.TempDir()
	aptSh(t, "rm -rf /etc/apt/sources.list /etc/apt/sources.list.d/* /var/lib/apt/lists/*")
	aptSh(t, "dpkg -i "+strings.Join(buildDebs(t, old, installed), " "))
	buildDebs(t, repo, available)
	aptSh(t, "echo 'deb [trusted=yes] file:"+repo+" ./' > /etc/apt/sources.list && apt-get update -qq")
}

func aptRun(t *testing.T, kind string, dryRun bool, names ...string) (string, error) {
	t.Helper()
	req := privileged.Request{Op: privileged.OpPkgPatch, Manager: "apt", Kind: kind, Packages: names, DryRun: dryRun}
	var out bytes.Buffer
	err := runPatchSteps(context.Background(), &req, privileged.Grant{}, writerSink{w: &out})
	return out.String(), err
}

func installedVersion(name string) string {
	out, err := exec.Command("dpkg-query", "-W", "-f", "${db:Status-Abbrev}${Version}", name).Output()
	if err != nil || !strings.HasPrefix(string(out), "ii") && !strings.HasPrefix(string(out), "hi") {
		return ""
	}
	return strings.TrimSpace(string(out)[2:])
}

func outdated(t *testing.T) map[string]string {
	t.Helper()
	pkgs, err := packages.New(logger, packages.CacheRefreshConfig{Mode: "never"}).GetPackages()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, p := range pkgs {
		if p.NeedsUpdate {
			out[p.Name] = p.AvailableVersion
		}
	}
	return out
}

func expectVersions(t *testing.T, want map[string]string) {
	t.Helper()
	for name, v := range want {
		if got := installedVersion(name); got != v {
			t.Errorf("%s is %q, want %q", name, got, v)
		}
	}
}

func mustContain(t *testing.T, out string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(out, w) {
			t.Errorf("output lacks %q:\n%s", w, out)
		}
	}
}

var (
	pveManager = testDeb{"pve-manager", "9.1.4", ""}
	removal    = []testDeb{{"pmt-app", "2", "Depends: pmt-newlib\n"}, {"pmt-newlib", "1", "Conflicts: pmt-oldlib\n"}, {"pmt-plain", "2", ""}}
	before     = []testDeb{{"pmt-app", "1", ""}, {"pmt-oldlib", "1", ""}, {"pmt-plain", "1", ""}}
)

const oldlibMarker = "[patchmon] Packages to be removed: pmt-oldlib\n"

func TestAptContainerDebianPatchAllNeverRemoves(t *testing.T) {
	aptHost(t, append([]testDeb{{"proxmox-backup-client", "4.1.0-1", ""}}, before...), removal)
	if osType, _, _ := system.New(logger).DetectOS(); strings.HasPrefix(osType, "Proxmox") {
		t.Errorf("os type = %q", osType)
	}
	if got := outdated(t); got["pmt-app"] != "" || got["pmt-plain"] != "2" {
		t.Errorf("outdated = %v", got)
	}
	out, err := aptRun(t, privileged.KindAll, false)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	expectVersions(t, map[string]string{"pmt-app": "1", "pmt-oldlib": "1", "pmt-plain": "2"})
	mustContain(t, out, "--with-new-pkgs upgrade -y")
	if strings.Contains(out, "Packages to be removed") {
		t.Errorf("a removal was reported:\n%s", out)
	}
}

func TestAptContainerLongLinesKeepTheUpdateList(t *testing.T) {
	aptHost(t, before, []testDeb{{"pmt-app", "2", ""}, {"pmt-oldlib", "2", ""}, {"pmt-plain", "2", ""}})
	source, err := os.ReadFile("/etc/apt/sources.list")
	if err != nil {
		t.Fatal(err)
	}
	repo := strings.TrimSuffix(strings.TrimPrefix(string(source), "deb [trusted=yes] file:"), " ./\n")
	index, err := os.ReadFile(filepath.Join(repo, "Packages"))
	if err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("x", 30_000)
	release := fmt.Sprintf("Label: %s\nVersion: %s\nSuite: %s\nSHA256:\n %x %d Packages\n", long, long, long, sha256.Sum256(index), len(index))
	if err := os.WriteFile(filepath.Join(repo, "Release"), []byte(release), 0o644); err != nil {
		t.Fatal(err)
	}
	aptSh(t, "apt-get update -qq")
	if plan := aptSh(t, "apt-get -s upgrade"); !strings.Contains(plan, long) {
		t.Fatalf("apt does not print the long fields:\n%.2000s", plan)
	}
	want := map[string]string{"pmt-app": "2", "pmt-oldlib": "2", "pmt-plain": "2"}
	if got := outdated(t); !maps.Equal(got, want) {
		t.Errorf("outdated = %v, want %v", got, want)
	}
}

func TestAptContainerDebianPatchSelectedNamesRemovals(t *testing.T) {
	aptHost(t, before, removal)
	out, err := aptRun(t, privileged.KindNamed, true, "pmt-app")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	mustContain(t, out, oldlibMarker)
	expectVersions(t, map[string]string{"pmt-app": "1", "pmt-oldlib": "1"})
	out, err = aptRun(t, privileged.KindNamed, false, "pmt-app")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	mustContain(t, out, oldlibMarker)
	expectVersions(t, map[string]string{"pmt-app": "2", "pmt-oldlib": ""})
}

func TestAptContainerProxmoxFullUpgrade(t *testing.T) {
	aptHost(t, append([]testDeb{pveManager}, before...), removal)
	if osType, v, _ := system.New(logger).DetectOS(); osType != "Proxmox VE" || v != "9.1.4" {
		t.Errorf("os = %q %q", osType, v)
	}
	if got := outdated(t); got["pmt-app"] != "2" || got["pmt-plain"] != "2" {
		t.Errorf("outdated = %v", got)
	}
	out, err := aptRun(t, privileged.KindAll, false)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	mustContain(t, out, "Full upgrade (dist-upgrade), because this is a Proxmox VE host", oldlibMarker, " dist-upgrade -y\n")
	expectVersions(t, map[string]string{"pmt-app": "2", "pmt-newlib": "1", "pmt-oldlib": "", "pmt-plain": "2", "pve-manager": "9.1.4"})
	if got := outdated(t); len(got) != 0 {
		t.Errorf("still outdated: %v", got)
	}
	if out, err = aptRun(t, privileged.KindAll, false); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	mustContain(t, out, "dist-upgrade -y --no-remove")
}

func TestAptContainerProxmoxPatchSelected(t *testing.T) {
	aptHost(t, append([]testDeb{pveManager}, before...), removal)
	out, err := aptRun(t, privileged.KindNamed, false, "pmt-plain")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	mustContain(t, out, "install -y --no-remove -- pmt-plain\n")
	expectVersions(t, map[string]string{"pmt-app": "1", "pmt-oldlib": "1", "pmt-plain": "2"})
	out, err = aptRun(t, privileged.KindNamed, false, "pmt-app")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	mustContain(t, out, oldlibMarker, "install -y -- pmt-app\n")
	expectVersions(t, map[string]string{"pmt-app": "2", "pmt-newlib": "1", "pmt-oldlib": "", "pve-manager": "9.1.4"})
}

func TestAptContainerProxmoxRefusesProtected(t *testing.T) {
	for _, victim := range []string{"qemu-server", "proxmox-kernel-6.14.11-2-pve-signed"} {
		t.Run(victim, func(t *testing.T) {
			aptHost(t, append([]testDeb{pveManager, {victim, "1", ""}}, before...),
				[]testDeb{{"pmt-app", "2", "Depends: pmt-newlib\n"}, {"pmt-newlib", "1", "Conflicts: " + victim + "\n"}, {"pmt-plain", "2", ""}})
			for _, run := range []struct {
				kind  string
				dry   bool
				names []string
			}{{privileged.KindAll, false, nil}, {privileged.KindAll, true, nil}, {privileged.KindNamed, false, []string{"pmt-app"}}} {
				out, err := aptRun(t, run.kind, run.dry, run.names...)
				if err == nil || !strings.Contains(err.Error(), "would remove "+victim) {
					t.Errorf("%+v: err = %v\n%s", run, err, out)
				}
				mustContain(t, out, "[patchmon] Packages to be removed: "+victim+"\n")
			}
			expectVersions(t, map[string]string{"pmt-app": "1", "pmt-plain": "1", victim: "1"})
		})
	}
}

func TestAptContainerProxmoxRespectsHolds(t *testing.T) {
	aptHost(t, append([]testDeb{pveManager}, before...), removal)
	aptSh(t, "apt-mark hold pmt-oldlib")
	out, err := aptRun(t, privileged.KindAll, false)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	expectVersions(t, map[string]string{"pmt-app": "1", "pmt-oldlib": "1", "pmt-plain": "2"})
}

func TestAptContainerProxmoxLeavesOutUnsafeAutoremove(t *testing.T) {
	aptHost(t, append([]testDeb{pveManager, {"qemu-server", "1", ""}}, before...), []testDeb{{"pmt-plain", "2", ""}})
	aptSh(t, "apt-mark auto qemu-server")
	withHostPolicy(t, privileged.Policy{Mode: privileged.ModeFull, FromFile: true, AllowPackageCleanup: true})
	req := privileged.Request{Op: privileged.OpPkgPatch, Manager: "apt", Kind: privileged.KindAll, Autoremove: true}
	var out bytes.Buffer
	if err := runPatchSteps(context.Background(), &req, privileged.Grant{}, writerSink{w: &out}); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	mustContain(t, out.String(), "autoremove skipped: it would remove qemu-server")
	if strings.Contains(out.String(), aptRemovalsMarker) {
		t.Errorf("a skipped removal was reported as planned:\n%s", out.String())
	}
	expectVersions(t, map[string]string{"qemu-server": "1", "pmt-plain": "2"})
}

func TestAptContainerEnterpriseRepositoryRefused(t *testing.T) {
	aptHost(t, append([]testDeb{pveManager}, before...), removal)
	hosts, err := os.ReadFile("/etc/hosts")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.WriteFile("/etc/hosts", hosts, 0o644) })
	if err := os.WriteFile("/etc/hosts", append(hosts, "\n127.0.0.1 enterprise.proxmox.com\n"...), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Addr: "127.0.0.1:80", Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	})}
	go func() { _ = srv.ListenAndServe() }()
	t.Cleanup(func() { _ = srv.Close() })
	aptSh(t, "echo 'deb http://enterprise.proxmox.com/debian/pve trixie pve-enterprise' >> /etc/apt/sources.list")
	out, err := aptRun(t, privileged.KindAll, false)
	if err == nil || !strings.Contains(err.Error(), "needs a subscription") {
		t.Fatalf("err = %v\n%s", err, out)
	}
	expectVersions(t, map[string]string{"pmt-plain": "1"})
}

func TestAptContainerProxmoxChecksTheRealTransaction(t *testing.T) {
	safe := testDeb{"pmt-newlib", "1", "Conflicts: pmt-oldlib\n"}
	unsafe := testDeb{"pmt-newlib", "2", "Conflicts: pmt-oldlib, qemu-server\n"}
	app := testDeb{"pmt-app", "2", "Depends: pmt-newlib\n"}
	for _, kind := range []string{privileged.KindAll, privileged.KindNamed} {
		t.Run(kind, func(t *testing.T) {
			aptHost(t, append([]testDeb{pveManager, {"qemu-server", "1", ""}}, before...), []testDeb{app, safe})
			later := t.TempDir()
			buildDebs(t, later, []testDeb{app, unsafe})
			bin := t.TempDir()
			script := "#!/bin/sh\ncase \" $* \" in *\" -y\"*)\n  cp " + later + "/* $(sed -n 's/.*file:\\([^ ]*\\) .*/\\1/p' /etc/apt/sources.list)/\n  /usr/bin/apt-get update -qq\n  ;;\nesac\nexec /usr/bin/apt-get \"$@\"\n"
			if err := os.WriteFile(filepath.Join(bin, "apt-get"), []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
			var names []string
			if kind == privileged.KindNamed {
				names = []string{"pmt-app"}
			}
			out, err := aptRun(t, kind, false, names...)
			if err == nil || !strings.Contains(err.Error(), "would remove qemu-server") {
				t.Errorf("err = %v\n%s", err, out)
			}
			mustContain(t, out, oldlibMarker)
			expectVersions(t, map[string]string{"qemu-server": "1", "pmt-app": "1", "pmt-oldlib": "1"})
		})
	}
}
