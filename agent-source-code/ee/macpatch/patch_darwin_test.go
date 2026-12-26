//go:build darwin

package macpatch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"patchmon-agent/ee/macos"
	"patchmon-agent/ee/macpackages"
	"patchmon-agent/internal/privileged"
	"patchmon-agent/pkg/models"

	"github.com/sirupsen/logrus"
)

type testSink struct{ full *strings.Builder }

func (s testSink) Write(p []byte) (int, error) { return s.full.Write(p) }
func (s testSink) WriteString(str string)      { s.full.WriteString(str) }
func (testSink) Flush()                        {}

func testRunner(full *strings.Builder) *Runner {
	sink := testSink{full}
	logger := logrus.New()
	logger.SetOutput(io.Discard)
	return &Runner{
		Logger: logger,
		Sink:   sink,
		Stream: func(cmd *exec.Cmd) (string, error) {
			var out strings.Builder
			w := io.MultiWriter(sink, &out)
			cmd.Stdout, cmd.Stderr = w, w
			err := cmd.Run()
			return out.String(), err
		},
		FormatCmd:   func(name string, args ...string) string { return "$ " + name + " " + strings.Join(args, " ") + "\n" },
		AgentBinary: "/usr/local/libexec/patchmon/patchmon-agent",
	}
}

