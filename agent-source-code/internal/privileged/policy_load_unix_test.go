//go:build !windows

package privileged

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestLoadPolicyRefusesAFIFOWithoutBlocking(t *testing.T) {
	path := filepath.Join(t.TempDir(), "policy.yaml")
	if err := syscall.Mkfifo(path, 0o644); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	done := make(chan []string, 1)
	go func() {
		_, w := LoadPolicy(path)
		done <- w
	}()
	select {
	case w := <-done:
		if len(w) == 0 || !strings.Contains(w[0], "not a regular file") {
			t.Fatalf("warnings %v", w)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("LoadPolicy blocked opening a FIFO")
	}
}

func TestExtraHardLinks(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "policy.yaml")
	if err := os.WriteFile(path, []byte("mode: full\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(path)
	if extraHardLinks(info) {
		t.Fatal("a single link reported as extra")
	}
	if err := os.Link(path, filepath.Join(dir, "other")); err != nil {
		t.Fatal(err)
	}
	info, _ = os.Stat(path)
	if !extraHardLinks(info) {
		t.Fatal("a second hard link was not noticed")
	}
}
