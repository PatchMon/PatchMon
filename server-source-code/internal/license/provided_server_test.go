package license

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

const fleetMSP = "Example MSP"

var providedModules = []string{"core", "macos", "msp_clients", "pmvas"}

type lsLicence struct {
	id, plan, key, install, status, token string
	secretHash                            string
	modules                               []string
	trial                                 bool
	grace                                 int
	term                                  time.Time
	issuedDocs                            int
}

type lsClaim struct {
	licence *lsLicence
	install string
	expires time.Time
	used    bool
}

type lsRefusal struct {
	status int
	code   string
	reason string
	retry  int
}

// providedLS is a licence server that answers claims, renewals and releases like the real one.
type providedLS struct {
	*httptest.Server
	priv ed25519.PrivateKey

	mu       sync.Mutex
	now      func() time.Time
	licences map[string]*lsLicence
	claims   map[string]*lsClaim
	calls    map[string]int
	redeems  []map[string]any
	releases []string
	seq      int

	refuse map[string]lsRefusal
	alter  func(*licfmt.Payload)
	change func(answer map[string]any)
	after  map[string]func()
	drop   map[string]bool
}

func (f *providedLS) with(fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn()
}

func (f *providedLS) next() int { f.seq++; return f.seq }

func (f *providedLS) add(l lsLicence) *lsLicence {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := f.next()
	l.id = fmt.Sprintf("lic_%026d", n)
	if l.status == "" {
		l.status = "active"
	}
	if l.modules == nil {
		l.modules = []string{"core", "macos", "pmvas"}
	}
	if l.plan == ProvidedPlan {
		l.modules, l.grace = providedModules, 7
	} else {
		l.key = fmt.Sprintf("PMK1-ABCD-EFGH-JKMN-PQRS-TVWX-YZ01-2345-%04d", n)
	}
	if l.term.IsZero() {
		l.term = f.now().AddDate(100, 0, 0)
	}
	f.licences[l.id] = &l
	return &l
}

func (f *providedLS) claim(l *lsLicence, install string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	code := fmt.Sprintf("%043d", f.next())
	f.claims[code] = &lsClaim{licence: l, install: install, expires: f.now().Add(10 * time.Minute)}
	return code
}

func (f *providedLS) count(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[path]
}

func (f *providedLS) status(l *lsLicence) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return l.status
}

func (f *providedLS) spent(code string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.claims[code].used
}

func (f *providedLS) total() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		n += c
	}
	return n
}

func (f *providedLS) byToken(token string) *lsLicence {
	for _, l := range f.licences {
		if token != "" && l.token == token {
			return l
		}
	}
	return nil
}

func (f *providedLS) inactive(l *lsLicence) *lsRefusal {
	switch {
	case l.status != "active":
		return &lsRefusal{status: http.StatusForbidden, code: "licence_inactive", reason: l.status}
	case !l.term.After(f.now()):
		return &lsRefusal{status: http.StatusForbidden, code: "licence_inactive", reason: "term_ended"}
	}
	return nil
}

func (f *providedLS) document(l *lsLicence, install string) map[string]any {
	now := f.now().UTC().Truncate(time.Second)
	l.issuedDocs++
	p := &licfmt.Payload{
		Customer: fleetMSP, CustomerID: "cus_00000000000000000000000001", DocID: fmt.Sprintf("ldoc_%026d", f.next()), LicenceID: l.id, InstallID: install,
		Issued: now, NotBefore: now, Expires: now.Add(30 * 24 * time.Hour), TermEnd: l.term.UTC().Truncate(time.Second), GraceDays: l.grace,
		Mode: licfmt.ModeOnline, Modules: append([]string{}, l.modules...), Plan: l.plan, Trial: l.trial, V: licfmt.Version, OverLimit: licfmt.OverLimitWarn,
	}
	if p.TermEnd.Before(p.Expires) {
		p.Expires = p.TermEnd
	}
	if l.plan == ProvidedPlan {
		p.NotBefore = now.Add(-5 * time.Minute)
	}
	if f.alter != nil {
		f.alter(p)
	}
	tok, err := licfmt.Sign("on-unit", p, f.priv)
	if err != nil {
		panic(err)
	}
	return map[string]any{"licence": map[string]any{"token": tok}, "refresh_after": now.Add(24 * time.Hour), "support_tier": "community"}
}

