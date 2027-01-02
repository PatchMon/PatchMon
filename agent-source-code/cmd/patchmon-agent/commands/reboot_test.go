package commands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"testing"
	"time"

	"patchmon-agent/internal/privileged"

	"github.com/sirupsen/logrus"
)

type fakeRebootRunner struct {
	req *privileged.Request
	err error
	// reports holds the statuses already sent when Run was called.
	reports []string
	seen    *[]string
}

func (f *fakeRebootRunner) Run(_ context.Context, req *privileged.Request, _, _ io.Writer) (json.RawMessage, error) {
	f.req = req
	f.reports = append([]string(nil), *f.seen...)
	return nil, f.err
}

func rebootHarness(t *testing.T, runErr error) (*fakeRebootRunner, *[]string, rebootReporter) {
	t.Helper()
	if logger == nil {
		logger = logrus.New()
		logger.SetOutput(io.Discard)
	}
	settle := rebootSettle
	rebootSettle = 0
	t.Cleanup(func() { rebootSettle = settle })
	var sent []string
	runner := &fakeRebootRunner{err: runErr, seen: &sent}
	report := func(status, _ string, _ *time.Time) error {
		sent = append(sent, status)
		return nil
	}
	return runner, &sent, report
}

func TestRunRebootHostRefusedByPolicy(t *testing.T) {
	for _, yaml := range []string{"mode: report-only\n", "allow_reboot: false\n", "mode: security-only\n"} {
		pol, _ := privileged.ParsePolicy([]byte(yaml))
		runner, sent, report := rebootHarness(t, nil)
		if err := runRebootHost(context.Background(), 30, pol, runner, report); err == nil {
			t.Fatalf("%q: reboot was not refused", yaml)
		}
		if runner.req != nil {
			t.Fatalf("%q: the reboot ran despite the policy", yaml)
		}
		if len(*sent) != 1 || (*sent)[0] != rebootRefused {
			t.Fatalf("%q: reported %v, want refused", yaml, *sent)
		}
	}
}

func TestRunRebootHostReportsBeforeRebooting(t *testing.T) {
	runner, sent, report := rebootHarness(t, nil)
	if err := runRebootHost(context.Background(), 0, privileged.DefaultPolicy(), runner, report); err != nil {
		t.Fatal(err)
	}
	if runner.req == nil || runner.req.Op != privileged.OpSystemReboot || runner.req.DelaySeconds != minRebootDelaySeconds {
		t.Fatalf("request %+v, want system.reboot with the minimum delay", runner.req)
	}
	if len(runner.reports) != 1 || runner.reports[0] != "rebooting" {
		t.Fatalf("statuses sent before the reboot: %v", runner.reports)
	}
	if len(*sent) != 1 {
		t.Fatalf("statuses %v", *sent)
	}
}

func TestRunRebootHostHelperOutcome(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{&privileged.RemoteError{Code: privileged.ExitPolicy, Msg: "host policy sets allow_reboot: false"}, rebootRefused},
		{errors.New("systemctl failed"), rebootFailed},
	}
	for _, tc := range cases {
		runner, sent, report := rebootHarness(t, tc.err)
		if err := runRebootHost(context.Background(), 7200, privileged.DefaultPolicy(), runner, report); err == nil {
			t.Fatal("a failed reboot must return its error")
		}
		if runner.req.DelaySeconds != privileged.MaxRebootDelaySeconds {
			t.Fatalf("delay %d was not capped", runner.req.DelaySeconds)
		}
		if len(*sent) != 2 || (*sent)[0] != "rebooting" || (*sent)[1] != tc.want {
			t.Fatalf("%v: statuses %v, want rebooting then %s", tc.err, *sent, tc.want)
		}
	}
}

func TestRunRebootHostCancelAndDisconnect(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	runner, sent, report := rebootHarness(t, errors.Join(context.Canceled, &privileged.RemoteError{Code: privileged.ExitCancelled, Msg: "reboot cancelled before it started"}))
	_ = runRebootHost(ctx, 30, privileged.DefaultPolicy(), runner, report)
	if len(*sent) != 2 || (*sent)[1] != rebootCancelled {
		t.Fatalf("cancelled reboot reported %v", *sent)
	}

	runner, sent, report = rebootHarness(t, context.Canceled)
	_ = runRebootHost(ctx, 30, privileged.DefaultPolicy(), runner, report)
	if len(*sent) != 1 {
		t.Fatalf("a cancel that lost the helper connection may have rebooted, so it must not report cancelled: %v", *sent)
	}

	runner, sent, report = rebootHarness(t, fmt.Errorf("%w before system.reboot finished: EOF", privileged.ErrHelperDisconnected))
	_ = runRebootHost(context.Background(), 30, privileged.DefaultPolicy(), runner, report)
	if len(*sent) != 1 || (*sent)[0] != "rebooting" {
		t.Fatalf("a lost helper connection after rebooting must not report failed: %v", *sent)
	}

	runner, sent, report = rebootHarness(t, fmt.Errorf("%w: allow_reboot: false", privileged.ErrRefusedByPolicy))
	_ = runRebootHost(context.Background(), 30, privileged.DefaultPolicy(), runner, report)
	if len(*sent) != 2 || (*sent)[1] != rebootRefused {
		t.Fatalf("a policy change during the delay must report refused: %v", *sent)
	}
}

