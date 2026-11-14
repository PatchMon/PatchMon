//go:build darwin

package commands

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"patchmon-agent/internal/privileged"
)

func stubMacPolicyOwners(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	me := uint32(os.Getuid())
	oldOwner, oldChown := macPolicyOwnerUID, macPolicyChown
	t.Cleanup(func() { macPolicyOwnerUID, macPolicyChown = oldOwner, oldChown })
	macPolicyOwnerUID = func(info os.FileInfo) (uint32, bool) {
		uid, ok := fileOwnerUID(info)
		if uid == me {
			return 0, ok
		}
		return uid, ok
	}
	macPolicyChown = func(int, int, int) error { return nil }
	return root
}

func TestWriteDefaultPolicyCreatesItWhenMissing(t *testing.T) {
	root := stubMacPolicyOwners(t)
	dir := filepath.Join(root, "patchmon")
	wrote, err := writeDefaultPolicyIn(dir, "policy.yaml", privileged.DefaultMacPolicyYAML())
	if err != nil || !wrote {
		t.Fatalf("wrote %v err %v", wrote, err)
	}
	info, err := os.Lstat(filepath.Join(dir, "policy.yaml"))
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o644 {
		t.Fatalf("policy file %v %v", info, err)
	}
	if di, _ := os.Lstat(dir); di.Mode().Perm() != 0o755 {
		t.Errorf("dir mode %v", di.Mode())
	}
	data, _ := os.ReadFile(filepath.Join(dir, "policy.yaml"))
	got, w := privileged.ParsePolicy(data)
	want := privileged.DefaultPolicy()
	want.MacOSMasDropRoot, want.MacOSAppStoreInstall = true, true
	want.FromFile = true
	if got != want || len(w) != 0 {
		t.Errorf("parsed %+v %v", got, w)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("temporary file left: %v", entries)
	}
	if wrote, err := writeDefaultPolicyIn(dir, "policy.yaml", []byte("mode: report-only\n")); wrote || err != nil {
		t.Errorf("second run: wrote %v err %v", wrote, err)
	}
	if again, _ := os.ReadFile(filepath.Join(dir, "policy.yaml")); string(again) != string(data) {
		t.Error("an existing policy was replaced")
	}
}

func TestWriteDefaultPolicyNeverTouchesAnExistingFile(t *testing.T) {
	root := stubMacPolicyOwners(t)
	dir := filepath.Join(root, "patchmon")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	existing := []byte("mode: security-only\n")
	p := filepath.Join(dir, "policy.yaml")
	if err := os.WriteFile(p, existing, 0o644); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-time.Hour)
	_ = os.Chtimes(p, past, past)
	if wrote, err := writeDefaultPolicyIn(dir, "policy.yaml", privileged.DefaultMacPolicyYAML()); wrote || err != nil {
		t.Fatalf("wrote %v err %v", wrote, err)
	}
	info, _ := os.Stat(p)
	data, _ := os.ReadFile(p)
	if string(data) != string(existing) || !info.ModTime().Equal(past) {
		t.Error("the existing policy was modified")
	}
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "elsewhere.yaml")
	if err := os.Symlink(target, p); err != nil {
		t.Fatal(err)
	}
	if wrote, err := writeDefaultPolicyIn(dir, "policy.yaml", privileged.DefaultMacPolicyYAML()); wrote || err != nil {
		t.Fatalf("symlinked policy: wrote %v err %v", wrote, err)
	}
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Error("the symlink was followed")
	}
}

func TestWriteDefaultPolicyRefusesAnUntrustedDirectory(t *testing.T) {
	root := stubMacPolicyOwners(t)
	realDir := filepath.Join(root, "realDir")
	if err := os.Mkdir(realDir, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "patchmon")
	if err := os.Symlink(realDir, link); err != nil {
		t.Fatal(err)
	}
	writable := filepath.Join(root, "writable")
	if err := os.Mkdir(writable, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(writable, 0o775); err != nil {
		t.Fatal(err)
	}
	openParent := filepath.Join(root, "open")
	if err := os.MkdirAll(openParent, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(openParent, 0o777); err != nil {
		t.Fatal(err)
	}
	for label, dir := range map[string]string{
		"symlinked dir":         link,
		"group-writable dir":    writable,
		"world-writable parent": filepath.Join(openParent, "patchmon"),
	} {
		wrote, err := writeDefaultPolicyIn(dir, "policy.yaml", privileged.DefaultMacPolicyYAML())
		if wrote || err == nil {
			t.Errorf("%s: wrote %v err %v", label, wrote, err)
		}
	}
	for _, p := range []string{filepath.Join(realDir, "policy.yaml"), filepath.Join(writable, "policy.yaml"), filepath.Join(openParent, "patchmon")} {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Errorf("%s was created", p)
		}
	}
	macPolicyOwnerUID = fileOwnerUID
	if wrote, err := writeDefaultPolicyIn(filepath.Join(root, "notroot"), "policy.yaml", privileged.DefaultMacPolicyYAML()); wrote || err == nil {
		t.Errorf("user-owned parents: wrote %v err %v", wrote, err)
	}
}
