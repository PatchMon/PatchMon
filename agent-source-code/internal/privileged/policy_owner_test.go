//go:build !windows

package privileged

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadPolicyDistrustsFilesRootDoesNotControl(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "policy.yaml")
	if err := os.WriteFile(p, []byte("mode: full\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, w := LoadPolicy(p)
	if os.Geteuid() == 0 {
		if got.Mode != ModeFull || len(w) != 0 {
			t.Fatalf("root-owned 0644 policy refused: %+v %v", got, w)
		}
		if err := os.Chmod(p, 0o664); err != nil {
			t.Fatal(err)
		}
		got, w = LoadPolicy(p)
		if got.Mode != ModeReportOnly || len(w) == 0 || !strings.Contains(w[0], "writable") {
			t.Fatalf("group-writable policy trusted: %+v %v", got, w)
		}
		return
	}
	if got.Mode != ModeReportOnly || len(w) == 0 || !strings.Contains(w[0], "not owned by root") {
		t.Fatalf("policy owned by uid %d trusted: %+v %v", os.Geteuid(), got, w)
	}
	link := filepath.Join(dir, "link.yaml")
	if err := os.Symlink(p, link); err != nil {
		t.Fatal(err)
	}
	if got, _ := LoadPolicy(link); got.Mode != ModeReportOnly {
		t.Fatalf("symlinked policy trusted: %+v", got)
	}
}
