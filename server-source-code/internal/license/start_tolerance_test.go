package license

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
)

func TestOnlyTheStartOfALicenceIsTolerant(t *testing.T) {
	registerEE(t)
	kr, priv := testKey(t)
	end := base.Add(30 * 24 * time.Hour)
	graceEnd := end.Add(14 * 24 * time.Hour)
	tok := sign(t, priv, payload([]string{"core", "macos"}, 30))
	short := payload([]string{"core", "macos"}, 30)
	short.Expires = base.Add(2 * time.Minute)
	shortTok := sign(t, priv, short)
	tooLong := sign(t, priv, payload([]string{"core", "macos"}, 371))
	parts := strings.Split(tok, ".")
	forged := strings.Join([]string{parts[0], parts[1], parts[2], strings.Split(shortTok, ".")[3]}, ".")

	for _, c := range []struct {
		name    string
		in      verifyInput
		state   State
		reason  string
		modules []string
	}{
		{"starts in 2 seconds", verifyInput{now: base.Add(-2 * time.Second)}, StateActive, "", []string{"core", "macos"}},
		{"starts in 4 minutes", verifyInput{now: base.Add(-4 * time.Minute)}, StateActive, "", []string{"core", "macos"}},
		{"starts in 5 minutes", verifyInput{now: base.Add(-5 * time.Minute)}, StateActive, "", []string{"core", "macos"}},
		{"starts in 5 minutes and a second", verifyInput{now: base.Add(-5*time.Minute - time.Second)}, StateInvalid, "not_yet_valid", nil},
		{"starts in 6 minutes", verifyInput{now: base.Add(-6 * time.Minute)}, StateInvalid, "not_yet_valid", nil},
		{"starts soon and lasts 2 minutes", verifyInput{token: shortTok, now: base.Add(-time.Minute)}, StateActive, "", []string{"core", "macos"}},

		{"starts soon, another install", verifyInput{now: base.Add(-time.Minute), installID: "00000000-0000-4000-8000-000000000000"}, StateInvalid, "wrong_install", nil},
		{"starts soon, forged", verifyInput{token: forged, now: base.Add(-time.Minute)}, StateInvalid, "bad_signature", nil},
		{"starts soon, too long for its key", verifyInput{token: tooLong, now: base.Add(-time.Minute)}, StateInvalid, "class_violation", nil},
		{"starts soon, unknown key", verifyInput{keyring: licfmt.Keyring{}, now: base.Add(-time.Minute)}, StateInvalid, "unknown_kid", nil},

		{"starts soon, clock 47 hours back", verifyInput{now: base.Add(-time.Minute), clockHighWater: base.Add(47 * time.Hour)}, StateActive, "", []string{"core", "macos"}},
		{"starts soon, clock 49 hours back", verifyInput{now: base.Add(-time.Minute), clockHighWater: base.Add(49 * time.Hour)}, StateReadOnly, ReasonClockRollback, []string{"macos"}},
		{"last document 4 minutes ahead, starts in 6", verifyInput{now: base.Add(-6 * time.Minute), highWater: base.Add(-2 * time.Minute)}, StateInvalid, "not_yet_valid", nil},
		{"last document 9 minutes ahead, starts in 10", verifyInput{now: base.Add(-10 * time.Minute), highWater: base.Add(-time.Minute)}, StateInvalid, "not_yet_valid", nil},

		{"at the end", verifyInput{now: end}, StateActive, "", []string{"core", "macos"}},
		{"4 minutes before the end", verifyInput{now: end.Add(-4 * time.Minute)}, StateActive, "", []string{"core", "macos"}},
		{"a second after the end", verifyInput{now: end.Add(time.Second)}, StateGrace, "", []string{"core", "macos"}},
		{"4 minutes before the end of the grace period", verifyInput{now: graceEnd.Add(-4 * time.Minute)}, StateGrace, "", []string{"core", "macos"}},
		{"a second after the grace period", verifyInput{now: graceEnd.Add(time.Second)}, StateReadOnly, "", []string{"macos"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := c.in
			if in.token == "" {
				in.token = tok
			}
			if in.keyring == nil {
				in.keyring = kr
			}
			if in.installID == "" {
				in.installID = testInstall
			}
			v := evaluate(in)
			if v.State != c.state || v.Reason != c.reason || !slices.Equal(v.Modules, c.modules) {
				t.Fatalf("state %s, reason %q, modules %v, want %s, %q, %v", v.State, v.Reason, v.Modules, c.state, c.reason, c.modules)
			}
			if v.Payload != nil && !v.GraceEnds.Equal(v.Payload.Expires.Add(14*24*time.Hour)) {
				t.Fatalf("grace ends %s", v.GraceEnds)
			}
		})
	}
}

