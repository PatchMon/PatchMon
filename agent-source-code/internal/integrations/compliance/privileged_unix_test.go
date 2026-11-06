//go:build !windows

package compliance

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sirupsen/logrus"
)

func TestInstallStagedSSGUsesOwnDirAndRecordsHash(t *testing.T) {
	stage := t.TempDir()
	prev := helperContentDir
	helperContentDir = filepath.Join(t.TempDir(), "ssg")
	t.Cleanup(func() { helperContentDir = prev })
	const name = "ssg-ubuntu2404-ds.xml"
	if err := os.WriteFile(filepath.Join(stage, name), []byte("<?xml version=\"1.0\"?><x/>"), 0o600); err != nil {
		t.Fatal(err)
	}
	log := logrus.New()
	if err := InstallStagedSSG(log, stage, name, "0.1.79", os.Geteuid()); err != nil {
		t.Fatal(err)
	}
	installed := filepath.Join(helperContentDir, name)
	delivered, err := checkHelperContent(installed)
	if err != nil || !delivered {
		t.Fatalf("delivered=%v err=%v", delivered, err)
	}
	if delivered, _ := checkHelperContent(filepath.Join(scapContentDir, name)); delivered {
		t.Fatal("distribution content treated as agent-delivered")
	}
	if err := os.WriteFile(installed, []byte("<tampered/>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := checkHelperContent(installed); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("tampered content accepted: %v", err)
	}

	if err := os.WriteFile(filepath.Join(stage, "ssg-debian12-ds.xml"), []byte("not xml"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := InstallStagedSSG(log, stage, "ssg-debian12-ds.xml", "0.1.79", os.Geteuid()); err == nil {
		t.Fatal("non-XML content installed")
	}
	if err := os.Symlink("/etc/passwd", filepath.Join(stage, "ssg-rhel9-ds.xml")); err != nil {
		t.Fatal(err)
	}
	if err := InstallStagedSSG(log, stage, "ssg-rhel9-ds.xml", "0.1.79", os.Geteuid()); err == nil {
		t.Fatal("symlinked staged file installed")
	}
}
