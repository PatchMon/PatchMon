package packages

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestZypperConfWithoutLocks(t *testing.T) {
	src := t.TempDir()
	host := filepath.Join(src, "zypp.conf")
	if err := os.WriteFile(host, []byte("[main]\nsolver.onlyRequires = true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	prev, prevDirs := zypperConfPaths, zypperDropInDirs
	t.Cleanup(func() { zypperConfPaths, zypperDropInDirs = prev, prevDirs })
	zypperConfPaths = []string{filepath.Join(src, "missing.conf"), host}
	vendor, admin := filepath.Join(src, "usr.d"), filepath.Join(src, "etc.d")
	zypperDropInDirs = []string{vendor, admin}
	for name, body := range map[string]string{
		"usr.d/10-a.conf": "from = vendor-a\n",
		"usr.d/20-b.conf": "[main]\nfrom = vendor-b\n",
		"etc.d/20-b.conf": "[main]\nfrom = admin-b\n",
		"etc.d/notes.txt": "ignored\n",
	} {
		p := filepath.Join(src, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("ZYPP_CONF", "")

	dir := t.TempDir()
	conf, err := ZypperConfWithoutLocks(dir)
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(conf)
	if err != nil {
		t.Fatal(err)
	}
	locks := filepath.Join(dir, "locks")
	if !strings.HasPrefix(string(body), "[main]\nsolver.onlyRequires = true\n") || !strings.HasSuffix(string(body), "\n[main]\nlocksfile.path = "+locks+"\n") {
		t.Errorf("conf %q", body)
	}
	if a, b := strings.Index(string(body), "[patchmon-unsectioned]\nfrom = vendor-a"), strings.Index(string(body), "admin-b"); a < 0 || b < a || strings.Contains(string(body), "vendor-b") || strings.Contains(string(body), "ignored") {
		t.Errorf("drop-ins %q", body)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "locks")); err != nil || len(b) != 0 {
		t.Errorf("locks %q %v", b, err)
	}

	other := filepath.Join(src, "custom.conf")
	if err := os.WriteFile(other, []byte("[main]\ncustom = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ZYPP_CONF", other)
	conf, err = ZypperConfWithoutLocks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if body, _ := os.ReadFile(conf); !strings.HasPrefix(string(body), "[main]\ncustom = 1\n") || strings.Contains(string(body), "vendor-a") {
		t.Errorf("ZYPP_CONF not used: %q", body)
	}
}
