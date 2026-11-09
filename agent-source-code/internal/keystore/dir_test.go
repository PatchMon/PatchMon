package keystore

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestDefaultDirPerPlatform(t *testing.T) {
	got := Default()
	if got.UID != 0 || got.Dir != DefaultDir() {
		t.Fatalf("Default() = %+v", got)
	}
	want := map[string]string{"linux": "/var/lib/patchmon-helper", "darwin": "/etc/patchmon/keys", "freebsd": "/etc/patchmon/keys"}[runtime.GOOS]
	switch {
	case runtime.GOOS == "windows":
		if !strings.EqualFold(filepath.Base(filepath.Dir(got.Dir)), "PatchMon") || filepath.Base(got.Dir) != "keys" {
			t.Fatalf("DefaultDir() = %q", got.Dir)
		}
	case want != "" && got.Dir != want:
		t.Fatalf("DefaultDir() = %q, want %q", got.Dir, want)
	}
}
