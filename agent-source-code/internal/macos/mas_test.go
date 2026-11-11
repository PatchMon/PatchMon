//go:build !windows

package macos

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

type masFixture struct {
	dir, bin   string
	verifyErr  error
	verifyRuns int
	acls       string
	aclPaths   []string
}

func newMasFixture(t *testing.T) *masFixture {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(base, 0o755); err != nil {
		t.Fatal(err)
	}
	f := &masFixture{dir: filepath.Join(base, "libexec")}
	f.bin = filepath.Join(f.dir, "mas")
	if err := os.Mkdir(f.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	oldPath, oldOwners, oldVerify, oldEuid, oldACLs := bundledMasPath, masOwners, verifyMasSignature, masGeteuid, listMasACLs
	t.Cleanup(func() {
		bundledMasPath, masOwners, verifyMasSignature, masGeteuid, listMasACLs = oldPath, oldOwners, oldVerify, oldEuid, oldACLs
	})
	bundledMasPath = f.bin
	masOwners = []uint32{0, uint32(os.Getuid())}
	listMasACLs = func(_ context.Context, paths []string) (string, error) {
		f.aclPaths = paths
		return f.acls, nil
	}
	verifyMasSignature = func(_ context.Context, p string) error {
		f.verifyRuns++
		if p != f.bin {
			t.Errorf("verified %s, want %s", p, f.bin)
		}
		return f.verifyErr
	}
	masGeteuid = func() int { return 0 }
	return f
}

func (f *masFixture) requireTrustedChain(t *testing.T) {
	t.Helper()
	if err := rootOnlyPath(f.bin, masOwners...); err != nil {
		t.Skipf("temporary directory chain is not root-only on this host: %v", err)
	}
}

var alice = ConsoleUser{Name: "alice", UID: 501, GID: 20, Home: "/Users/alice"}

func TestValidAdamID(t *testing.T) {
	for id, want := range map[string]bool{
		"361285480": true, "1": true, "18446744073709551615": true,
		"": false, "0": false, "-1": false, "+5": false, "12a": false, " 12": false, "12\n": false,
		"18446744073709551616": false, "123456789012345678901": false, "--force": false, "com.apple.Keynote": false,
	} {
		if got := ValidAdamID(id); got != want {
			t.Errorf("ValidAdamID(%q) = %v, want %v", id, got, want)
		}
	}
}

func TestMasUpdateArgs(t *testing.T) {
	got, err := masUpdateArgs(alice, BundledMasPath, "361285480")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"asuser", "501", "/usr/bin/env", "-i",
		"HOME=/Users/alice", "USER=alice", "LOGNAME=alice", "SUDO_USER=alice", "SUDO_UID=501", "SUDO_GID=20",
		"PATH=/usr/bin:/bin:/usr/sbin:/sbin", "MAS_NO_AUTO_INDEX=1",
		"/usr/local/libexec/patchmon/mas", "update", "--", "361285480"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q", got)
	}
	for _, a := range got {
		if strings.Contains(a, "sudo") && !strings.HasPrefix(a, "SUDO_") {
			t.Errorf("argv must not run sudo: %q", a)
		}
	}
}

