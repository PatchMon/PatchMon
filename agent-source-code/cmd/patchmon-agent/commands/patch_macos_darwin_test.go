//go:build darwin

package commands

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"patchmon-agent/internal/macos"
	"patchmon-agent/internal/packages"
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

func TestAppStoreSkipReason(t *testing.T) {
	cases := map[error]string{
		macos.ErrMasNotBundled: "App Store updates need the latest PatchMon Agent package installed",
		fmt.Errorf("%w: /x is a symlink", macos.ErrMasUntrusted): macos.ErrMasUntrusted.Error(),
		macos.ErrAppStoreNotAdmin:                                "App Store updates need an administrator logged in at the Mac",
		macos.ErrAppStoreNoUser:                                  "App Store updates need a user logged in at the Mac",
		errors.New(`invalid App Store app ID "x"`):               `invalid App Store app ID "x"`,
	}
	for err, want := range cases {
		if got := appStoreSkipReason(err); got != want {
			t.Errorf("%v: got %q want %q", err, got, want)
		}
	}
}

func TestRunMacOSAppStoreSkipsWithoutBundledMas(t *testing.T) {
	old := prepareAppStoreUpdates
	t.Cleanup(func() { prepareAppStoreUpdates = old })
	prepareAppStoreUpdates = func(context.Context) (macos.ConsoleUser, error) { return macos.ConsoleUser{}, macos.ErrMasNotBundled }
	var full strings.Builder
	sink := newStreamSink(nil, "test-run", &full)
	actions := []packages.MacOSPatchAction{
		{Name: "361285480", ReportName: "Keynote", Version: "15.1"},
		{Name: "409183694", ReportName: "Pages", Version: "15.1"},
	}
	for _, dryRun := range []bool{false, true} {
		full.Reset()
		if failures := runMacOSAppStore(context.Background(), sink, nil, actions, dryRun); len(failures) != 0 {
			t.Fatalf("dry run %v: unavailable App Store updates must not fail the run: %v", dryRun, failures)
		}
		sink.Flush()
		lines := strings.Split(strings.TrimSuffix(full.String(), "\n"), "\n")
		if len(lines) != 3 {
			t.Fatalf("dry run %v: want one reason line and one skipped line per app, got %q", dryRun, lines)
		}
		reason := lines[0]
		if reason != "App Store updates need the latest PatchMon Agent package installed" {
			t.Fatalf("reason line %q", reason)
		}
		for i, a := range actions {
			if want := "PATCHMON: skipped " + a.ReportName + ": " + reason; lines[i+1] != want {
				t.Errorf("got %q want %q", lines[i+1], want)
			}
		}
	}
}
