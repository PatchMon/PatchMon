package license

import (
	"crypto/ed25519"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
)

const day = 24 * time.Hour

func (x *clockFixture) clockMark() time.Time {
	x.t.Helper()
	st := x.state()
	if st.ClockHighWaterAt == nil {
		x.t.Fatal("no clock mark")
	}
	return *st.ClockHighWaterAt
}

func (x *clockFixture) sweepAhead(by time.Duration, times int) {
	x.t.Helper()
	now := x.real
	for range times {
		x.at(now, -by)
		x.svc.Sweep(x.ctx, "")
	}
	x.at(now, 0)
}

func TestANewLicenceFileCorrectsAClockMarkInTheFuture(t *testing.T) {
	for _, c := range []struct {
		name  string
		first bool
	}{{"new install", false}, {"install with a licence", true}} {
		t.Run(c.name, func(t *testing.T) {
			x := newClockFixture(t, false)
			key := x.trustNewKey()
			_, err := x.svc.Status(x.ctx)
			x.must(err)
			old := x.offline(key, x.real.Add(-day), x.real.Add(-day))
			if c.first {
				x.must(x.svc.Upload(x.ctx, "", old))
			} else {
				x.must(x.st.AdvanceDocumentHighWater(x.ctx, x.real.Add(-day)))
			}
			x.sweepAhead(20*day, 300)
			if !x.clockMark().After(x.real.Add(19 * day)) {
				t.Fatalf("clock mark %s is not in the future", x.clockMark())
			}
			if err := x.svc.Upload(x.ctx, "", old); flowCode(err) != ReasonClockRollback {
				t.Fatalf("a file this server has seen: %v", err)
			}
			x.must(x.svc.Upload(x.ctx, "", x.offline(key, x.real, x.real)))
			if got := x.clockMark(); !got.Equal(x.real) {
				t.Fatalf("clock mark %s, want %s", got, x.real)
			}
			x.inUse(x.real.Add(month))
		})
	}
}

func TestARenewalCorrectsAClockMarkInTheFuture(t *testing.T) {
	x := newClockFixture(t, false)
	x.must(x.svc.Activate(x.ctx, "", testKeyText))
	x.at(x.real.Add(day), 0)
	x.sweepAhead(20*day, 300)
	if v := x.svc.verified(x.ctx, ""); v.Reason != ReasonClockRollback {
		t.Fatalf("state %s, reason %q before the renewal", v.State, v.Reason)
	}
	x.must(x.svc.Refresh(x.ctx))
	if got := x.clockMark(); !got.Equal(x.real) {
		t.Fatalf("clock mark %s, want %s", got, x.real)
	}
	if v := x.svc.verified(x.ctx, ""); v.State != StateActive {
		t.Fatalf("state %s, reason %q after the renewal", v.State, v.Reason)
	}
}

func (x *clockFixture) trustKey(kid string, class licfmt.Class) signer {
	x.t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	x.must(err)
	kr, err := licfmt.NewKeyring(licfmt.Key{Kid: kid, Class: class, PublicKey: pub})
	x.must(err)
	x.svc.keyring = kr
	return func(p *licfmt.Payload) string {
		tok, err := licfmt.Sign(kid, p, priv)
		x.must(err)
		return tok
	}
}

func TestOnlyOfflineLicencesCanBeUploaded(t *testing.T) {
	for _, c := range []struct {
		name  string
		class licfmt.Class
		mode  string
		code  string
	}{
		{"offline key, offline licence", licfmt.ClassOffline, licfmt.ModeOffline, ""},
		{"offline key, online licence", licfmt.ClassOffline, licfmt.ModeOnline, reasonWrongMode},
		{"online key, online licence", licfmt.ClassOnline, licfmt.ModeOnline, reasonWrongMode},
		{"online key, offline licence", licfmt.ClassOnline, licfmt.ModeOffline, reasonWrongMode},
	} {
		t.Run(c.name, func(t *testing.T) {
			x := newClockFixture(t, false)
			key := x.trustKey("k-2026a", c.class)
			tok := x.offline(func(p *licfmt.Payload) string { p.Mode = c.mode; return key(p) }, x.real, x.real)
			if err := x.svc.Upload(x.ctx, "", tok); flowCode(err) != c.code || (c.code == "" && err != nil) {
				t.Fatalf("upload: %v, want code %q", err, c.code)
			}
			v, err := x.svc.verifyNewMode(x.ctx, tok, licfmt.ModeOnline)
			x.must(err)
			if want := c.class == licfmt.ClassOnline && c.mode == licfmt.ModeOnline; v.Usable() != want {
				t.Fatalf("usable from the licence service: %v, want %v", v.Usable(), want)
			}
		})
	}
}

func TestOnlyABuildWithOfflineKeysOffersOfflineFiles(t *testing.T) {
	for class, offers := range map[licfmt.Class]bool{licfmt.ClassOnline: false, licfmt.ClassOffline: true} {
		x := newClockFixture(t, false)
		key := x.trustKey("k-2026a", class)
		err := x.svc.Upload(x.ctx, "", x.offline(func(p *licfmt.Payload) string { p.Mode = licfmt.ModeOnline; return key(p) }, x.real, x.real))
		if flowCode(err) != reasonWrongMode || strings.Contains(err.Error(), "ask us for an offline licence file") != offers {
			t.Errorf("%s key: %v", class, err)
		}
	}
}

