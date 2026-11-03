//go:build darwin

package docker

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestTrustedHomeSocket(t *testing.T) {
	base, err := os.MkdirTemp("/tmp", "pmd")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	home := filepath.Join(base, "h")
	outside := filepath.Join(base, "o")
	for _, d := range []string{filepath.Join(home, ".docker", "run"), outside} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	sock := filepath.Join(home, ".docker", "run", "docker.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Skipf("unix socket: %v", err)
	}
	defer func() { _ = l.Close() }()
	evil := filepath.Join(outside, "evil.sock")
	l2, err := net.Listen("unix", evil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l2.Close() }()
	uid := uint32(os.Getuid())

	if !trustedHomeSocket(sock, home, uid) {
		t.Error("own socket in home must be trusted")
	}
	if trustedHomeSocket(sock, home, uid+1) {
		t.Error("socket owned by another user must be refused")
	}
	inLink := filepath.Join(home, ".rd-docker.sock")
	if err := os.Symlink(sock, inLink); err != nil {
		t.Fatal(err)
	}
	if !trustedHomeSocket(inLink, home, uid) {
		t.Error("symlink staying inside home must be trusted")
	}
	outLink := filepath.Join(home, ".orbstack-docker.sock")
	if err := os.Symlink(evil, outLink); err != nil {
		t.Fatal(err)
	}
	if trustedHomeSocket(outLink, home, uid) {
		t.Error("symlink leaving home must be refused")
	}
	if err := os.Symlink(outside, filepath.Join(home, ".colima")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(evil, filepath.Join(outside, "docker.sock")); err != nil {
		t.Fatal(err)
	}
	if trustedHomeSocket(filepath.Join(home, ".colima", "docker.sock"), home, uid) {
		t.Error("symlinked directory leaving home must be refused")
	}
}