func TestMasUpdateArgsRefusesBadInput(t *testing.T) {
	if _, err := masUpdateArgs(alice, BundledMasPath, "1; rm -rf /"); err == nil || !strings.Contains(err.Error(), "invalid App Store app ID") {
		t.Errorf("bad adam ID: %v", err)
	}
	bad := map[string]ConsoleUser{
		"root name":       {Name: "root", UID: 501, GID: 20, Home: "/Users/alice"},
		"uid 0":           {Name: "alice", UID: 0, GID: 20, Home: "/Users/alice"},
		"gid 0":           {Name: "alice", UID: 501, GID: 0, Home: "/Users/alice"},
		"name with =":     {Name: "a=b", UID: 501, GID: 20, Home: "/Users/alice"},
		"name with space": {Name: "a b", UID: 501, GID: 20, Home: "/Users/alice"},
		"relative home":   {Name: "alice", UID: 501, GID: 20, Home: "Users/alice"},
		"unclean home":    {Name: "alice", UID: 501, GID: 20, Home: "/Users/../var/root"},
		"newline in home": {Name: "alice", UID: 501, GID: 20, Home: "/Users/alice\nPATH=/tmp"},
		"empty home":      {Name: "alice", UID: 501, GID: 20},
	}
	for name, cu := range bad {
		if _, err := masUpdateArgs(cu, BundledMasPath, "361285480"); !errors.Is(err, ErrAppStoreNoUser) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func TestRootOnlyPathRefusals(t *testing.T) {
	cases := map[string]struct {
		setup func(t *testing.T, f *masFixture) string
		want  string
	}{
		"symlinked binary": {func(t *testing.T, f *masFixture) string {
			link := filepath.Join(f.dir, "mas-link")
			if err := os.Symlink(f.bin, link); err != nil {
				t.Fatal(err)
			}
			return link
		}, "not a plain executable"},
		"symlinked parent": {func(t *testing.T, f *masFixture) string {
			link := filepath.Join(filepath.Dir(f.dir), "linkdir")
			if err := os.Symlink(f.dir, link); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(link, "mas")
		}, "is a symlink"},
		"group-writable parent": {func(t *testing.T, f *masFixture) string {
			if err := os.Chmod(f.dir, 0o775); err != nil {
				t.Fatal(err)
			}
			return f.bin
		}, "writable by a group or by others"},
		"world-writable parent": {func(t *testing.T, f *masFixture) string {
			if err := os.Chmod(f.dir, 0o757); err != nil {
				t.Fatal(err)
			}
			return f.bin
		}, "writable by a group or by others"},
		"group-writable binary": {func(t *testing.T, f *masFixture) string {
			if err := os.Chmod(f.bin, 0o775); err != nil {
				t.Fatal(err)
			}
			return f.bin
		}, "writable by a group or by others"},
		"world-writable grandparent": {func(t *testing.T, f *masFixture) string {
			if err := os.Chmod(filepath.Dir(f.dir), 0o777); err != nil {
				t.Fatal(err)
			}
			return f.bin
		}, "writable by a group or by others"},
		"setuid binary": {func(t *testing.T, f *masFixture) string {
			if err := os.Chmod(f.bin, 0o755|fs.ModeSetuid); err != nil {
				t.Fatal(err)
			}
			return f.bin
		}, "not a plain executable"},
		"not executable": {func(t *testing.T, f *masFixture) string {
			if err := os.Chmod(f.bin, 0o644); err != nil {
				t.Fatal(err)
			}
			return f.bin
		}, "not a plain executable"},
		"directory": {func(_ *testing.T, f *masFixture) string { return f.dir }, "not a plain executable"},
		"relative":  {func(*testing.T, *masFixture) string { return "libexec/mas" }, "clean absolute path"},
		"unclean": {func(_ *testing.T, f *masFixture) string {
			return f.dir + "/../libexec/mas"
		}, "clean absolute path"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f := newMasFixture(t)
			p := c.setup(t, f)
			if err := rootOnlyPath(p, masOwners...); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v, want %q", err, c.want)
			}
		})
	}
}

func TestRootOnlyPathOwner(t *testing.T) {
	f := newMasFixture(t)
	if err := rootOnlyPath(f.bin, 99999); err == nil || !strings.Contains(err.Error(), f.bin+" is not owned by root") {
		t.Fatalf("binary owned by another user must be refused, got %v", err)
	}
	if os.Getuid() != 0 {
		if err := rootOnlyPath(f.bin, 0); err == nil || !strings.Contains(err.Error(), "not owned by root") {
			t.Fatalf("binary owned by a non-root user must be refused for root, got %v", err)
		}
	}
	if runtime.GOOS == "darwin" {
		if err := rootOnlyPath("/usr/bin/true", 0); err != nil {
			t.Errorf("/usr/bin/true should pass: %v", err)
		}
	}
}