func (f *providedLS) activate(l *lsLicence, install string) (map[string]any, *lsRefusal) {
	if r := f.inactive(l); r != nil {
		return nil, r
	}
	if l.install != "" && l.install != install {
		return nil, &lsRefusal{status: http.StatusConflict, code: "licence_bound_elsewhere"}
	}
	l.install = install
	l.token = fmt.Sprintf("pma1_%032d", f.next())
	out := f.document(l, install)
	out["activation_id"], out["activation_token"] = fmt.Sprintf("act_%d", f.next()), l.token
	return out, nil
}

func (f *providedLS) redeem(body map[string]any) (map[string]any, *lsRefusal) {
	invalid := &lsRefusal{status: http.StatusGone, code: "claim_invalid"}
	code, _ := body["code"].(string)
	install, _ := body["install_id"].(string)
	c := f.claims[code]
	if c == nil || c.install != install {
		return nil, invalid
	}
	l := c.licence
	secret, sent := body["claim_secret"].(string)
	sum := sha256.Sum256([]byte(secret))
	switch {
	case l.secretHash != "" && hex.EncodeToString(sum[:]) != l.secretHash, l.secretHash == "" && sent:
		return nil, invalid
	case l.secretHash != "" && body["usage"] == nil:
		return nil, &lsRefusal{status: http.StatusBadRequest, code: "validation_failed"}
	case c.used:
		return nil, &lsRefusal{status: http.StatusGone, code: "claim_used"}
	case !c.expires.After(f.now()):
		return nil, &lsRefusal{status: http.StatusGone, code: "claim_expired"}
	}
	out, refusal := f.activate(l, install)
	if refusal != nil {
		return nil, refusal
	}
	c.used = true
	if l.plan != ProvidedPlan {
		l.key = fmt.Sprintf("PMK1-ABCD-EFGH-JKMN-PQRS-TVWX-YZ01-9999-%04d", f.next())
		out["licence_key"] = l.key
	}
	return out, nil
}

func (f *providedLS) answer(path, bearer string, body map[string]any) (map[string]any, *lsRefusal) {
	if r, ok := f.refuse[path]; ok {
		return nil, &r
	}
	nested, _ := body["install"].(map[string]any)
	install, _ := nested["install_id"].(string)
	switch path {
	case "/v1/activate":
		key, _ := body["licence_key"].(string)
		for _, l := range f.licences {
			if l.key != "" && sameLicenceKey(l.key, key) {
				return f.activate(l, install)
			}
		}
		return nil, &lsRefusal{status: http.StatusForbidden, code: "activation_refused"}
	case "/v1/claims/redeem":
		f.redeems = append(f.redeems, body)
		return f.redeem(body)
	case "/v1/refresh":
		l := f.byToken(bearer)
		if l == nil || l.install != install {
			return nil, &lsRefusal{status: http.StatusUnauthorized, code: "activation_unknown"}
		}
		if r := f.inactive(l); r != nil {
			return nil, r
		}
		return f.document(l, install), nil
	case "/v1/release":
		l := f.byToken(bearer)
		if l == nil || l.install != body["install_id"] {
			return nil, &lsRefusal{status: http.StatusUnauthorized, code: "unauthorised"}
		}
		f.releases = append(f.releases, l.id)
		l.token = ""
		if l.plan == ProvidedPlan {
			l.status = "revoked"
		} else {
			l.install = ""
		}
		return nil, nil
	case "/v1/install-proofs":
		l := f.byToken(bearer)
		audience, _ := body["audience"].(string)
		switch {
		case l == nil || l.install != body["install_id"]:
			return nil, &lsRefusal{status: http.StatusUnauthorized, code: "activation_unknown"}
		case audience != "patchmon-portal" && audience != "patchmon-fleet":
			return nil, &lsRefusal{status: http.StatusUnprocessableEntity, code: "validation_failed"}
		case l.status == "revoked":
			return nil, &lsRefusal{status: http.StatusForbidden, code: "licence_inactive", reason: "revoked"}
		}
		return map[string]any{"proof": "pmip1_" + audience, "expires_at": f.now().Add(2 * time.Minute)}, nil
	}
	return nil, &lsRefusal{status: http.StatusNotFound, code: "not_found"}
}

