//go:build !windows

package commands

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"patchmon-agent/internal/privileged"
)

func stubScript(t *testing.T, name, body string) string {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "argv.log")
	script := "#!/bin/sh\nprintf '%s' \"${0##*/}\" >> " + log + "\nfor a in \"$@\"; do printf ' [%s]' \"$a\" >> " + log + "; done\necho >> " + log + "\n" + body
	if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "dpkg-query"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	return log
}

func argv(t *testing.T, log string) string {
	t.Helper()
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(data))
}

const helperGrant = "/etc/patchmon/policy.yaml"

func TestRunOptionsAfterASuccessfulAptRun(t *testing.T) {
	log := stubScript(t, "apt-get", `[ "$1" = "--version" ] && echo "apt 2.6.1 (amd64)"
exit 0
`)
	req := privileged.Request{Op: privileged.OpPkgPatch, Manager: "apt", Kind: privileged.KindAll, Autoremove: true, Purge: true, CleanCache: true, AptLockWaitSeconds: 120}
	var out bytes.Buffer
	withHostPolicy(t, privileged.Policy{Mode: privileged.ModeFull, FromFile: true, AllowPackageCleanup: true, AllowPackagePurge: true, PackagePurgeSet: true})
	if err := runPatchSteps(context.Background(), &req, privileged.Grant{}, writerSink{w: &out}); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	want := strings.Join([]string{
		"apt-get [--version]",
		"apt-get [-o] [DPkg::Lock::Timeout=120] [update] [-qq]",
		"apt-get [-s] [-o] [quiet=0] [--with-new-pkgs] [upgrade]",
		"apt-get [-o] [DPkg::Lock::Timeout=120] [-o] [Dpkg::Options::=--force-confdef] [-o] [Dpkg::Options::=--force-confold] [--with-new-pkgs] [upgrade] [-y]",
		"apt-get [-s] [-o] [quiet=0] [autoremove] [--purge]",
		"apt-get [-o] [DPkg::Lock::Timeout=120] [autoremove] [-y] [--purge]",
		"apt-get [-o] [DPkg::Lock::Timeout=120] [clean]",
	}, "\n")
	if got := argv(t, log); got != want {
		t.Errorf("argv:\n%s\nwant:\n%s", got, want)
	}
}

func TestRefusedCleanupLeavesTheRunSucceeding(t *testing.T) {
	for name, setup := range map[string]func(t *testing.T) privileged.Grant{
		"helper": func(*testing.T) privileged.Grant {
			return privileged.Grant{PolicyPath: helperGrant, CleanupRefusal: "host policy sets allow_package_cleanup: false"}
		},
		"local": func(t *testing.T) privileged.Grant {
			withHostPolicy(t, privileged.Policy{Mode: privileged.ModeSecurityOnly, FromFile: true, AllowPackageCleanup: true})
			return privileged.Grant{}
		},
	} {
		t.Run(name, func(t *testing.T) {
			log := stubScript(t, "dnf", "exit 0\n")
			req := privileged.Request{Op: privileged.OpPkgPatch, Manager: "dnf", Kind: privileged.KindAll, Autoremove: true, CleanCache: true}
			var out bytes.Buffer
			if err := runPatchSteps(context.Background(), &req, setup(t), writerSink{w: &out}); err != nil {
				t.Fatalf("the run must succeed: %v", err)
			}
			if got := argv(t, log); strings.Contains(got, "autoremove") || strings.Contains(got, "clean") {
				t.Errorf("refused cleanup ran:\n%s", got)
			}
			if !strings.Contains(out.String(), "[run options] package cleanup skipped: ") {
				t.Errorf("no note in the output:\n%s", out.String())
			}
		})
	}
}

func TestCleanupNeverRunsAfterAFailedPatch(t *testing.T) {
	log := stubScript(t, "dnf", `case "$1" in upgrade) exit 1 ;; esac
exit 0
`)
	req := privileged.Request{Op: privileged.OpPkgPatch, Manager: "dnf", Kind: privileged.KindAll, Autoremove: true, CleanCache: true}
	var out bytes.Buffer
	if err := runPatchSteps(context.Background(), &req, privileged.Grant{PolicyPath: helperGrant}, writerSink{w: &out}); err == nil {
		t.Fatal("the failed upgrade must fail the run")
	}
	if got := argv(t, log); strings.Contains(got, "autoremove") || strings.Contains(got, "clean") {
		t.Errorf("cleanup ran after a failed patch:\n%s", got)
	}
}

