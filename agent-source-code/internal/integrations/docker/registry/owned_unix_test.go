//go:build !windows

package registry

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestReadOwnedRegularFile(t *testing.T) {
	dir := t.TempDir()
	uid := uint32(os.Getuid())
	file := filepath.Join(dir, "config.json")
	if err := os.WriteFile(file, []byte(`{"auths":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if data, err := readOwnedRegularFile(file, uid, 1<<20); err != nil || string(data) != `{"auths":{}}` {
		t.Fatalf("regular file: %q, %v", data, err)
	}
	if _, err := readOwnedRegularFile(file, uid+1, 1<<20); err == nil {
		t.Error("a file owned by someone else must be refused")
	}
	if _, err := readOwnedRegularFile(file, uid, 4); err == nil {
		t.Error("an oversized file must be refused")
	}

	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	if _, err := readOwnedRegularFile(link, uid, 1<<20); err == nil {
		t.Error("a symlink must be refused")
	}

	fifo := filepath.Join(dir, "fifo.json")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := readOwnedRegularFile(fifo, uid, 1<<20)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Error("a FIFO must be refused")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("opening a FIFO blocked")
	}

	if _, err := readOwnedRegularFile(filepath.Join(dir, "missing.json"), uid, 1<<20); !os.IsNotExist(err) {
		t.Errorf("missing file: %v", err)
	}
}
