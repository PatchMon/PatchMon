//go:build linux

package privileged

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestPeerUIDReadsKernelCredentials(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "p.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	go func() {
		c, err := net.Dial("unix", sock)
		if err == nil {
			defer func() { _ = c.Close() }()
			var b [1]byte
			_, _ = c.Read(b[:])
		}
	}()
	conn, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	uid, err := peerUID(conn)
	if err != nil {
		t.Fatal(err)
	}
	if int(uid) != os.Geteuid() {
		t.Fatalf("peer uid %d, want %d", uid, os.Geteuid())
	}
}