func TestPacmanRemovesOrphansOnlyWhenThereAreAny(t *testing.T) {
	log := stubScript(t, "pacman", `[ "$1" = "-Qdtq" ] && printf 'orphan-a\norphan-b\n'
exit 0
`)
	req := privileged.Request{Op: privileged.OpPkgPatch, Manager: "pacman", Kind: privileged.KindAll, Autoremove: true}
	var out bytes.Buffer
	if err := runPatchSteps(context.Background(), &req, privileged.Grant{PolicyPath: helperGrant}, writerSink{w: &out}); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if got := argv(t, log); !strings.HasSuffix(got, "pacman [-Qdtq]\npacman [-Rs] [--noconfirm] [--] [orphan-a] [orphan-b]") {
		t.Errorf("argv:\n%s", got)
	}

	log = stubScript(t, "pacman", `[ "$1" = "-Qdtq" ] && exit 1
exit 0
`)
	out.Reset()
	if err := runPatchSteps(context.Background(), &req, privileged.Grant{PolicyPath: helperGrant}, writerSink{w: &out}); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if got := argv(t, log); strings.Contains(got, "-Rns") || !strings.Contains(out.String(), "no unused packages") {
		t.Errorf("no orphans:\n%s\n%s", got, out.String())
	}
}

func TestDryRunCleanupSimulatesOrAnnounces(t *testing.T) {
	log := stubScript(t, "dnf", "exit 0\n")
	req := privileged.Request{Op: privileged.OpPkgPatch, Manager: "dnf", Kind: privileged.KindAll, DryRun: true, Autoremove: true, CleanCache: true}
	var out bytes.Buffer
	if err := runPatchSteps(context.Background(), &req, privileged.Grant{PolicyPath: helperGrant}, writerSink{w: &out}); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if got := argv(t, log); !strings.Contains(got, "dnf [autoremove] [--assumeno]") || strings.Contains(got, "[clean]") {
		t.Errorf("argv:\n%s", got)
	}
	if !strings.Contains(out.String(), "dry run: would run dnf clean all") {
		t.Errorf("output:\n%s", out.String())
	}
}

func TestAFailedListStepIsReportedNotTakenAsNothingToRemove(t *testing.T) {
	log := stubScript(t, "pacman", `[ "$1" = "-Qdtq" ] && { echo "error: could not open database" >&2; exit 2; }
exit 0
`)
	req := privileged.Request{Op: privileged.OpPkgPatch, Manager: "pacman", Kind: privileged.KindAll, Autoremove: true}
	out := &lockedBuffer{}
	if err := runPatchSteps(context.Background(), &req, privileged.Grant{PolicyPath: helperGrant}, writerSink{w: out}); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if got := argv(t, log); strings.Contains(got, "-Rs") || !strings.Contains(out.String(), "pacman -Qdtq failed") || strings.Contains(out.String(), "no unused packages") {
		t.Errorf("argv:\n%s\noutput:\n%s", got, out.String())
	}

	log = stubScript(t, "pacman", `[ "$1" = "-Qdtq" ] && { echo "warning: something" >&2; echo kept; exit 0; }
exit 0
`)
	out.Reset()
	if err := runPatchSteps(context.Background(), &req, privileged.Grant{PolicyPath: helperGrant}, writerSink{w: out}); err != nil {
		t.Fatal(err)
	}
	if got := argv(t, log); !strings.HasSuffix(got, "pacman [-Rs] [--noconfirm] [--] [kept]") {
		t.Errorf("stderr must not be parsed as package names:\n%s", got)
	}
}

func TestApkCacheCleanNeedsAConfiguredCache(t *testing.T) {
	saved := apkCacheDir
	t.Cleanup(func() { apkCacheDir = saved })
	apkCacheDir = filepath.Join(t.TempDir(), "missing")
	log := stubScript(t, "apk", "echo \"OK: 10 MiB in 20 packages\"\nexit 0\n")
	req := privileged.Request{Op: privileged.OpPkgPatch, Manager: "apk", Kind: privileged.KindAll, CleanCache: true}
	var out bytes.Buffer
	if err := runPatchSteps(context.Background(), &req, privileged.Grant{PolicyPath: helperGrant}, writerSink{w: &out}); err != nil {
		t.Fatal(err)
	}
	if got := argv(t, log); strings.Contains(got, "[cache]") || !strings.Contains(out.String(), "no package cache configured") {
		t.Errorf("argv:\n%s\noutput:\n%s", got, out.String())
	}
	apkCacheDir = t.TempDir()
	out.Reset()
	if err := runPatchSteps(context.Background(), &req, privileged.Grant{PolicyPath: helperGrant}, writerSink{w: &out}); err != nil {
		t.Fatal(err)
	}
	if got := argv(t, log); !strings.HasSuffix(got, "apk [cache] [clean]") {
		t.Errorf("with a cache: %s", got)
	}
}