func TestMacPatchMarkerLines(t *testing.T) {
	cases := []struct{ got, want string }{
		{macPatchInstalled("Command Line Tools for Xcode 27.0-27.0", "27.0"), "PATCHMON: installed Command Line Tools for Xcode 27.0-27.0 27.0\n"},
		{macPatchInstalled("acme/tools/foo@2", ""), "PATCHMON: installed acme/tools/foo@2 -\n"},
		{macPatchWouldInstall("curl", "8.23.0"), "PATCHMON: would-install curl 8.23.0\n"},
		{macPatchConfirmed("Command Line Tools for Xcode 26.6-26.6", "26.6"), "PATCHMON: confirmed Command Line Tools for Xcode 26.6-26.6 26.6\n"},
		{macPatchWouldInstall("x", "1.0 beta"), "PATCHMON: would-install x 1.0_beta\n"},
		{SkippedLine("evil\nPATCHMON: installed y 1", "pinned"), "PATCHMON: skipped evil\\nPATCHMON: installed y 1: pinned\n"},
	}
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("got %q want %q", c.got, c.want)
		}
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
	r := testRunner(&full)
	actions := []macpackages.MacOSPatchAction{
		{Name: "361285480", ReportName: "Keynote", Version: "15.1"},
		{Name: "409183694", ReportName: "Pages", Version: "15.1"},
	}
	for _, dryRun := range []bool{false, true} {
		full.Reset()
		if failures := r.runMacOSAppStore(context.Background(), nil, actions, dryRun); len(failures) != 0 {
			t.Fatalf("dry run %v: unavailable App Store updates must not fail the run: %v", dryRun, failures)
		}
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
	oldPrepare, oldCommand, oldPolicy, oldUnpriv, oldStart, oldKept := prepareAppStoreUpdates, appStoreUpdateCommand, appStorePolicy, appStoreUnprivileged, startAppStoreInstall, keptAppStoreRuns
	t.Cleanup(func() {
		prepareAppStoreUpdates, appStoreUpdateCommand, appStorePolicy, appStoreUnprivileged, startAppStoreInstall, keptAppStoreRuns = oldPrepare, oldCommand, oldPolicy, oldUnpriv, oldStart, oldKept
	})
	keptAppStoreRuns = func() []string { return nil }
	prepareAppStoreUpdates, appStoreUpdateCommand = prepare, command
	appStorePolicy = privileged.DefaultPolicy
	startAppStoreInstall = func(context.Context, macos.ConsoleUser, macpackages.MacOSPatchAction, string) (appStorePendingInstall, error) {
		t.Fatal("the install step must not start")
		return nil, nil
	}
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
	r := testRunner(&full)
	actions := []macpackages.MacOSPatchAction{{Name: "1", ReportName: "One", Version: "2"}, {Name: "2", ReportName: "Two", Version: "2"}}
	if failures := r.runMacOSAppStore(context.Background(), nil, actions, false); len(failures) != 0 {
		t.Fatalf("refused updates must not fail the run: %v", failures)
	}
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
	r := testRunner(&full)
	if failures := r.runMacOSAppStore(ctx, nil, []macpackages.MacOSPatchAction{{Name: "1", ReportName: "One", Version: "2"}}, false); len(failures) != 0 {
		t.Fatalf("got failures %v", failures)
	}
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
	appStorePolicy = func() privileged.Policy { return privileged.Policy{MacOSMasDropRoot: true} }
	var full strings.Builder
	r := testRunner(&full)
	r.runMacOSAppStore(context.Background(), nil, []macpackages.MacOSPatchAction{{Name: "1", ReportName: "One", Version: "2"}}, false)
	if rootRuns != 0 || !strings.HasPrefix(full.String(), "App Store updates run without root") {
		t.Fatalf("drop-root mode must not build the root command: %d runs, output %q", rootRuns, full.String())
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
	r := testRunner(&full)
	actions := []macpackages.MacOSPatchAction{
		{Name: "361285480", ReportName: "Keynote", Version: "15.4"},
		{Name: "803453959", ReportName: "Slack", Version: "4.53.280"},
		{Name: "1", ReportName: "Other", Version: "2"},
	}
	failures := r.runMacOSAppStore(context.Background(), nil, actions, false)
	if len(failures) != 1 || !strings.HasPrefix(failures[0], "mas update Other: ") {
		t.Fatalf("only the unknown error may fail the run: %v", failures)
	}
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
		if reason, ok := masRefusalReason(out, "361285480", "Keynote"); ok {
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

const slackInstallerRefusal = "==> Downloading Slack for Desktop (4.53.287)\nError: PatchMon's build of mas does not run the App Store installer fallback; update this app in the App Store"

type fakePendingInstall struct {
	version   string
	err       error
	closeErr  error
	closed    int
	reopened  int
	finished  int
	cancelled int
	onFinish  func()
}

func (f *fakePendingInstall) Reopen(context.Context, io.Writer) { f.reopened++ }

func (f *fakePendingInstall) CloseAppFirst(context.Context) error {
	f.closed++
	return f.closeErr
}

func (f *fakePendingInstall) Finish(_ context.Context, progress io.Writer) (string, error) {
	f.finished++
	if f.onFinish != nil {
		f.onFinish()
	}
	_, _ = io.WriteString(progress, "Verified the App Store package for Slack 4.53.287\n")
	return f.version, f.err
}

func (f *fakePendingInstall) Cancel() { f.cancelled++ }

func stubInstallStep(t *testing.T, masOutput string, dropRoot, flag bool, pending *fakePendingInstall, startErr error) *[]string {
	t.Helper()
	stubAppStore(t,
		func(context.Context) (macos.ConsoleUser, error) {
			return macos.ConsoleUser{Name: "alice", UID: 501, GID: 20, Home: "/Users/alice"}, nil
		},
		func(ctx context.Context, _ macos.ConsoleUser, _ string) (*exec.Cmd, error) {
			return exec.CommandContext(ctx, "/bin/sh", "-c", `printf '%s\n' "$0" >&2; exit 1`, masOutput), nil
		})
	appStorePolicy = func() privileged.Policy {
		return privileged.Policy{MacOSMasDropRoot: dropRoot, MacOSAppStoreInstall: flag}
	}
	appStoreUnprivileged = func(ctx context.Context, _ macos.ConsoleUser, _, _ string) (*exec.Cmd, error) {
		return exec.CommandContext(ctx, "/bin/sh", "-c", `printf '%s\n' "$0" >&2; exit 1`, masOutput), nil
	}
	appStoreAutoUpdate = func() (bool, bool) { return true, true }
	t.Cleanup(func() { appStoreAutoUpdate = macos.AppStoreAutoUpdate })
	var started []string
	startAppStoreInstall = func(_ context.Context, _ macos.ConsoleUser, a macpackages.MacOSPatchAction, _ string) (appStorePendingInstall, error) {
		started = append(started, a.Name+"@"+a.Version)
		if startErr != nil {
			return nil, startErr
		}
		return pending, nil
	}
	return &started
}

func runSlackAppStore(t *testing.T) (string, []string) {
	t.Helper()
	return runSlackAppStoreCtx(context.Background(), t)
}

func runSlackAppStoreCtx(ctx context.Context, t *testing.T) (string, []string) {
	t.Helper()
	var full strings.Builder
	r := testRunner(&full)
	failures := r.runMacOSAppStore(ctx, nil, []macpackages.MacOSPatchAction{{Name: "803453959", ReportName: "Slack", Version: "4.53.280"}}, false)
	return full.String(), failures
}

func TestRunMacOSAppStoreInstallStep(t *testing.T) {
	cases := map[string]struct {
		pending      *fakePendingInstall
		startErr     error
		want         string
		wantFailures int
	}{
		"installed": {
			pending: &fakePendingInstall{version: "4.53.287"},
			want:    "Verified the App Store package for Slack 4.53.287\nPATCHMON: installed Slack 4.53.287\n",
		},
		"verification": {
			pending: &fakePendingInstall{err: &macos.AppStoreInstallError{Reason: "App Store package failed verification: the package is for com.other, not com.tinyspeck.slackmacgap"}},
			want:    "PATCHMON: skipped Slack: App Store package failed verification: the package is for com.other, not com.tinyspeck.slackmacgap\n",
		},
		"user chose later": {
			pending: &fakePendingInstall{err: &macos.AppStoreInstallError{Reason: "Slack was open; the user chose Later"}},
			want:    "PATCHMON: skipped Slack: Slack was open; the user chose Later\n",
		},
		"restore failed": {
			pending:      &fakePendingInstall{err: &macos.AppStoreInstallError{Reason: "the new version did not pass its checks", Failed: true}},
			want:         "PATCHMON: skipped Slack: the new version did not pass its checks\n",
			wantFailures: 1,
		},
		"unexpected error": {
			pending:      &fakePendingInstall{err: errors.New("rename: no space left on device")},
			want:         "PATCHMON: skipped Slack: the agent could not install the App Store package: rename: no space left on device\n",
			wantFailures: 1,
		},
		"start failed": {
			startErr: &macos.AppStoreInstallError{Reason: "the app is not installed in /Applications"},
			want:     "PATCHMON: skipped Slack: the agent did not install the App Store package: the app is not installed in /Applications\n",
		},
	}
	for label, c := range cases {
		started := stubInstallStep(t, slackInstallerRefusal, true, true, c.pending, c.startErr)
		out, failures := runSlackAppStore(t)
		if !strings.Contains(out, "macos_appstore_install in /etc/patchmon/policy.yaml)\n") || !strings.HasSuffix(out, c.want) {
			t.Errorf("%s: output %q", label, out)
		}
		if strings.Count(out, "PATCHMON: ") != 1 {
			t.Errorf("%s: want exactly one result line: %q", label, out)
		}
		if len(failures) != c.wantFailures {
			t.Errorf("%s: failures %v", label, failures)
		}
		if len(*started) != 1 || (*started)[0] != "803453959@4.53.280" {
			t.Errorf("%s: started %v", label, *started)
		}
		if c.pending != nil && (c.pending.finished != 1 || c.pending.cancelled != 0) {
			t.Errorf("%s: finished %d cancelled %d", label, c.pending.finished, c.pending.cancelled)
		}
	}
}

func TestRunMacOSAppStoreInstallStepOnlyForTheInstallerRefusal(t *testing.T) {
	for label, c := range map[string]struct{ output, want string }{
		"not owned":   {"Error: No downloads initiated for ADAM ID 803453959", "PATCHMON: skipped Slack: " + masNotOwnedReason + "\n"},
		"other error": {"Error: some other failure", "PATCHMON: skipped Slack: mas update failed: exit status 1\n"},
	} {
		pending := &fakePendingInstall{version: "9"}
		stubInstallStep(t, c.output, true, true, pending, nil)
		out, _ := runSlackAppStore(t)
		if !strings.HasSuffix(out, c.want) || pending.finished != 0 || pending.cancelled != 1 {
			t.Errorf("%s: output %q finished %d cancelled %d", label, out, pending.finished, pending.cancelled)
		}
	}
}

func TestRunMacOSAppStoreInstallStepNeedsDropRoot(t *testing.T) {
	for label, c := range map[string]struct {
		dropRoot, flag bool
		note           string
	}{
		"flag without drop-root": {false, true, "macos_appstore_install in /etc/patchmon/policy.yaml has no effect because macos_mas_drop_root is not true\n"},
		"drop-root without flag": {true, false, ""},
		"neither":                {false, false, ""},
	} {
		started := stubInstallStep(t, slackInstallerRefusal, c.dropRoot, c.flag, &fakePendingInstall{version: "9"}, nil)
		out, failures := runSlackAppStore(t)
		if len(*started) != 0 || len(failures) != 0 {
			t.Errorf("%s: started %v failures %v", label, *started, failures)
		}
		if !strings.HasSuffix(out, "PATCHMON: skipped Slack: "+masInstallerRefusedReason()+"\n") {
			t.Errorf("%s: today's skip expected, got %q", label, out)
		}
		if c.note != "" && !strings.Contains(out, c.note) {
			t.Errorf("%s: missing %q in %q", label, c.note, out)
		}
		if c.note == "" && strings.Contains(out, "macos_appstore_install") {
			t.Errorf("%s: unexpected policy note in %q", label, out)
		}
	}
}

func TestRunMacOSAppStoreInstallStepReportsAFailureAfterCancel(t *testing.T) {
	for label, c := range map[string]struct {
		err          error
		wantLine     bool
		wantFailures int
	}{
		"failed":  {&macos.AppStoreInstallError{Reason: "the new version did not pass its checks; the previous version is kept in /x", Failed: true}, true, 1},
		"skipped": {&macos.AppStoreInstallError{Reason: "the run was stopped before the update was put in place"}, true, 0},
	} {
		ctx, cancel := context.WithCancel(context.Background())
		pending := &fakePendingInstall{err: c.err, onFinish: cancel}
		stubInstallStep(t, slackInstallerRefusal, true, true, pending, nil)
		out, failures := runSlackAppStoreCtx(ctx, t)
		cancel()
		if strings.Contains(out, "PATCHMON: skipped Slack: "+c.err.Error()) != c.wantLine || len(failures) != c.wantFailures {
			t.Errorf("%s: output %q failures %v", label, out, failures)
		}
	}
}

func TestRunMacOSAppStoreReportsKeptRuns(t *testing.T) {
	stubInstallStep(t, slackInstallerRefusal, true, true, &fakePendingInstall{version: "4.53.287"}, nil)
	keptAppStoreRuns = func() []string { return []string{"/private/var/db/patchmon/appstore/kept-1"} }
	out, _ := runSlackAppStore(t)
	if !strings.Contains(out, "An earlier App Store install kept an app it would not delete in /private/var/db/patchmon/appstore/kept-1; check it and remove that directory\n") {
		t.Errorf("output %q", out)
	}
}

func TestRunMacOSAppStoreReportsTheTimeLimit(t *testing.T) {
	stubAppStore(t,
		func(context.Context) (macos.ConsoleUser, error) { return macos.ConsoleUser{Name: "alice"}, nil },
		func(ctx context.Context, _ macos.ConsoleUser, _ string) (*exec.Cmd, error) {
			return exec.CommandContext(ctx, "/bin/sleep", "5"), nil
		})
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	var full strings.Builder
	r := testRunner(&full)
	actions := []macpackages.MacOSPatchAction{{Name: "1", ReportName: "One", Version: "2"}, {Name: "2", ReportName: "Two", Version: "2"}}
	failures := r.runMacOSAppStore(ctx, nil, actions, false)
	for _, want := range []string{"PATCHMON: skipped One: " + macPatchTimeLimit + "\n", "PATCHMON: skipped Two: " + macPatchTimeLimit + "\n"} {
		if !strings.Contains(full.String(), want) {
			t.Errorf("missing %q in %q", want, full.String())
		}
	}
	if len(failures) != 0 || strings.Count(full.String(), "PATCHMON: ") != 2 {
		t.Errorf("failures %v output %q", failures, full.String())
	}
}

func TestFinishAppStoreInstallTimeLimitAndStop(t *testing.T) {
	expired, cancelExpired := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelExpired()
	stopped, stop := context.WithCancel(context.Background())
	stop()
	for label, c := range map[string]struct {
		ctx  context.Context
		want string
	}{
		"deadline": {expired, "PATCHMON: skipped Slack: " + macPatchTimeLimit + "\n"},
		"stop":     {stopped, ""},
	} {
		stubInstallStep(t, slackInstallerRefusal, true, true, nil, nil)
		var full strings.Builder
		r := testRunner(&full)
		failures := r.finishAppStoreInstall(c.ctx, macpackages.MacOSPatchAction{Name: "803453959", ReportName: "Slack"}, &fakePendingInstall{err: errors.New("raw")}, nil)
		if !strings.HasSuffix(full.String(), c.want) || len(failures) != 0 || (c.want == "" && strings.Contains(full.String(), "PATCHMON:")) {
			t.Errorf("%s: output %q failures %v", label, full.String(), failures)
		}
	}
}

const slackCancelled = "Error: Failed to update app for ADAM ID 803453959\nError Domain=ISErrorDomain Code=10 \"The installation could not be started.\" UserInfo={NSLocalizedDescription=The installation could not be started., NSLocalizedFailureReason=User has cancelled install}"

func TestMasRefusalReasonUserCancelled(t *testing.T) {
	second := "Error Domain=ISErrorDomain Code=10 \"The installation could not be started.\" UserInfo={NSLocalizedDescription=The installation could not be started., NSLocalizedFailureReason=User has cancelled install}"
	for label, out := range map[string]string{
		"adjacent":           "==> Downloading Slack for Desktop (4.53.287)\n" + slackCancelled + "\n",
		"not adjacent":       "Error: Failed to update app for ADAM ID 803453959\nsomething else\n" + second,
		"stdout then stderr": second + "\n\nError: Failed to update app for ADAM ID 803453959\n",
	} {
		if reason, ok := masRefusalReason(out, "803453959", "Slack"); !ok || reason != "the user chose Cancel when the App Store asked to quit Slack" {
			t.Errorf("%s: got %q %v", label, reason, ok)
		}
	}
	for label, out := range map[string]string{
		"other app":      strings.Replace(slackCancelled, "803453959", "803453958", 1),
		"adam id suffix": strings.Replace(slackCancelled, "803453959", "8034539591", 1),
		"other code":     strings.Replace(slackCancelled, "Code=10 ", "Code=11 ", 1),
		"code prefix":    strings.Replace(slackCancelled, "Code=10 ", "Code=100 ", 1),
		"other domain":   strings.Replace(slackCancelled, "ISErrorDomain", "PKInstallErrorDomain", 1),
		"other reason":   strings.Replace(slackCancelled, "User has cancelled install}", "Network is down}", 1),
		"trailing text":  slackCancelled + " extra",
		"second only":    second,
		"first only":     "Error: Failed to update app for ADAM ID 803453959",
		"prefixed first": "x Error: Failed to update app for ADAM ID 803453959\n" + second,
	} {
		if reason, ok := masRefusalReason(out, "803453959", "Slack"); ok {
			t.Errorf("%s matched as %q", label, reason)
		}
	}
}

func TestRunMacOSAppStoreUserCancelIsASkip(t *testing.T) {
	for _, install := range []bool{false, true} {
		pending := &fakePendingInstall{version: "9"}
		stubInstallStep(t, slackCancelled, install, install, pending, nil)
		out, failures := runSlackAppStore(t)
		if len(failures) != 0 || !strings.HasSuffix(out, "PATCHMON: skipped Slack: the user chose Cancel when the App Store asked to quit Slack\n") {
			t.Errorf("install %v: output %q failures %v", install, out, failures)
		}
		if install && (pending.closed != 1 || pending.cancelled != 1 || pending.finished != 0) {
			t.Errorf("pending %+v", pending)
		}
	}
}

func TestRunMacOSAppStoreAsksBeforeTheDownload(t *testing.T) {
	pending := &fakePendingInstall{closeErr: &macos.AppStoreInstallError{Reason: "Slack was open; the user chose Later"}}
	stubInstallStep(t, slackInstallerRefusal, true, true, pending, nil)
	appStoreUnprivileged = func(ctx context.Context, _ macos.ConsoleUser, _, _ string) (*exec.Cmd, error) {
		return exec.CommandContext(ctx, "/bin/sh", "-c", "echo MAS-RAN; exit 1"), nil
	}
	out, failures := runSlackAppStore(t)
	if len(failures) != 0 || !strings.HasSuffix(out, "PATCHMON: skipped Slack: Slack was open; the user chose Later\n") || strings.Contains(out, "MAS-RAN") || strings.Contains(out, "mas update") {
		t.Fatalf("output %q failures %v", out, failures)
	}
	if pending.closed != 1 || pending.cancelled != 1 || pending.finished != 0 {
		t.Errorf("pending %+v", pending)
	}
}

func TestRunMacOSAppStoreReopensAfterEveryOutcome(t *testing.T) {
	for label, c := range map[string]struct {
		output  string
		pending *fakePendingInstall
	}{
		"installed":       {slackInstallerRefusal, &fakePendingInstall{version: "4.53.287"}},
		"install skipped": {slackInstallerRefusal, &fakePendingInstall{err: &macos.AppStoreInstallError{Reason: "App Store package failed verification: x"}}},
		"install failed":  {slackInstallerRefusal, &fakePendingInstall{err: &macos.AppStoreInstallError{Reason: "the new version did not pass its checks", Failed: true}}},
		"apple cancel":    {slackCancelled, &fakePendingInstall{}},
		"other mas error": {"Error: some other failure", &fakePendingInstall{}},
		"later":           {slackInstallerRefusal, &fakePendingInstall{closeErr: &macos.AppStoreInstallError{Reason: "Slack was open; the user chose Later"}}},
	} {
		stubInstallStep(t, c.output, true, true, c.pending, nil)
		runSlackAppStore(t)
		if c.pending.reopened != 1 {
			t.Errorf("%s: Reopen called %d times", label, c.pending.reopened)
		}
	}
	stubInstallStep(t, slackInstallerRefusal, true, true, nil, &macos.AppStoreInstallError{Reason: "the app is not installed in /Applications"})
	out, failures := runSlackAppStore(t)
	if len(failures) != 0 || !strings.HasSuffix(out, "PATCHMON: skipped Slack: the agent did not install the App Store package: the app is not installed in /Applications\n") || strings.Contains(out, "Opened") {
		t.Errorf("start failed: output %q failures %v", out, failures)
	}

	pending := &fakePendingInstall{}
	stubInstallStep(t, slackInstallerRefusal, true, true, pending, nil)
	appStoreUnprivileged = func(ctx context.Context, _ macos.ConsoleUser, _, _ string) (*exec.Cmd, error) {
		return exec.CommandContext(ctx, "/bin/sleep", "5"), nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	out, failures = runSlackAppStoreCtx(ctx, t)
	if pending.reopened != 1 || pending.cancelled != 1 || len(failures) != 0 || !strings.HasSuffix(out, "PATCHMON: skipped Slack: "+macPatchTimeLimit+"\n") {
		t.Errorf("time limit: pending %+v output %q failures %v", pending, out, failures)
	}
}

func TestRunMacOSPlanConfirmsASoftwareUpdateFromInstallHistory(t *testing.T) {
	dir := t.TempDir()
	bin := dir + "/softwareupdate"
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	savedBin, savedEuid, savedHistory := softwareUpdateBin, geteuid, readInstallHistory
	t.Cleanup(func() { softwareUpdateBin, geteuid, readInstallHistory = savedBin, savedEuid, savedHistory })
	softwareUpdateBin, geteuid = bin, func() int { return 0 }
	installedAt := time.Now()
	readInstallHistory = func() ([]macos.InstallRecord, error) {
		return []macos.InstallRecord{{Date: installedAt, DisplayName: "Command Line Tools for Xcode 27.0", Version: "27.0", ProcessName: "softwareupdated"}}, nil
	}
	plan := macpackages.MacOSPatchPlan{SoftwareUpdates: []macpackages.MacOSPatchAction{
		{Name: "Command Line Tools for Xcode 27.0-27.0", ReportName: "Command Line Tools for Xcode 27.0-27.0", Version: "27.0", Kind: macpackages.MacOSCategoryUpdate, Title: "Command Line Tools for Xcode 27.0"},
		{Name: "Safari27.0TahoeAuto-27.0", ReportName: "Safari27.0TahoeAuto-27.0", Version: "27.0", Kind: macpackages.MacOSCategoryUpdate, Title: "Safari"},
	}}
	var full strings.Builder
	var confirmed []models.PatchRunItem
	if err := testRunner(&full).RunPlan(context.Background(), nil, plan, false, func(it models.PatchRunItem) { confirmed = append(confirmed, it) }); err != nil {
		t.Fatal(err)
	}
	if len(confirmed) != 1 || confirmed[0].Kind != "softwareupdate" || confirmed[0].ID != "Command Line Tools for Xcode 27.0-27.0" || confirmed[0].Version != "27.0" || confirmed[0].Status != "confirmed" {
		t.Errorf("confirmed %+v", confirmed)
	}
	if !strings.Contains(full.String(), "PATCHMON: confirmed Command Line Tools for Xcode 27.0-27.0 27.0") || strings.Contains(full.String(), "PATCHMON: confirmed Safari") {
		t.Errorf("output:\n%s", full.String())
	}
}

func TestAppStoreUpdatesNeedATrustedPolicy(t *testing.T) {
	stubAppStore(t,
		func(context.Context) (macos.ConsoleUser, error) { return macos.ConsoleUser{Name: "alice"}, nil },
		func(context.Context, macos.ConsoleUser, string) (*exec.Cmd, error) {
			t.Fatal("mas was started with root although the policy that decides about it is not trusted")
			return nil, nil
		})
	appStorePolicy = privileged.ReportOnlyPolicy
	out, failures := runSlackAppStore(t)
	if len(failures) != 0 || !strings.Contains(out, "PATCHMON: skipped Slack: "+appStorePolicyUntrusted) {
		t.Fatalf("output %q failures %v", out, failures)
	}
}