func TestBundledMasUsable(t *testing.T) {
	f := newMasFixture(t)
	f.requireTrustedChain(t)
	if err := BundledMasUsable(context.Background()); err != nil || f.verifyRuns != 1 {
		t.Fatalf("got %v after %d signature checks", err, f.verifyRuns)
	}

	f.verifyErr = errors.New("code signature check failed: not signed by team")
	if err := BundledMasUsable(context.Background()); !errors.Is(err, ErrMasUntrusted) || !strings.Contains(err.Error(), "not signed by team") {
		t.Fatalf("signature failure: %v", err)
	}

	f.verifyErr = nil
	if err := os.Chmod(f.dir, 0o777); err != nil {
		t.Fatal(err)
	}
	runs := f.verifyRuns
	if err := BundledMasUsable(context.Background()); !errors.Is(err, ErrMasUntrusted) || f.verifyRuns != runs {
		t.Fatalf("writable directory must fail before the signature check: %v", err)
	}

	if err := os.Remove(f.bin); err != nil {
		t.Fatal(err)
	}
	if err := BundledMasUsable(context.Background()); !errors.Is(err, ErrMasNotBundled) {
		t.Fatalf("missing binary: %v", err)
	}
	bundledMasPath = "/nonexistent/patchmon/mas"
	if err := BundledMasUsable(context.Background()); !errors.Is(err, ErrMasNotBundled) {
		t.Fatalf("missing directory: %v", err)
	}
}

func TestPrepareAppStoreUpdates(t *testing.T) {
	f := newMasFixture(t)
	f.requireTrustedChain(t)
	user := func() (ConsoleUser, error) { return alice, nil }
	nobody := func() (ConsoleUser, error) { return ConsoleUser{}, ErrNoConsoleUser }
	admin := func(ConsoleUser) bool { return true }
	standard := func(ConsoleUser) bool { return false }

	if cu, err := prepareAppStoreUpdates(context.Background(), user, admin); err != nil || cu != alice {
		t.Fatalf("admin console user: %+v %v", cu, err)
	}
	if _, err := prepareAppStoreUpdates(context.Background(), user, standard); !errors.Is(err, ErrAppStoreNotAdmin) || err.Error() != "App Store updates need an administrator to be logged in" {
		t.Errorf("standard user must be refused: %v", err)
	}
	if _, err := prepareAppStoreUpdates(context.Background(), nobody, admin); !errors.Is(err, ErrAppStoreNoUser) {
		t.Errorf("no console user: %v", err)
	}
	f.verifyErr = errors.New("bad signature")
	if _, err := prepareAppStoreUpdates(context.Background(), user, admin); !errors.Is(err, ErrMasUntrusted) {
		t.Errorf("bad signature: %v", err)
	}
	f.verifyErr = nil
	masGeteuid = func() int { return 501 }
	if _, err := prepareAppStoreUpdates(context.Background(), user, admin); !errors.Is(err, ErrAppStoreNeedsRoot) {
		t.Errorf("not root: %v", err)
	}
}

func TestAppStoreUpdateCommand(t *testing.T) {
	f := newMasFixture(t)
	f.requireTrustedChain(t)
	cmd, err := AppStoreUpdateCommand(context.Background(), alice, "361285480")
	if err != nil {
		t.Fatal(err)
	}
	if cmd.Path != LaunchctlPath || cmd.Dir != "/" || !reflect.DeepEqual(cmd.Env, []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin"}) {
		t.Fatalf("path %q dir %q env %q", cmd.Path, cmd.Dir, cmd.Env)
	}
	if args := cmd.Args[1:]; args[len(args)-4] != f.bin || args[len(args)-1] != "361285480" {
		t.Fatalf("args %q", args)
	}
	if f.verifyRuns != 1 {
		t.Errorf("the signature must be checked before each update, ran %d", f.verifyRuns)
	}
	cred := cmd.SysProcAttr.Credential
	if cred == nil || cred.Uid != 0 || cred.Gid != 0 || !reflect.DeepEqual(cred.Groups, []uint32{alice.GID}) {
		t.Errorf("mas must start as root with the user's primary group as its only supplementary group, got %+v", cmd.SysProcAttr)
	}

	if _, err := AppStoreUpdateCommand(context.Background(), alice, "--force"); err == nil {
		t.Error("non-numeric ID must be refused")
	}
	f.verifyErr = errors.New("bad signature")
	if _, err := AppStoreUpdateCommand(context.Background(), alice, "361285480"); !errors.Is(err, ErrMasUntrusted) {
		t.Errorf("bad signature: %v", err)
	}
	f.verifyErr = nil
	if err := os.Chmod(f.dir, 0o775); err != nil {
		t.Fatal(err)
	}
	if _, err := AppStoreUpdateCommand(context.Background(), alice, "361285480"); !errors.Is(err, ErrMasUntrusted) {
		t.Errorf("writable directory: %v", err)
	}
	masGeteuid = func() int { return 501 }
	if _, err := AppStoreUpdateCommand(context.Background(), alice, "361285480"); !errors.Is(err, ErrAppStoreNeedsRoot) {
		t.Errorf("not root: %v", err)
	}
}