func TestCleanupPolicyIsReadAgainBeforeCleanup(t *testing.T) {
	calls := 0
	saved := loadHostPolicy
	t.Cleanup(func() { loadHostPolicy = saved })
	loadHostPolicy = func() (privileged.Policy, []string) {
		calls++
		if calls == 1 {
			return privileged.Policy{Mode: privileged.ModeFull, FromFile: true, AllowPackageCleanup: true}, nil
		}
		return privileged.Policy{Mode: privileged.ModeFull, FromFile: true, AllowPackageCleanup: false, PackageCleanupSet: true}, nil
	}
	log := stubScript(t, "dnf", "exit 0\n")
	req := privileged.Request{Op: privileged.OpPkgPatch, Manager: "dnf", Kind: privileged.KindAll, Autoremove: true}
	var out bytes.Buffer
	if err := runPatchSteps(context.Background(), &req, privileged.Grant{}, writerSink{w: &out}); err != nil {
		t.Fatal(err)
	}
	if got := argv(t, log); strings.Contains(got, "autoremove") || calls < 2 || !strings.Contains(out.String(), "package cleanup skipped") {
		t.Errorf("a policy change during the run must stop the cleanup (calls %d):\n%s\n%s", calls, got, out.String())
	}
}

func TestPurgeNeedsTheNewKey(t *testing.T) {
	log := stubScript(t, "apt-get", "exit 0\n")
	withHostPolicy(t, privileged.Policy{Mode: privileged.ModeFull, FromFile: true, AllowPackageCleanup: true})
	req := privileged.Request{Op: privileged.OpPkgPatch, Manager: "apt", Kind: privileged.KindAll, Autoremove: true, Purge: true}
	var out bytes.Buffer
	if err := runPatchSteps(context.Background(), &req, privileged.Grant{}, writerSink{w: &out}); err != nil {
		t.Fatal(err)
	}
	if got := argv(t, log); !strings.HasSuffix(got, "apt-get [autoremove] [-y]") || !strings.Contains(out.String(), "purge skipped") {
		t.Errorf("autoremove runs without --purge:\n%s\n%s", got, out.String())
	}
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (b *lockedBuffer) Reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf.Reset()
}

func TestPinnedVersionsReachTheCommand(t *testing.T) {
	for _, c := range []struct {
		manager, want string
	}{
		{"apt", "apt-get [-o] [Dpkg::Options::=--force-confdef] [-o] [Dpkg::Options::=--force-confold] [--only-upgrade] [install] [-y] [--] [openssl=3.0.13-1] [curl]"},
		{"dnf", "dnf [upgrade] [-y] [openssl-1:3.0.13-1.el9] [curl]"},
		{"yum", "yum [upgrade] [-y] [openssl-0:3.0.13-1.el9] [curl]"},
	} {
		bin := map[string]string{"apt": "apt-get", "dnf": "dnf", "yum": "yum"}[c.manager]
		log := stubScript(t, bin, "exit 0\n")
		v := map[string]string{"apt": "3.0.13-1", "dnf": "1:3.0.13-1.el9", "yum": "3.0.13-1.el9"}[c.manager]
		req := privileged.Request{Op: privileged.OpPkgPatch, Manager: c.manager, Kind: privileged.KindNamed, Packages: []string{"openssl", "curl"},
			Versions: map[string]string{"openssl": v}}
		if err := req.Validate(); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if err := runPatchSteps(context.Background(), &req, privileged.Grant{PolicyPath: helperGrant}, writerSink{w: &out}); err != nil {
			t.Fatalf("%v\n%s", err, out.String())
		}
		if got := argv(t, log); !strings.HasSuffix(got, c.want) {
			t.Errorf("%s argv:\n%s\nwant suffix %s", c.manager, got, c.want)
		}
	}
	for _, c := range []struct {
		manager  string
		kind     string
		versions map[string]string
		refused  bool
	}{
		{"apt", privileged.KindNamed, map[string]string{"a": "1.0-1", "b": "2"}, false},
		{"apt", privileged.KindNamed, map[string]string{"a": "1.0"}, true},
		{"apt", privileged.KindNamed, map[string]string{"a": "1.0", "b": "bad version"}, true},
		{"dnf", privileged.KindNamed, map[string]string{"a": "1.0-1.el9", "b": "1:2-3"}, false},
		{"dnf", privileged.KindNamed, map[string]string{"a": "1.0", "b": "1:2-3"}, true},
		{"zypper", privileged.KindNamed, map[string]string{"a": "1", "b": "2"}, true},
		{"apt", privileged.KindAll, map[string]string{"a": "1", "b": "2"}, true},
	} {
		req := &privileged.Request{Manager: c.manager, Kind: c.kind, Packages: []string{"a", "b"}}
		if got := pinRefusal(req, c.versions); (got != "") != c.refused {
			t.Errorf("%s %v: %q", c.manager, c.versions, got)
		}
	}
}

