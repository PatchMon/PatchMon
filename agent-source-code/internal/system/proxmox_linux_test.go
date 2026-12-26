package system

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"patchmon-agent/internal/pkgmgr"

	"github.com/sirupsen/logrus"
)

func TestDetectOSFailsOnDpkgQueryOnlyWhereAptIsUsed(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "dpkg-query"), []byte("#!/bin/sh\nexit 2\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	logger := logrus.New()
	logger.SetOutput(io.Discard)
	osType, _, err := New(logger).DetectOS()
	if pkgmgr.Detect() == "apt" {
		if err == nil {
			t.Errorf("an apt host that could not be checked was reported as %q", osType)
		}
		return
	}
	if err != nil || osType == "" {
		t.Errorf("os type %q, err %v", osType, err)
	}
}
