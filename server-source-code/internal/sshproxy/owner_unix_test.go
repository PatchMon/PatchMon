//go:build !windows

package sshproxy

import (
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"golang.org/x/crypto/ssh/knownhosts"
)

func fileGroup(t *testing.T, path string) int {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return int(st.Sys().(*syscall.Stat_t).Gid)
}

func TestCarryOverKeepsTheOwner(t *testing.T) {
	path := legacyFile(t, knownhosts.Line([]string{"192.0.2.10"}, testPublicKey(t)))
	groups, err := os.Getgroups()
	if err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() == 0 {
		groups = []int{12345}
	}
	was := fileGroup(t, path)
	for _, g := range groups {
		if g != was && os.Chown(path, -1, g) == nil {
			break
		}
	}
	want := fileGroup(t, path)
	if want == was {
		t.Skip("no second group to give the file to")
	}
	if err := CarryOver(path, []HostAddress{{ID: "web", Address: "192.0.2.10"}}); err != nil {
		t.Fatal(err)
	}
	if got := fileGroup(t, path); got != want || NeedsCarryOver(path) {
		t.Fatalf("group %d, want %d", got, want)
	}
}

func TestCarryOverSetsTheModeAfterTheOwner(t *testing.T) {
	defer func(prev func(*os.File, int, int) error) { chown = prev }(chown)
	for _, refused := range []error{nil, syscall.EPERM} {
		var before fs.FileMode
		chown = func(f *os.File, _, _ int) error {
			st, err := f.Stat()
			if err != nil {
				t.Fatal(err)
			}
			before = st.Mode().Perm()
			return refused
		}
		path := legacyFile(t, knownhosts.Line([]string{"192.0.2.10"}, testPublicKey(t)))
		if err := os.Chmod(path, 0o666); err != nil {
			t.Fatal(err)
		}
		if err := CarryOver(path, []HostAddress{{ID: "web", Address: "192.0.2.10"}}); err != nil {
			t.Fatal(err)
		}
		if before != 0o600 {
			t.Errorf("refused %v: mode %v while the owner changed, want 0600", refused, before)
		}
	}
}

func TestCarryOverWhenTheOwnerCannotBeKept(t *testing.T) {
	defer func(prev func(*os.File, int, int) error) { chown = prev }(chown)
	chown = func(f *os.File, _, _ int) error {
		return &fs.PathError{Op: "chown", Path: f.Name(), Err: syscall.EPERM}
	}
	hosts := []HostAddress{{ID: "web", Address: "192.0.2.10"}}
	line := knownhosts.Line([]string{"192.0.2.10"}, testPublicKey(t))
	for mode, want := range map[fs.FileMode]fs.FileMode{0o640: 0o640, 0o666: 0o644, 0o660: 0o640, 0o600: 0o600, 0o440: 0o440} {
		carried := mode != 0o440
		if !carried && os.Geteuid() == 0 {
			continue
		}
		path := legacyFile(t, line)
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
		err := CarryOver(path, hosts)
		if (err == nil) != carried || NeedsCarryOver(path) == carried {
			t.Errorf("%v: carried over %v, %v", mode, !NeedsCarryOver(path), err)
		}
		if st, err := os.Stat(path); err != nil || st.Mode().Perm() != want {
			t.Errorf("%v: the mode is now %v, want %v, %v", mode, st.Mode(), want, err)
		}
		if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".known_hosts-*")); len(left) != 0 {
			t.Errorf("%v: left behind %v", mode, left)
		}
	}
}
