//go:build !windows

package privileged

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// asRoot makes the files of this test look like root's, so the check runs without being root.
func asRoot(t *testing.T) (dir string) {
	t.Helper()
	owner, me := ownerUID, uint32(os.Geteuid())
	ownerUID = func(info fs.FileInfo) (uint32, bool) {
		uid, ok := owner(info)
		if uid == me {
			uid = 0
		}
		return uid, ok
	}
	t.Cleanup(func() { ownerUID = owner })
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if !rootOnlyDir(base) { // /tmp is open to everybody on Linux
		home, _ := os.UserHomeDir()
		if base, err = os.MkdirTemp(home, ".patchmon-test-"); err != nil || !rootOnlyDir(base) {
			t.Skipf("no folder only this user can write to: %v", err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(base) })
	}
	dir = filepath.Join(base, "etc", "patchmon")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "policy.yaml"), []byte("mode: security-only\nmacos_mas_drop_root: true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestASecondHardLinkOnlyCountsWhereOthersCanAddFiles(t *testing.T) {
	for name, tc := range map[string]struct {
		prep    func(t *testing.T, dir string) string
		trusted bool
	}{
		"only root writes to the folders": {func(_ *testing.T, dir string) string { return dir }, true},
		"reached through a symlink, as /etc on macOS": {func(t *testing.T, dir string) string {
			etc := filepath.Join(filepath.Dir(filepath.Dir(dir)), "short")
			if err := os.Symlink("etc", etc); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(etc, "patchmon")
		}, true},
		"others write to the folder": {func(t *testing.T, dir string) string {
			if err := os.Chmod(dir, 0o1770); err != nil {
				t.Fatal(err)
			}
			return dir
		}, false},
		"others write to the folder above": {func(t *testing.T, dir string) string {
			if err := os.Chmod(filepath.Dir(dir), 0o777); err != nil {
				t.Fatal(err)
			}
			return dir
		}, false},
		"others can replace a symlink on the way": {func(t *testing.T, dir string) string {
			base := filepath.Dir(filepath.Dir(dir))
			open := filepath.Join(base, "open")
			if err := os.Mkdir(open, 0o755); err != nil {
				t.Fatal(err)
			}
			for link, target := range map[string]string{filepath.Join(open, "hop"): filepath.Join(base, "etc"), filepath.Join(base, "start"): "open/hop"} {
				if err := os.Symlink(target, link); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Chmod(open, 0o777); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(base, "start", "patchmon")
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			dir := asRoot(t)
			policy := filepath.Join(tc.prep(t, dir), "policy.yaml")
			if p, w := LoadPolicy(policy); p.Mode != ModeSecurityOnly || len(w) != 0 {
				t.Fatalf("before the link: %+v %v", p, w)
			}
			if err := os.Link(filepath.Join(dir, "policy.yaml"), filepath.Join(filepath.Dir(filepath.Dir(dir)), "elsewhere")); err != nil {
				t.Fatal(err)
			}
			p, w := LoadPolicy(policy)
			if tc.trusted && (p.Mode != ModeSecurityOnly || !p.MacOSMasDropRoot || p.Forced || len(w) != 0) {
				t.Fatalf("a link made by any user changed the policy: %+v %v", p, w)
			}
			if !tc.trusted && (!p.Forced || len(w) != 1 || !strings.Contains(w[0], "hard link")) {
				t.Fatalf("a file others may have put there is trusted: %+v %v", p, w)
			}
		})
	}
}

func TestRootOnlyDirStopsAtASymlinkLoop(t *testing.T) {
	dir := asRoot(t)
	loop := filepath.Join(dir, "loop")
	if err := os.Symlink("loop", loop); err != nil {
		t.Fatal(err)
	}
	if rootOnlyDir(loop) || rootOnlyDir(filepath.Join(dir, "missing")) || rootOnlyDir("relative") {
		t.Fatal("a folder that cannot be checked counts as root's")
	}
}