func TestCodesignVerifyMasRefusesOtherSigners(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("codesign is macOS only")
	}
	unsigned := filepath.Join(t.TempDir(), "mas")
	if err := os.WriteFile(unsigned, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{unsigned, "/usr/bin/true"} {
		if err := codesignVerifyMas(context.Background(), p); err == nil {
			t.Errorf("%s must not satisfy the PatchMon requirement", p)
		}
	}
}

func TestMasRequirementPinsTeam(t *testing.T) {
	for _, want := range []string{`identifier "net.patchmon.mas"`, "anchor apple generic", `certificate leaf[subject.OU] = "` + PatchMonTeamID + `"`, "1.2.840.113635.100.6.2.6", "1.2.840.113635.100.6.1.13"} {
		if !strings.Contains(MasRequirement, want) {
			t.Errorf("requirement lacks %q", want)
		}
	}
	if len(PatchMonTeamID) != 10 {
		t.Errorf("team ID %q", PatchMonTeamID)
	}
}

func TestBundledMasRefusesAllowACLs(t *testing.T) {
	f := newMasFixture(t)
	f.requireTrustedChain(t)
	f.acls = "drwxr-xr-x  3 root  wheel  96 14 Oct 22:35 /usr/local/libexec\n 0: group:everyone deny delete\n"
	if err := BundledMasUsable(context.Background()); err != nil {
		t.Fatalf("a deny-only ACL must pass: %v", err)
	}
	if want := pathChain(f.bin); !reflect.DeepEqual(f.aclPaths, want) || want[len(want)-1] != "/" {
		t.Fatalf("ACLs read for %q, want %q", f.aclPaths, want)
	}
	f.acls = "drwxr-xr-x+ 3 root  wheel  96 14 Oct 22:35 /usr/local/libexec\n 0: user:alice allow add_file,add_subdirectory\n"
	runs := f.verifyRuns
	if err := BundledMasUsable(context.Background()); !errors.Is(err, ErrMasUntrusted) || !strings.Contains(err.Error(), "user:alice allow add_file") || f.verifyRuns != runs {
		t.Fatalf("an allow ACL must be refused before the signature check: %v", err)
	}
}

func TestLsACLsOnSystemPaths(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("ls -e is macOS only")
	}
	out, err := lsACLs(context.Background(), pathChain("/usr/bin/true"))
	if err != nil || !strings.Contains(out, "/usr/bin/true") {
		t.Fatalf("got %q %v", out, err)
	}
	if err := refuseAllowACLs(out); err != nil {
		t.Errorf("system paths should have no allow ACLs: %v", err)
	}
}

