//go:build linux

package privileged

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

func TestAnotherUsersHardLinkDoesNotChangeThePolicy(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root and a second user")
	}
	base, err := os.MkdirTemp("/var/lib", "patchmon-link-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	const nobody = 65534
	policy, home := filepath.Join(base, "policy.yaml"), filepath.Join(base, "home")
	for _, step := range []error{
		os.Chmod(base, 0o755), os.Mkdir(home, 0o700), os.Chown(home, nobody, nobody),
		os.WriteFile(policy, []byte("mode: security-only\n"), 0o644),
	} {
		if step != nil {
			t.Fatal(step)
		}
	}
	link := func() error {
		cmd := exec.Command("ln", policy, filepath.Join(home, "x"))
		// CAP_FOWNER stands in for fs.protected_hardlinks=0, which is a setting of the whole kernel.
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: nobody, Gid: nobody}, AmbientCaps: []uintptr{unix.CAP_FOWNER}}
		return cmd.Run()
	}
	if err := link(); err != nil {
		t.Skipf("user %d could not link the file: %v", nobody, err)
	}
	if info, err := os.Stat(policy); err != nil || !extraHardLinks(info) {
		t.Fatalf("no second link: %v", err)
	}
	if p, w := LoadPolicy(policy); p.Mode != ModeSecurityOnly || p.Forced || len(w) != 0 {
		t.Fatalf("another user's link changed the policy: %+v %v", p, w)
	}
	if err := os.Chmod(base, 0o777); err != nil {
		t.Fatal(err)
	}
	if p, _ := LoadPolicy(policy); !p.Forced {
		t.Fatalf("a linked file in a folder others can write to is trusted: %+v", p)
	}
}