type clockFixture struct {
	*refusalFixture
	real  time.Time
	slow  time.Duration
	codes int
	priv  ed25519.PrivateKey
}

func newClockFixture(t *testing.T, cloud bool) *clockFixture {
	t.Helper()
	svc, f, ctx, st, _ := provisionFixture(t)
	x := &clockFixture{refusalFixture: &refusalFixture{t: t, svc: svc, f: f, st: st, ctx: ctx}}
	if !cloud {
		svc.cfg.AdminMode, svc.cfg.MultiContext = false, false
		x.ctx = hostctx.WithDB(t.Context(), hostctx.DBFromContext(ctx))
	}
	svc.now = func() time.Time { return x.real.Add(-x.slow) }
	x.at(time.Now().UTC().Truncate(time.Second), 0)
	return x
}

func (x *clockFixture) at(real time.Time, slow time.Duration) {
	x.real, x.slow = real, slow
	x.f.issueAt.Store(real)
	x.svc.EvictHost("")
	x.svc.EvictHost(hostctx.TenantHostKey(x.ctx))
}

func (x *clockFixture) must(err error) {
	x.t.Helper()
	if err != nil {
		x.t.Fatal(err)
	}
}

func (x *clockFixture) inUse(until time.Time) {
	x.t.Helper()
	for range 3 {
		x.svc.Sweep(x.ctx, hostctx.TenantHostKey(x.ctx))
	}
	s, err := x.svc.Status(x.ctx)
	x.must(err)
	if s.State != StateActive || s.Reason != nil || len(s.Flags) != 0 || s.Online["last_error"] != nil || !s.Licence.Expires.Equal(until) {
		x.t.Fatalf("state %s, reason %v, flags %v, last_error %v, licence %+v, want one that expires %s", s.State, s.Reason, s.Flags, s.Online["last_error"], s.Licence, until)
	}
	if b := x.svc.View(x.ctx, true).Banner; b != nil || x.svc.Has(x.ctx, "macos") != ModuleActive {
		x.t.Fatalf("banner %v, macos %s", b, x.svc.Has(x.ctx, "macos"))
	}
}

func (x *clockFixture) refused(err error, text string) {
	x.t.Helper()
	var fe *FlowError
	if !errors.As(err, &fe) || fe.Code != "activation_document_rejected" || fe.Message != text {
		x.t.Fatalf("got %v, want %q", err, text)
	}
}

func (x *clockFixture) claim() error {
	return x.svc.RedeemClaim(x.ctx, "", fmt.Sprintf("%043d", x.codes), true)
}

func (x *clockFixture) trial() error {
	expires := x.real.Add(time.Hour)
	x.must(x.st.SetPendingTrial(x.ctx, "tr_1", &expires, "admin@example.invalid"))
	return x.svc.VerifyTrial(x.ctx, "", "123456")
}

const (
	clockThenRetry  = "This server's clock is wrong: it is more than 5 minutes slow. Correct the clock, then try again."
	clockThenPortal = "This server's clock is wrong: it is more than 5 minutes slow. Correct the clock, then go back to the PatchMon portal and choose Connect my server again."
	cannotVerify    = "The licence service returned a document this server cannot verify"
)

const month = 30 * 24 * time.Hour

var installs = map[string]struct {
	cloud bool
	spent string
	run   func(x *clockFixture) error
}{
	"licence key": {false, "", func(x *clockFixture) error { return x.svc.Activate(x.ctx, "", testKeyText) }},
	"claim code":  {false, "claim_used", (*clockFixture).claim},
	"trial":       {false, "trial_unavailable", (*clockFixture).trial},
	"provisioned": {true, "", func(x *clockFixture) error { return x.svc.Provision(x.ctx, testKeyText, "") }},
}

func TestActivationOnASlowClock(t *testing.T) {
	for name, install := range installs {
		for _, slow := range []time.Duration{2 * time.Second, 4 * time.Minute} {
			t.Run(name+" "+slow.String(), func(t *testing.T) {
				x := newClockFixture(t, install.cloud)
				x.at(x.real, slow)
				x.must(install.run(x))
				x.inUse(x.real.Add(month))
			})
		}
		t.Run(name+" 10m", func(t *testing.T) {
			x := newClockFixture(t, install.cloud)
			x.at(x.real, 10*time.Minute)
			text := clockThenRetry
			if install.spent != "" {
				text = clockThenPortal
			}
			x.refused(install.run(x), text)
			if st := x.state(); st.Token != "" || st.Source != SourceNone {
				t.Fatalf("stored %+v", st)
			}
			x.at(x.real, 0)
			if err := install.run(x); flowCode(err) != install.spent {
				t.Fatalf("the same code or key again: %v, want %q", err, install.spent)
			}
			if install.spent != "" {
				x.codes++
				x.must(x.claim())
			}
			x.inUse(x.real.Add(month))
		})
	}
}

