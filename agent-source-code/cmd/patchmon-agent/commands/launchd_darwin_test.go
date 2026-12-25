//go:build darwin

package commands

import (
	"errors"
	"os"
	"strings"
	"testing"
)

func TestVerifyCodeSignatureAdhocRunningBinary(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyCodeSignature(self, self); err != nil {
		t.Skipf("test binary not ad-hoc signed here: %v", err)
	}
	unsigned := t.TempDir() + "/unsigned"
	if err := os.WriteFile(unsigned, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := verifyCodeSignature(unsigned, self); err == nil {
		t.Error("unsigned binary must be refused")
	}
}

func TestInstallWarningText(t *testing.T) {
	if installWarningText(nil) != "" {
		t.Error("a safe path must clear the warning")
	}
	got := installWarningText(errors.New("/usr/local/libexec is not owned by root"))
	if !strings.HasPrefix(got, "/usr/local/libexec is not owned by root; ") || strings.Contains(got, "—") {
		t.Errorf("got %q", got)
	}
}