func TestRunRebootHostWindowsCountdown(t *testing.T) {
	prevCountdown, prevSleep, prevAbort, prevLoad := countdownInAgent, rebootSleep, abortReboot, loadHostPolicy
	t.Cleanup(func() {
		countdownInAgent, rebootSleep, abortReboot, loadHostPolicy = prevCountdown, prevSleep, prevAbort, prevLoad
	})
	loadHostPolicy = func() (privileged.Policy, []string) { return privileged.DefaultPolicy(), nil }
	countdownInAgent = true
	held := false
	rebootSleep = func(ctx context.Context, _ time.Duration) error {
		patchUpdateMu.Lock()
		held = rebootsActive > 0
		patchUpdateMu.Unlock()
		return ctx.Err()
	}
	aborted := false
	abortReboot = func() error { aborted = true; return nil }

	runner, sent, report := rebootHarness(t, nil)
	if err := runRebootHost(context.Background(), 30, privileged.DefaultPolicy(), runner, report); err != nil || aborted {
		t.Fatalf("countdown finished: err=%v aborted=%v", err, aborted)
	}
	if !held || len(*sent) != 1 {
		t.Fatalf("the patch guard must be held during the countdown: held=%v statuses %v", held, *sent)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	runner, sent, report = rebootHarness(t, nil)
	_ = runRebootHost(ctx, 30, privileged.DefaultPolicy(), runner, report)
	if !aborted || len(*sent) != 2 || (*sent)[1] != rebootCancelled {
		t.Fatalf("cancel during the countdown: aborted=%v statuses %v", aborted, *sent)
	}

	aborted = false
	loadHostPolicy = func() (privileged.Policy, []string) {
		p, _ := privileged.ParsePolicy([]byte("allow_reboot: false\n"))
		return p, nil
	}
	runner, sent, report = rebootHarness(t, nil)
	_ = runRebootHost(context.Background(), 30, privileged.DefaultPolicy(), runner, report)
	if !aborted || len(*sent) != 2 || (*sent)[1] != rebootRefused {
		t.Fatalf("policy changed during the countdown: aborted=%v statuses %v", aborted, *sent)
	}
}

func TestLoadWindowsPolicy(t *testing.T) {
	missing := func() ([]byte, error) { return nil, fs.ErrNotExist }
	present := func() ([]byte, error) { return []byte("allow_reboot: false\n"), nil }
	untrustedFile := func() ([]byte, error) { return nil, errors.New("it is not private to SYSTEM and Administrators") }
	labelled := func() (bool, error) { return true, nil }
	unlabelled := func() (bool, error) { return false, nil }

	if p, w := loadWindowsPolicy(missing, unlabelled); p != privileged.DefaultPolicy() || len(w) != 0 {
		t.Fatalf("missing file: %+v %v", p, w)
	}
	if p, _ := loadWindowsPolicy(present, labelled); p.AllowReboot || p.Mode != privileged.ModeFull {
		t.Fatalf("trusted file: %+v", p)
	}
	for name, tc := range map[string][2]any{
		"untrusted file":       {untrustedFile, labelled},
		"unlabelled directory": {present, unlabelled},
	} {
		p, w := loadWindowsPolicy(tc[0].(func() ([]byte, error)), tc[1].(func() (bool, error)))
		if p.Mode != privileged.ModeReportOnly || !p.Forced || len(w) != 1 {
			t.Fatalf("%s: %+v %v", name, p, w)
		}
	}
}

func TestRebootCancelRightAfterRegistration(t *testing.T) {
	id := "00000000-0000-4000-8000-000000000001"
	ctx, ok := registerReboot(id)
	if !ok {
		t.Fatal("first registration refused")
	}
	t.Cleanup(func() { pendingReboots.Delete(id) })
	if _, again := registerReboot(id); again {
		t.Fatal("a second reboot_host for the same ID must not start another reboot")
	}
	handleRebootCancel(id)
	if ctx.Err() == nil {
		t.Fatal("a reboot_cancel that arrives before the goroutine runs must still cancel the reboot")
	}
}