func TestNoLicenceFilesOnAServerWithSeveralContexts(t *testing.T) {
	x := newClockFixture(t, true)
	x.svc.cfg.AdminMode = false
	key := x.trustNewKey()
	if err := x.svc.Upload(x.ctx, "", x.offline(key, x.real, x.real)); flowCode(err) != "license_upload_unavailable" {
		t.Fatalf("upload in a named context: %v", err)
	} else if strings.Contains(err.Error(), "licence key") {
		t.Fatalf("a named context is sent to a licence key: %v", err)
	}
	if _, err := x.svc.BuildRequestFile(x.ctx, "a.example"); flowCode(err) != "license_upload_unavailable" {
		t.Fatalf("request file in a named context: %v", err)
	}
	st, err := x.svc.Status(x.ctx)
	x.must(err)
	if st.Actions["upload"] != false || st.Actions["request_file"] != false || st.Actions["activate"] != true {
		t.Fatalf("actions %v", st.Actions)
	}
}

func TestAnUnusableEnvironmentFileKeepsAWorkingLicence(t *testing.T) {
	x := newClockFixture(t, false)
	key := x.trustNewKey()
	x.svc.cfg.File = filepath.Join(t.TempDir(), "licence.pmlic")
	write := func(tok string, mtime time.Time) {
		x.must(os.WriteFile(x.svc.cfg.File, []byte(tok), 0o600))
		x.must(os.Chtimes(x.svc.cfg.File, mtime, mtime))
		x.svc.LoadEnvFile(x.ctx)
	}
	write(x.offline(key, x.real, x.real), x.real)
	x.inUse(x.real.Add(month))
	online := x.offline(func(p *licfmt.Payload) string {
		p.LicenceID = otherLicenceID
		return signOnline(t, x.priv, p)
	}, x.real, x.real)
	write(online, x.real.Add(30*time.Second))
	if v := x.svc.verified(x.ctx, ""); v.Payload.LicenceID == otherLicenceID {
		t.Fatal("an online licence was loaded from the file")
	}
	expired := x.real.Add(-month - 20*day)
	write(x.offline(key, expired, expired), x.real.Add(time.Minute))
	x.inUse(x.real.Add(month))
}

func TestBackgroundRenewalsRecoverFromAClockThatWasAhead(t *testing.T) {
	x := newClockFixture(t, false)
	x.must(x.svc.Activate(x.ctx, "", testKeyText))
	now := x.real.Add(3 * day)
	x.at(now, -60*day)
	if !x.svc.Sweep(x.ctx, "") {
		t.Fatal("no renewal is due 60 days later")
	}
	x.svc.RefreshIfDue(x.ctx)
	if next := x.state().NextRefreshAt; next == nil || !next.After(now.Add(59*day)) {
		t.Fatalf("next renewal %v, want one in the false future", next)
	}
	x.at(now, 0)
	if !x.svc.Sweep(x.ctx, "") {
		t.Fatal("no renewal is due after the clock was corrected")
	}
	x.svc.RefreshIfDue(x.ctx)
	x.inUse(now.Add(month))
	if x.svc.Sweep(x.ctx, "") {
		t.Fatal("a renewal is due straight after one")
	}
}

func TestAFutureIssueTimeDoesNotCorrectTheClockMark(t *testing.T) {
	x := newClockFixture(t, false)
	key := x.trustNewKey()
	x.must(x.svc.Upload(x.ctx, "", x.offline(key, x.real.Add(-day), x.real.Add(-day))))
	x.sweepAhead(20*day, 300)
	early := x.offline(key, x.real.Add(10*time.Minute), x.real.Add(-time.Hour))
	if err := x.svc.Upload(x.ctx, "", early); flowCode(err) != ReasonClockRollback {
		t.Fatalf("a licence issued 10 minutes from now: %v", err)
	}
}

func TestAnEnvironmentFileIssuedInTheFutureWaits(t *testing.T) {
	x := newClockFixture(t, false)
	key := x.trustNewKey()
	x.must(x.svc.Upload(x.ctx, "", x.offline(key, x.real.Add(-day), x.real.Add(-day))))
	x.sweepAhead(20*day, 300)
	before, start := x.state(), x.real.Add(-time.Hour)
	x.svc.cfg.File = filepath.Join(t.TempDir(), "licence.pmlic")
	x.must(os.WriteFile(x.svc.cfg.File, []byte(x.offline(key, x.real.Add(20*time.Hour), start)), 0o600))
	x.svc.LoadEnvFile(x.ctx)
	if after := x.state(); after.Revision != before.Revision || !x.clockMark().Equal(*before.ClockHighWaterAt) {
		t.Fatal("a file issued 20 hours from now changed the licence or the clock mark")
	}
	x.at(x.real.Add(21*time.Hour), 0)
	x.svc.LoadEnvFile(x.ctx)
	x.inUse(start.Add(month))
}