func TestADocumentRefusedForAnotherReasonDoesNotBlameTheClock(t *testing.T) {
	for _, reason := range []string{"wrong_install", "bad_signature", "offline"} {
		for name, install := range installs {
			t.Run(reason+" "+name, func(t *testing.T) {
				x := newClockFixture(t, install.cloud)
				x.f.spoil.Store(reason)
				x.refused(install.run(x), cannotVerify)
			})
		}
		bothEditions(t, func(t *testing.T, cloud bool) {
			for name, reactivate := range map[string]bool{"refresh": false, "reactivation": true} {
				t.Run(reason+" "+name, func(t *testing.T) {
					x := newRenewalFixture(t, cloud)
					x.f.refreshUnknown.Store(reactivate)
					x.f.spoil.Store(reason)
					x.refused(x.svc.refresh(x.ctx, x.state()), cannotVerify)
					if got := lastError(x.state()); got != "refresh_document_rejected" {
						t.Fatalf("last_error %q", got)
					}
				})
			}
		})
	}
}

func newRenewalFixture(t *testing.T, cloud bool) *clockFixture {
	t.Helper()
	x := newClockFixture(t, cloud)
	now := x.real
	x.at(now.Add(-10*24*time.Hour), 0)
	install := installs["licence key"]
	if cloud {
		install = installs["provisioned"]
	}
	x.must(install.run(x))
	x.at(now, 0)
	return x
}

func TestRenewalOnASlowClock(t *testing.T) {
	bothEditions(t, func(t *testing.T, cloud bool) {
		for _, slow := range []time.Duration{2 * time.Second, 4 * time.Minute} {
			t.Run(slow.String(), func(t *testing.T) {
				x := newRenewalFixture(t, cloud)
				start := x.real
				for day := range 3 {
					x.at(start.Add(time.Duration(day)*24*time.Hour), slow)
					x.refresh("")
					x.inUse(x.real.Add(month))
				}
			})
		}
		t.Run("10m", func(t *testing.T) {
			x := newRenewalFixture(t, cloud)
			start, held := x.real, x.state()

			x.at(start, 10*time.Minute)
			x.refused(x.svc.refresh(x.ctx, held), clockThenRetry)
			after := x.state()
			if after.Token != held.Token || !after.HighWaterAt.Equal(*held.HighWaterAt) || lastError(after) != "clock_slow" || after.RefreshFailures != 1 {
				t.Fatalf("held %+v, after %+v", held, after)
			}
			if x.svc.Has(x.ctx, "macos") != ModuleActive {
				t.Fatal("the licence held before stopped working")
			}

			x.at(start, 0)
			x.refresh("")
			x.inUse(start.Add(month))
		})
	})
}

func TestReactivationOnASlowClockBacksOff(t *testing.T) {
	bothEditions(t, func(t *testing.T, cloud bool) {
		x := newRenewalFixture(t, cloud)
		audit := withAudit(t, x.svc)
		x.f.refreshUnknown.Store(true)
		start, held, before := x.real, x.state(), x.f.activations.Load()
		for i, tries := range []int32{1, 1, 2, 2, 2, 3} {
			x.at(start.Add(time.Duration(i)*4*time.Minute), 10*time.Minute)
			x.svc.RefreshIfDue(x.ctx)
			st := x.state()
			if got := x.f.activations.Load() - before; got != tries || int32(st.RefreshFailures) != tries {
				t.Fatalf("after %d minutes: %d activations, %d failures, want %d", i*4, got, st.RefreshFailures, tries)
			}
			if lastError(st) != "clock_slow" || st.RefreshBlockedReason != "" || st.Token != held.Token || !st.NextRefreshAt.After(x.svc.now()) {
				t.Fatalf("after %d minutes: %+v", i*4, st)
			}
		}
		if ev := audit.find("license.refresh_failing"); ev == nil || ev.Metadata["error"] != "clock_slow" {
			t.Fatalf("audit %+v", ev)
		}
		if x.svc.Has(x.ctx, "macos") != ModuleActive {
			t.Fatal("the licence held before stopped working")
		}
		x.at(start.Add(time.Hour), 0)
		x.svc.RefreshIfDue(x.ctx)
		x.inUse(x.real.Add(month))
	})
}