func TestParseMasAsUserArgs(t *testing.T) {
	db := func(uid string) (*user.User, error) {
		if uid != "501" {
			return nil, errors.New("unknown")
		}
		return &user.User{Uid: "501", Gid: "20", Username: "alice", HomeDir: "/Users/alice"}, nil
	}
	cu, err := ParseMasAsUserArgs("501", "20", "361285480", db)
	if err != nil || cu != alice {
		t.Fatalf("got %+v %v", cu, err)
	}
	for name, args := range map[string][3]string{
		"root uid":      {"0", "20", "1"},
		"padded uid":    {"0501", "20", "1"},
		"signed uid":    {"+501", "20", "1"},
		"zero gid":      {"501", "0", "1"},
		"other gid":     {"501", "80", "1"},
		"unknown uid":   {"502", "20", "1"},
		"option as ID":  {"501", "20", "--force"},
		"zero app ID":   {"501", "20", "0"},
		"negative uid":  {"-1", "20", "1"},
		"empty app ID":  {"501", "20", ""},
		"bundle as ID":  {"501", "20", "com.apple.Keynote"},
		"overflow uid":  {"4294967296", "20", "1"},
		"spaces in uid": {" 501", "20", "1"},
	} {
		if _, err := ParseMasAsUserArgs(args[0], args[1], args[2], db); err == nil {
			t.Errorf("%s: %v must be refused", name, args)
		}
	}
}

func TestMasUserEnv(t *testing.T) {
	env := MasUserEnv(alice)
	want := []string{"HOME=/Users/alice", "USER=alice", "LOGNAME=alice", "PATH=/usr/bin:/bin:/usr/sbin:/sbin", "MAS_NO_AUTO_INDEX=1", "PATCHMON_MAS_UNPRIVILEGED=1"}
	if !reflect.DeepEqual(env, want) {
		t.Fatalf("got %q", env)
	}
}

func TestAppStoreUnprivilegedCommand(t *testing.T) {
	f := newMasFixture(t)
	f.requireTrustedChain(t)
	agent := filepath.Join(f.dir, "patchmon-agent")
	if err := os.WriteFile(agent, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd, err := AppStoreUnprivilegedCommand(context.Background(), alice, "361285480", agent)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{LaunchctlPath, "asuser", "501", agent, MasAsUserCommand, "501", "20", "361285480"}
	if !reflect.DeepEqual(cmd.Args, want) || !reflect.DeepEqual(cmd.Env, []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin"}) || cmd.Dir != "/" {
		t.Fatalf("args %q env %q dir %q", cmd.Args, cmd.Env, cmd.Dir)
	}
	if c := cmd.SysProcAttr.Credential; c == nil || c.Uid != 0 || !reflect.DeepEqual(c.Groups, []uint32{20}) {
		t.Errorf("credential %+v", cmd.SysProcAttr)
	}
	if _, err := AppStoreUnprivilegedCommand(context.Background(), alice, "--force", agent); err == nil {
		t.Error("non-numeric ID must be refused")
	}
	if err := os.Chmod(agent, 0o775); err != nil {
		t.Fatal(err)
	}
	if _, err := AppStoreUnprivilegedCommand(context.Background(), alice, "361285480", agent); !errors.Is(err, ErrMasUntrusted) {
		t.Errorf("a writable trampoline must be refused: %v", err)
	}
	masGeteuid = func() int { return 501 }
	if _, err := AppStoreUnprivilegedCommand(context.Background(), alice, "361285480", agent); !errors.Is(err, ErrAppStoreNeedsRoot) {
		t.Errorf("not root: %v", err)
	}
}

func TestCheckRootOnlyChainRefusesAllowACL(t *testing.T) {
	f := newMasFixture(t)
	f.requireTrustedChain(t)
	if err := CheckRootOnlyChain(context.Background(), f.bin); err != nil {
		t.Fatalf("trusted chain: %v", err)
	}
	f.acls = "drwxr-xr-x+ 3 root  wheel  96 14 Oct 22:35 /usr/local/libexec\n 0: user:alice allow add_file\n"
	if err := CheckRootOnlyChain(context.Background(), f.bin); err == nil || !strings.Contains(err.Error(), "/usr/local/libexec") {
		t.Fatalf("an allow ACL must be refused and named: %v", err)
	}
	if err := CheckRootOnlyChain(context.Background(), filepath.Join(f.dir, "missing")); err == nil {
		t.Error("a missing binary must be refused")
	}
}
