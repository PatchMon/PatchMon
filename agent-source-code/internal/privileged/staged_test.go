//go:build !windows

package privileged

import (
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestOpenStaged(t *testing.T) {
	dir := t.TempDir()
	me := os.Geteuid()
	if err := os.WriteFile(filepath.Join(dir, "good"), []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := OpenStaged(dir, "good", me)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := io.ReadAll(f); string(b) != "data" {
		t.Fatal("wrong content")
	}
	_ = f.Close()

	if err := os.Link(filepath.Join(dir, "good"), filepath.Join(dir, "linked")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "good"), filepath.Join(dir, "sym")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"linked", "sym", "../good", "missing"} {
		if f, err := OpenStaged(dir, name, me); err == nil {
			_ = f.Close()
			t.Errorf("%s accepted", name)
		}
	}
	if _, err := OpenStaged(dir, "good", me+1); err == nil {
		t.Error("file of another owner accepted")
	}
	link := dir + "-link"
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(link) })
	if _, err := OpenStaged(link, "good", me); err == nil {
		t.Error("symlinked staging directory accepted")
	}
}