func (f *providedLS) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	f.mu.Lock()
	f.calls[r.URL.Path]++
	out, refusal := f.answer(r.URL.Path, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), body)
	if out != nil && f.change != nil {
		f.change(out)
	}
	drop, after := f.drop[r.URL.Path], f.after[r.URL.Path]
	f.mu.Unlock()
	if after != nil {
		after()
	}
	switch {
	case drop:
		panic(http.ErrAbortHandler)
	case refusal != nil:
		if refusal.retry > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(refusal.retry))
		}
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(refusal.status)
		_ = json.NewEncoder(w).Encode(map[string]string{"code": refusal.code, "reason": refusal.reason})
	case out == nil:
		w.WriteHeader(http.StatusNoContent)
	default:
		_ = json.NewEncoder(w).Encode(out)
	}
}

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
	ls      *providedLS
	st      *store.LicenseStore
	ctx     context.Context
	audit   *safeAuditor
	install string
	secret  string
	hash    string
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
	kr, err := licfmt.NewKeyring(licfmt.Key{Kid: "on-unit", Class: licfmt.ClassOnline, PublicKey: pub})
	if err != nil {
		t.Fatal(err)
	}
	ls := &providedLS{priv: priv, now: time.Now, licences: map[string]*lsLicence{}, claims: map[string]*lsClaim{}, calls: map[string]int{},
		refuse: map[string]lsRefusal{}, after: map[string]func(){}, drop: map[string]bool{}}
	ls.Server = httptest.NewServer(ls)
	t.Cleanup(ls.Close)
	x := &providedFixture{t: t, d: d, ls: ls, st: store.NewLicenseStore(d), ctx: hostctx.WithDB(context.Background(), d), audit: &safeAuditor{}}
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

func (x *providedFixture) provided() *lsLicence {
	return x.ls.add(lsLicence{plan: ProvidedPlan, install: x.install, secretHash: x.hash})
}

func (x *providedFixture) claimFor(l *lsLicence, installedID string) ProvidedClaim {
	return ProvidedClaim{Code: x.ls.claim(l, x.install), Secret: x.secret, InstalledID: installedID, Active: x.active, Installing: x.installing}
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
func (x *providedFixture) own(l lsLicence) *lsLicence {
	x.t.Helper()
	added := x.ls.add(l)
	x.must(x.svc.Activate(x.ctx, "", added.key))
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
	v, err := x.svc.JudgeProvided(x.ctx, installedID)
	x.must(err)
	return v
}

func (x *providedFixture) at(now time.Time) {
	fn := func() time.Time { return now }
	x.svc.now = fn
	x.ls.with(func() { x.ls.now = fn })
	x.svc.EvictHost("")
}

// installed redeems a provided licence and returns it.
func (x *providedFixture) installed() *lsLicence {
	x.t.Helper()
	l := x.provided()
	in, err := x.svc.RedeemProvidedClaim(x.ctx, x.claimFor(l, ""))
	x.must(err)
	if in.LicenceID != l.id || x.heldID() != l.id || in.ActivationID != x.state().ActivationID || x.noted != in {
		x.t.Fatalf("installed %+v, noted %+v, held %q, want %q", in, x.noted, x.heldID(), l.id)
	}
	return l
}

// inUse fails unless the stored licence is l and the licence server still knows its activation.
func (x *providedFixture) inUse(l *lsLicence) {
	x.t.Helper()
	tok := x.token()
	x.ls.mu.Lock()
	defer x.ls.mu.Unlock()
	if got := x.heldID(); got != l.id || l.status != "active" || l.token == "" || l.token != tok {
		x.t.Fatalf("held %q with a live token %v, licence %q is %s", got, l.token == tok, l.id, l.status)
	}
}