func TestAutoremoveIsReportedOnlyAfterItSucceeds(t *testing.T) {
	const plan = `case " $* " in
*" -s "*" autoremove "*) echo "0 upgraded, 0 newly installed, 1 to remove and 0 not upgraded."; echo "Remv oldlib [1.0]" ;;
*" autoremove -y"*) exit STATUS ;;
esac
exit 0
`
	for status, reported := range map[string]bool{"0": true, "100": false} {
		stubScript(t, "apt-get", strings.Replace(plan, "STATUS", status, 1))
		withHostPolicy(t, privileged.Policy{Mode: privileged.ModeFull, FromFile: true, AllowPackageCleanup: true})
		req := privileged.Request{Op: privileged.OpPkgPatch, Manager: "apt", Kind: privileged.KindAll, Autoremove: true}
		var out bytes.Buffer
		if err := runPatchSteps(context.Background(), &req, privileged.Grant{}, writerSink{w: &out}); err != nil {
			t.Fatalf("%v\n%s", err, out.String())
		}
		if !strings.Contains(out.String(), aptCleanupMarker+"oldlib\n") {
			t.Errorf("exit %s: the plan is not named:\n%s", status, out.String())
		}
		if got := strings.Contains(out.String(), aptRemovalsMarker+"oldlib\n"); got != reported {
			t.Errorf("exit %s: reported %v, want %v:\n%s", status, got, reported, out.String())
		}
	}
}

func TestAptRunNeedsDpkgQuery(t *testing.T) {
	log := stubScript(t, "apt-get", "exit 0\n")
	if err := os.Remove(filepath.Join(filepath.Dir(log), "dpkg-query")); err != nil {
		t.Fatal(err)
	}
	req := privileged.Request{Op: privileged.OpPkgPatch, Manager: "apt", Kind: privileged.KindNamed, Packages: []string{"app"}}
	var out bytes.Buffer
	if err := runPatchSteps(context.Background(), &req, privileged.Grant{}, writerSink{w: &out}); err == nil || !strings.Contains(err.Error(), "dpkg-query not found") {
		t.Errorf("err = %v", err)
	}
	if _, err := os.Stat(log); err == nil {
		t.Errorf("apt-get ran: %s", argv(t, log))
	}
}

func TestAutoremoveWithoutAPlanIsReportedFromItsOutput(t *testing.T) {
	const script = `case " $* " in
*" -s "*" autoremove "*) exit 100 ;;
*" autoremove -y"*) printf 'The following packages will be REMOVED:\n  oldlib libold*\n0 upgraded\n'; exit STATUS ;;
esac
exit 0
`
	for status, reported := range map[string]bool{"0": true, "100": false} {
		stubScript(t, "apt-get", strings.Replace(script, "STATUS", status, 1))
		withHostPolicy(t, privileged.Policy{Mode: privileged.ModeFull, FromFile: true, AllowPackageCleanup: true})
		req := privileged.Request{Op: privileged.OpPkgPatch, Manager: "apt", Kind: privileged.KindAll, Autoremove: true}
		var out bytes.Buffer
		if err := runPatchSteps(context.Background(), &req, privileged.Grant{}, writerSink{w: &out}); err != nil {
			t.Fatalf("%v\n%s", err, out.String())
		}
		if !strings.Contains(out.String(), aptCleanupMarker+"not known") {
			t.Errorf("exit %s: no clean-up line, so the server reads apt's list as done:\n%s", status, out.String())
		}
		if got := strings.Contains(out.String(), aptRemovalsMarker+"oldlib, libold\n"); got != reported {
			t.Errorf("exit %s: reported %v, want %v:\n%s", status, got, reported, out.String())
		}
	}
}
