//go:build darwin

package homebrew

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBrewLayoutsUseRepositoryOwnership(t *testing.T) {
	want := map[string]string{"/opt/homebrew/bin/brew": "/opt/homebrew", "/usr/local/bin/brew": "/usr/local/Homebrew"}
	for _, l := range brewLayouts {
		if want[l.brew] != l.repo {
			t.Errorf("%s: repo %q, want %q", l.brew, l.repo, want[l.brew])
		}
	}
}

func TestOwnerUID(t *testing.T) {
	repo := filepath.Join(t.TempDir(), "Homebrew")
	if err := os.Mkdir(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	uid, err := ownerUID(repo)
	if os.Geteuid() == 0 {
		if err == nil || !strings.Contains(err.Error(), "owned by root") {
			t.Fatalf("root-owned repository must be refused, got %v", err)
		}
		return
	}
	if err != nil || uid != uint32(os.Geteuid()) {
		t.Fatalf("got %d, %v", uid, err)
	}
	if _, err := ownerUID("/"); err == nil {
		t.Error("root-owned path must be refused")
	}
	if _, err := ownerUID(filepath.Join(repo, "missing")); err == nil {
		t.Error("missing repository must error")
	}
}
