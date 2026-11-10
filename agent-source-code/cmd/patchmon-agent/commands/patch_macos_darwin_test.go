//go:build darwin

package commands

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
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
		macos.ErrAppStoreNoUser:                                  "App Store updates need a user logged in at the Mac",
		macos.ErrAppStoreNotAdmin:                                "App Store updates need an administrator to be logged in",
		errors.New(`invalid App Store app ID "x"`):               `invalid App Store app ID "x"`,
	}
	for err, want := range cases {
		if got := appStoreSkipReason(err); got != want {
			t.Errorf("%v: got %q want %q", err, got, want)
		}
	}
}

func TestRunMacOSAppStoreSkipsWithoutBundledMas(t *testing.T) {
	stubAppStore(t,
		func(context.Context) (macos.ConsoleUser, error) { return macos.ConsoleUser{}, macos.ErrMasNotBundled },
		func(context.Context, macos.ConsoleUser, string) (*exec.Cmd, error) {
			t.Fatal("no update may be built without the bundled mas")
			return nil, nil
		})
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

func stubAppStore(t *testing.T, prepare func(context.Context) (macos.ConsoleUser, error), command func(context.Context, macos.ConsoleUser, string) (*exec.Cmd, error)) {
	t.Helper()
	oldPrepare, oldCommand, oldDrop := prepareAppStoreUpdates, appStoreUpdateCommand, appStoreDropRoot
	t.Cleanup(func() {
		prepareAppStoreUpdates, appStoreUpdateCommand, appStoreDropRoot = oldPrepare, oldCommand, oldDrop
	})
	prepareAppStoreUpdates, appStoreUpdateCommand = prepare, command
	appStoreDropRoot = func() bool { return false }
}

func TestRunMacOSAppStorePerAppRefusal(t *testing.T) {
	var built []string
	stubAppStore(t,
		func(context.Context) (macos.ConsoleUser, error) { return macos.ConsoleUser{Name: "alice"}, nil },
		func(_ context.Context, _ macos.ConsoleUser, id string) (*exec.Cmd, error) {
			built = append(built, id)
			if id == "1" {
				return nil, errors.New(`invalid App Store app ID "1"`)
			}
			return nil, fmt.Errorf("%w: /usr/local is a symlink", macos.ErrMasUntrusted)
		})
	var full strings.Builder
	sink := newStreamSink(nil, "test-run", &full)
	actions := []packages.MacOSPatchAction{{Name: "1", ReportName: "One", Version: "2"}, {Name: "2", ReportName: "Two", Version: "2"}}
	if failures := runMacOSAppStore(context.Background(), sink, nil, actions, false); len(failures) != 0 {
		t.Fatalf("refused updates must not fail the run: %v", failures)
	}
	sink.Flush()
	want := "PATCHMON: skipped One: invalid App Store app ID \"1\"\nPATCHMON: skipped Two: " + macos.ErrMasUntrusted.Error() + "\n"
	if full.String() != want || len(built) != 2 {
		t.Fatalf("got %q after building %v", full.String(), built)
	}
}

func TestRunMacOSAppStoreCancelledWritesNothing(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	stubAppStore(t,
		func(context.Context) (macos.ConsoleUser, error) {
			cancel()
			return macos.ConsoleUser{}, fmt.Errorf("%w: codesign: signal: killed", macos.ErrMasUntrusted)
		},
		func(context.Context, macos.ConsoleUser, string) (*exec.Cmd, error) {
			t.Fatal("no update may be built after cancellation")
			return nil, nil
		})
	var full strings.Builder
	sink := newStreamSink(nil, "test-run", &full)
	if failures := runMacOSAppStore(ctx, sink, nil, []packages.MacOSPatchAction{{Name: "1", ReportName: "One", Version: "2"}}, false); len(failures) != 0 {
		t.Fatalf("got failures %v", failures)
	}
	sink.Flush()
	if full.String() != "" {
		t.Fatalf("a cancelled run must not report an integrity failure: %q", full.String())
	}
}

func TestRunMacOSAppStoreDropRootUsesTheTrampoline(t *testing.T) {
	rootRuns := 0
	stubAppStore(t,
		func(context.Context) (macos.ConsoleUser, error) {
			return macos.ConsoleUser{Name: "alice", UID: 501, GID: 20, Home: "/Users/alice"}, nil
		},
		func(context.Context, macos.ConsoleUser, string) (*exec.Cmd, error) {
			rootRuns++
			return nil, errors.New("root path used")
		})
	appStoreDropRoot = func() bool { return true }
	var full strings.Builder
	sink := newStreamSink(nil, "test-run", &full)
	runMacOSAppStore(context.Background(), sink, nil, []packages.MacOSPatchAction{{Name: "1", ReportName: "One", Version: "2"}}, false)
	sink.Flush()
	if rootRuns != 0 || !strings.HasPrefix(full.String(), "App Store updates run without root") {
		t.Fatalf("drop-root mode must not build the root command: %d runs, output %q", rootRuns, full.String())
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

func TestRunMacOSAppStoreKnownMasRefusals(t *testing.T) {
	outputs := map[string]string{
		"361285480": "Error: No downloads initiated for ADAM ID 361285480",
		"1":         "Error: some other failure",
		"803453959": "==> Downloading Slack for Desktop (4.53.280)\nError: PatchMon's build of mas does not run the App Store installer fallback; update this app in the App Store",
	}
	stubAppStore(t,
		func(context.Context) (macos.ConsoleUser, error) { return macos.ConsoleUser{Name: "alice"}, nil },
		func(ctx context.Context, _ macos.ConsoleUser, id string) (*exec.Cmd, error) {
			return exec.CommandContext(ctx, "/bin/sh", "-c", `printf '%s\n' "$0" >&2; exit 1`, outputs[id]), nil
		})
	appStoreAutoUpdate = func() (bool, bool) { return false, true }
	t.Cleanup(func() { appStoreAutoUpdate = macos.AppStoreAutoUpdate })
	var full strings.Builder
	sink := newStreamSink(nil, "test-run", &full)
	actions := []packages.MacOSPatchAction{
		{Name: "361285480", ReportName: "Keynote", Version: "15.4"},
		{Name: "803453959", ReportName: "Slack", Version: "4.53.280"},
		{Name: "1", ReportName: "Other", Version: "2"},
	}
	failures := runMacOSAppStore(context.Background(), sink, nil, actions, false)
	if len(failures) != 1 || !strings.HasPrefix(failures[0], "mas update Other: ") {
		t.Fatalf("only the unknown error may fail the run: %v", failures)
	}
	sink.Flush()
	for _, want := range []string{
		"PATCHMON: skipped Keynote: " + masNotOwnedReason + "\n",
		"PATCHMON: skipped Slack: " + masInstallerRefusedReason() + "\n",
		"PATCHMON: skipped Other: mas update failed: exit status 1\n",
	} {
		if !strings.Contains(full.String(), want) {
			t.Errorf("missing %q in %q", want, full.String())
		}
	}
	if !strings.Contains(masInstallerRefusedReason(), "(they are off;") {
		t.Errorf("reason does not say automatic updates are off: %q", masInstallerRefusedReason())
	}
}

func TestMasRefusalReasonNeedsTheExactLine(t *testing.T) {
	t.Cleanup(func() { appStoreAutoUpdate = macos.AppStoreAutoUpdate })
	for _, out := range []string{
		"Error: No downloads initiated for ADAM ID 1",
		"Error: No downloads initiated for ADAM ID 3612854801",
		"==> Downloading Error: PatchMon's build of mas does not run the App Store installer fallback; update this app in the App Store",
		"Error: some other failure",
	} {
		if reason, ok := masRefusalReason(out, "361285480"); ok {
			t.Errorf("%q matched as %q", out, reason)
		}
	}
	for _, c := range []struct {
		on, known bool
		want      string
	}{
		{true, true, "(they are on)"},
		{false, false, "when automatic updates are on"},
	} {
		appStoreAutoUpdate = func() (bool, bool) { return c.on, c.known }
		got := masInstallerRefusedReason()
		if !strings.Contains(got, c.want) || (!c.known && strings.Contains(got, "(they are")) {
			t.Errorf("on=%v known=%v: %q", c.on, c.known, got)
		}
	}
}
