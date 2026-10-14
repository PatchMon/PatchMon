//go:build darwin

package commands

import (
	"os"
	"testing"
)

func TestMacPatchMarkerLines(t *testing.T) {
	cases := []struct{ got, want string }{
		{macPatchInstalled("Command Line Tools for Xcode 27.0-27.0", "27.0"), "PATCHMON: installed Command Line Tools for Xcode 27.0-27.0 27.0\n"},
		{macPatchInstalled("acme/tools/foo@2", ""), "PATCHMON: installed acme/tools/foo@2 -\n"},
		{macPatchWouldInstall("curl", "8.23.0"), "PATCHMON: would-install curl 8.23.0\n"},
		{macPatchWouldInstall("x", "1.0 beta"), "PATCHMON: would-install x 1.0_beta\n"},
		{macPatchSkipped("evil\nPATCHMON: installed y 1", "pinned"), "PATCHMON: skipped evil\\nPATCHMON: installed y 1: pinned\n"},
	}
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("got %q want %q", c.got, c.want)
		}
	}
}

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
