package license

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licensetest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

type safeAuditor struct {
	mu      sync.Mutex
	entries []store.AuditEntry
}

func (a *safeAuditor) Record(_ context.Context, e store.AuditEntry) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.entries = append(a.entries, e)
	return nil
}

func (a *safeAuditor) last(t *testing.T, event string) store.AuditEntry {
	t.Helper()
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := len(a.entries) - 1; i >= 0; i-- {
		if a.entries[i].Event == event {
			return a.entries[i]
		}
	}
	t.Fatalf("no %s in the audit log", event)
	return store.AuditEntry{}
}

type providedFixture struct {
	t       *testing.T
	d       *database.DB
	svc     *Service
	ls      *licensetest.Server
	st      *store.LicenseStore
	ctx     context.Context
	audit   *safeAuditor
	install string
	secret  string
	hash    string
	sign    func(*licfmt.Payload) (string, error)
	offline bool
	member  sync.Mutex
	ended   bool
	noted   ProvidedInstall
}

func newProvidedEncryption(t *testing.T) *util.Encryption {
	t.Helper()
	t.Setenv("AI_ENCRYPTION_KEY", "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	enc, err := util.NewEncryption()
	if err != nil {
		t.Fatal(err)
	}
	return enc
}

func newProvidedFixture(t *testing.T) *providedFixture {
	t.Helper()
	d := pgtest.OpenEmpty(t)
	registerEE(t)
	enc := newProvidedEncryption(t)
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	kr, err := licfmt.NewKeyring(
		licfmt.Key{Kid: "on-unit", Class: licfmt.ClassOnline, PublicKey: pub},
		licfmt.Key{Kid: "off-unit", Class: licfmt.ClassOffline, PublicKey: pub},
	)
	if err != nil {
		t.Fatal(err)
	}
	sign := func(p *licfmt.Payload) (string, error) {
		kid := "on-unit"
		if p.Mode == licfmt.ModeOffline {
			kid = "off-unit"
		}
		return licfmt.Sign(kid, p, priv)
	}
	x := &providedFixture{}
	ls := licensetest.New(func(p *licfmt.Payload) (string, error) {
		if x.offline {
			p.Mode = licfmt.ModeOffline
		}
		return sign(p)
	})
	ls.Server = httptest.NewServer(ls)
	t.Cleanup(ls.Close)
	x.t, x.d, x.ls, x.st, x.ctx, x.audit, x.sign = t, d, ls, store.NewLicenseStore(d), hostctx.WithDB(context.Background(), d), &safeAuditor{}, sign
	x.svc = NewService(x.st, kr, nil, Config{ServerURL: ls.URL, Online: true, allowLocalHTTP: true, ProductVersion: "2.2.0"}, nil)
	x.svc.SetDeps(Deps{Enc: enc, Audit: x.audit})
	id, err := x.st.InstallIdentity(x.ctx)
	if err != nil {
		t.Fatal(err)
	}
	x.install = id.InstallID
	x.secret, x.hash = NewClaimSecret()
	return x
}

func (x *providedFixture) must(err error) {
	x.t.Helper()
	if err != nil {
		x.t.Fatal(err)
	}
}

func (x *providedFixture) provided() *licensetest.Licence {
	return x.ls.Add(licensetest.Licence{Plan: ProvidedPlan, Install: x.install, SecretHash: x.hash})
}

func (x *providedFixture) claimFor(l *licensetest.Licence, installedID string) ProvidedClaim {
	return ProvidedClaim{Code: x.ls.Claim(l, x.install), Secret: x.secret, InstalledID: installedID, Active: x.active, Installing: x.installing}
}

func (x *providedFixture) active(context.Context) (bool, error) {
	x.member.Lock()
	defer x.member.Unlock()
	return !x.ended, nil
}

func (x *providedFixture) installing(_ context.Context, in ProvidedInstall) (bool, error) {
	x.member.Lock()
	defer x.member.Unlock()
	if x.ended {
		return false, nil
	}
	x.noted = in
	return true, nil
}

// endMembership ends it and returns what it had installed or was about to.
func (x *providedFixture) endMembership() ProvidedInstall {
	x.member.Lock()
	defer x.member.Unlock()
	x.ended = true
	return x.noted
}

func (x *providedFixture) leave() error { return x.svc.ReleaseProvided(x.ctx, x.endMembership()) }

// own activates a licence of the client's own with its key.
func (x *providedFixture) own(l licensetest.Licence) *licensetest.Licence {
	x.t.Helper()
	added := x.ls.Add(l)
	x.must(x.svc.Activate(x.ctx, "", added.Key))
	return added
}

func (x *providedFixture) state() *store.LicenseState {
	x.t.Helper()
	st, err := x.st.State(x.ctx)
	x.must(err)
	return st
}

func (x *providedFixture) held() Verified {
	x.t.Helper()
	_, v, err := x.svc.heldLicence(x.ctx)
	x.must(err)
	return v
}

func (x *providedFixture) heldID() string {
	x.t.Helper()
	if v := x.held(); v.Payload != nil {
		return v.Payload.LicenceID
	}
	return ""
}

func (x *providedFixture) token() string {
	x.t.Helper()
	tok, err := x.svc.decrypt(x.state().ActivationTokenEnc)
	x.must(err)
	return tok
}

func (x *providedFixture) verdict(installedID string) ProvidedVerdict {
	x.t.Helper()
	v, _, err := x.svc.JudgeProvided(x.ctx, installedID)
	x.must(err)
	return v
}

func (x *providedFixture) at(now time.Time) {
	fn := func() time.Time { return now }
	x.svc.now = fn
	x.ls.With(func() { x.ls.Now = fn })
	x.svc.EvictHost("")
}

// installed redeems a provided licence and returns it.
func (x *providedFixture) installed() *licensetest.Licence {
	x.t.Helper()
	l := x.provided()
	in, err := x.svc.RedeemProvidedClaim(x.ctx, x.claimFor(l, ""))
	x.must(err)
	if in.LicenceID != l.ID || x.heldID() != l.ID || in.ActivationID != x.state().ActivationID || x.noted != in {
		x.t.Fatalf("installed %+v, noted %+v, held %q, want %q", in, x.noted, x.heldID(), l.ID)
	}
	return l
}

// inUse fails unless the stored licence is l and the licence server still knows its activation.
func (x *providedFixture) inUse(l *licensetest.Licence) {
	x.t.Helper()
	tok := x.token()
	x.ls.With(func() {
		if got := x.heldID(); got != l.ID || l.Status != "active" || l.Token == "" || l.Token != tok {
			x.t.Fatalf("held %q with a live token %v, licence %q is %s", got, l.Token == tok, l.ID, l.Status)
		}
	})
}