type signer func(*licfmt.Payload) string

func (x *clockFixture) trustNewKey() signer {
	x.t.Helper()
	kr, priv := testKey(x.t)
	x.svc.keyring, x.priv = kr, priv
	return func(p *licfmt.Payload) string { return sign(x.t, priv, p) }
}

func (x *clockFixture) offline(key signer, issued, start time.Time) string {
	x.t.Helper()
	id, err := x.st.InstallIdentity(x.ctx)
	x.must(err)
	p := payload([]string{"core", "macos"}, 30)
	p.InstallID, p.Issued, p.NotBefore, p.Expires, p.TermEnd = id.InstallID, issued, start, start.Add(month), start.Add(month)
	return key(p)
}

func TestOfflineFileThatStartsSoon(t *testing.T) {
	x := newClockFixture(t, false)
	key := x.trustNewKey()
	issued := x.real.Add(-10 * 24 * time.Hour)
	if err := x.svc.Upload(x.ctx, "", x.offline(key, issued, x.real.Add(6*time.Minute))); flowCode(err) != string(licfmt.CodeNotYetValid) {
		t.Fatalf("a file that starts in 6 minutes: %v", err)
	}
	if st := x.state(); st.Token != "" {
		t.Fatalf("stored %+v", st)
	}
	start := x.real.Add(4 * time.Minute)
	x.must(x.svc.Upload(x.ctx, "", x.offline(key, issued, start)))
	x.inUse(start.Add(month))
}

func TestLicenceFileFromTheEnvironmentThatStartsSoon(t *testing.T) {
	x := newClockFixture(t, false)
	key := x.trustNewKey()
	start := x.real.Add(6 * time.Minute)
	x.svc.cfg.File = filepath.Join(t.TempDir(), "licence.pmlic")
	x.must(os.WriteFile(x.svc.cfg.File, []byte(x.offline(key, x.real.Add(-10*24*time.Hour), start)), 0o600))
	x.svc.LoadEnvFile(x.ctx)
	if st := x.state(); st.Token != "" {
		t.Fatalf("a file that starts in 6 minutes was stored: %+v", st)
	}
	x.at(x.real.Add(2*time.Minute), 0)
	x.inUse(start.Add(month))
	if st := x.state(); st.Source != SourceEnvFile {
		t.Fatalf("source %s", st.Source)
	}
}

func TestAnEarlyLicenceDoesNotOpenTheNextOneEarlier(t *testing.T) {
	x := newClockFixture(t, false)
	key := x.trustNewKey()
	x.at(x.real, 4*time.Minute)
	x.must(x.svc.Upload(x.ctx, "", x.offline(key, x.real, x.real)))
	st := x.state()
	if !st.HighWaterAt.Equal(x.real) || st.ClockHighWaterAt != nil {
		t.Fatalf("marks %v and %v, want the issue time and none", st.HighWaterAt, st.ClockHighWaterAt)
	}
	if err := x.svc.Upload(x.ctx, "", x.offline(key, x.real, x.real.Add(2*time.Minute))); flowCode(err) != string(licfmt.CodeNotYetValid) {
		t.Fatalf("the next licence, 6 minutes ahead of this clock: %v", err)
	}
	x.inUse(x.real.Add(month))
	if st := x.state(); !st.ClockHighWaterAt.Equal(x.real.Add(-4 * time.Minute)) {
		t.Fatalf("clock mark %s, want this server's own time", st.ClockHighWaterAt)
	}
}

func TestAnExpiredLicenceStaysExpiredOnASlowClock(t *testing.T) {
	x := newClockFixture(t, false)
	key := x.trustNewKey()
	start := x.real.Add(-month - 14*24*time.Hour)
	tok := x.offline(key, start, start)
	x.at(x.real.Add(time.Second), 0)
	if err := x.svc.Upload(x.ctx, "", tok); flowCode(err) != string(licfmt.CodeExpired) {
		t.Fatalf("a second after the grace period: %v", err)
	}
	x.must(x.st.AdvanceClockHighWater(x.ctx, x.real))
	x.at(x.real, x.real.Sub(start)+4*time.Minute)
	if err := x.svc.Upload(x.ctx, "", tok); flowCode(err) != ReasonClockRollback {
		t.Fatalf("clock set back to 4 minutes before its start: %v", err)
	}
}
