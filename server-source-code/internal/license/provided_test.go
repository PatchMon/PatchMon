package license

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/google/uuid"
)

func TestJudgeProvided(t *testing.T) {
	const ours, earlier, own = "lic_00000000000000000000000001", "lic_00000000000000000000000002", "lic_00000000000000000000000003"
	now := base.Add(24 * time.Hour)
	doc := func(id, plan string, change ...func(*Verified)) Verified {
		v := Verified{State: StateActive, Payload: &licfmt.Payload{LicenceID: id, Plan: plan}}
		for _, c := range change {
			c(&v)
		}
		return v
	}
	ended := func(v *Verified) { v.State = StateReadOnly }
	grace := func(v *Verified) { v.State = StateGrace }
	trial := func(v *Verified) { v.Payload.Trial = true }
	mark := func(d time.Duration) *time.Time { at := now.Add(d); return &at }

	kr, _ := testKey(t)
	enc := newProvidedEncryption(t)
	token, err := enc.Encrypt("pma1_x")
	if err != nil {
		t.Fatal(err)
	}
	online := func(lastError string) store.LicenseState {
		return store.LicenseState{Source: SourceOnline, Token: "x", ActivationTokenEnc: token, LastRefreshError: lastError}
	}
	refused := func(reason, last string) store.LicenseState { return online(joinRefreshError(reason, last)) }
	blocked := online("licence_bound_elsewhere")
	blocked.RefreshBlockedReason = blockedElsewhere
	unreadable := online("")
	unreadable.ActivationTokenEnc = "not-encrypted-with-this-key"
	file := store.LicenseState{Source: SourceFile, Token: "x"}
	fileOverOnline := store.LicenseState{Source: SourceFile, Token: "x", ActivationTokenEnc: token}

	for _, c := range []struct {
		name string
		st   store.LicenseState
		v    Verified
		want ProvidedVerdict
	}{
		{"nothing", store.LicenseState{Source: SourceNone}, Verified{State: StateUnlicensed}, ProvidedAsk},
		{"community", online(""), doc(own, "community"), ProvidedAsk},
		{"community, suspended", refused("suspended", "licence_inactive:suspended"), doc(own, "community"), ProvidedAsk},
		{"community, past grace", online("unreachable"), doc(own, "community", ended), ProvidedAsk},
		{"community in a file", file, doc(own, "community"), ProvidedOwn},
		{"running trial", online(""), doc(own, "pro", trial), ProvidedOwn},
		{"running trial, suspended", refused("suspended", ""), doc(own, "pro", trial), ProvidedOwnSuspended},
		{"ended trial", online("licence_inactive:term_ended"), doc(own, "pro", trial, ended), ProvidedAsk},
		{"ended trial, suspended", refused("suspended", ""), doc(own, "pro", trial, ended), ProvidedOwnSuspended},

		{"provided by an earlier membership", online(""), doc(earlier, ProvidedPlan), ProvidedAsk},
		{"provided by an earlier membership, suspended", refused("suspended", ""), doc(earlier, ProvidedPlan), ProvidedAsk},
		{"provided, working", online(""), doc(ours, ProvidedPlan), ProvidedInstalled},
		{"provided, grace", online("unreachable"), doc(ours, ProvidedPlan, grace), ProvidedInstalled},
		{"provided, past grace", online("unreachable"), doc(ours, ProvidedPlan, ended), ProvidedInstalled},
		{"provided, suspended", refused("suspended", ""), doc(ours, ProvidedPlan), ProvidedInstalled},
		{"provided, revoked", refused("revoked", ""), doc(ours, ProvidedPlan), ProvidedInstalled},
		{"provided, activation unknown", online("activation_unknown"), doc(ours, ProvidedPlan), ProvidedAsk},
		{"provided, activation unreadable", unreadable, doc(ours, ProvidedPlan), ProvidedAsk},

		{"own", online(""), doc(own, "pro"), ProvidedOwn},
		{"own, not renewing", online("activation_unknown"), doc(own, "pro"), ProvidedOwn},
		{"own, grace", online("licence_inactive:term_ended"), doc(own, "pro", grace), ProvidedOwn},
		{"own, past grace", online("licence_inactive:term_ended"), doc(own, "pro", ended), ProvidedAsk},
		{"own, past grace, service unreachable", online("unreachable"), doc(own, "enterprise", ended), ProvidedAsk},
		{"own, suspended", refused("suspended", ""), doc(own, "pro"), ProvidedOwnSuspended},
		{"own, suspended, past grace", refused("suspended", "unreachable"), doc(own, "pro", ended), ProvidedOwnSuspended},
		{"own, revoked, still on", refused("revoked", "unreachable"), doc(own, "pro"), ProvidedAsk},
		{"own, revoked, past grace", refused("revoked", ""), doc(own, "msp", ended), ProvidedAsk},
		{"own, moved to another server", blocked, doc(own, "pro"), ProvidedOwn},
		{"own, moved to another server, past grace", blocked, doc(own, "pro", ended), ProvidedAsk},
		{"own, past grace, needs a newer PatchMon", online("upgrade_required"), doc(own, "pro", ended), ProvidedOwn},
		{"own, past grace, now a file licence", online("licence_inactive:offline_licence"), doc(own, "pro", ended), ProvidedOwn},
		{"own file", file, doc(own, "pro"), ProvidedOwn},
		{"own file, past grace", file, doc(own, "pro", ended), ProvidedAsk},
		{"own file over an online licence, past grace", fileOverOnline, doc(own, "pro", ended), ProvidedOwn},
		{"platform", store.LicenseState{Source: SourceProvisioned, Token: "x"}, doc(own, "pro"), ProvidedManaged},

		{"own, past grace, refused for a reason of a newer service", online("licence_inactive:unknown"), doc(own, "pro", ended), ProvidedOwn},
		{"unknown key", online(""), Verified{State: StateInvalid, Reason: "unknown_kid"}, ProvidedInvalid},
		{"unknown key, revoked", refused("revoked", ""), Verified{State: StateInvalid, Reason: "unknown_kid"}, ProvidedInvalid},
		{"not valid yet", online(""), Verified{State: StateInvalid, Reason: "not_yet_valid"}, ProvidedInvalid},
		{"newer format", file, Verified{State: StateInvalid, Reason: "unsupported_version"}, ProvidedInvalid},
		{"field of a newer format", online(""), Verified{State: StateInvalid, Reason: "unknown_field"}, ProvidedInvalid},
		{"damaged document", online(""), Verified{State: StateInvalid, Reason: "bad_signature"}, ProvidedAsk},
		{"damaged document, suspended", refused("suspended", ""), Verified{State: StateInvalid, Reason: "bad_signature"}, ProvidedOwnSuspended},
		{"document of another server in a file", file, Verified{State: StateInvalid, Reason: "wrong_install"}, ProvidedAsk},
		{"clock behind, nothing held", store.LicenseState{Source: SourceNone, ClockHighWaterAt: mark(49 * time.Hour)}, Verified{State: StateUnlicensed}, ProvidedClock},
		{"clock behind the last document", store.LicenseState{Source: SourceNone, HighWaterAt: mark(49 * time.Hour)}, Verified{State: StateUnlicensed}, ProvidedClock},
		{"clock a little behind", store.LicenseState{Source: SourceNone, HighWaterAt: mark(47 * time.Hour)}, Verified{State: StateUnlicensed}, ProvidedAsk},
	} {
		s := &Service{keyring: kr, enc: enc, now: func() time.Time { return now }, cfg: Config{ServerURL: "https://licence.example.test", Online: true}}
		if got := s.judgeProvided(&c.st, c.v, ours); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	for name, s := range map[string]*Service{
		"registry":      {registry: &hostctx.Registry{}, now: time.Now},
		"multi-context": {cfg: Config{MultiContext: true}, now: time.Now},
		"admin mode":    {cfg: Config{AdminMode: true}, now: time.Now},
	} {
		if got := s.judgeProvided(&store.LicenseState{}, Verified{}, ""); got != ProvidedManaged {
			t.Errorf("%s: %q, want %q", name, got, ProvidedManaged)
		}
	}
	env := &Service{cfg: Config{File: "/licence.txt"}, now: time.Now}
	if got := env.judgeProvided(&store.LicenseState{}, Verified{}, ""); got != ProvidedEnvFile {
		t.Errorf("licence file from the environment: %q", got)
	}
}

func TestRedeemProvidedClaimInstallsWithoutAKey(t *testing.T) {
	for name, key := range map[string]any{"no key in the answer": nil, "a key from an older licence server": "PMK1-ABCD-EFGH-JKMN-PQRS-TVWX-YZ01-2345-6789"} {
		t.Run(name, func(t *testing.T) {
			x := newProvidedFixture(t)
			if key != nil {
				x.ls.change = func(a map[string]any) { a["licence_key"] = key }
			}
			l := x.installed()
			x.inUse(l)
			st := x.state()
			if st.Source != SourceOnline || st.LicenceKeyEnc != "" || st.LicenceKeyHint != "" || st.NextRefreshAt == nil {
				t.Fatalf("state %+v", st)
			}
			body := x.ls.redeems[0]
			if body["claim_secret"] != x.secret || body["install_id"] != x.install || body["usage"] == nil || body["install_fingerprint"] == "" || body["install"] != nil {
				t.Fatalf("request %v", body)
			}
			if x.svc.Has(x.ctx, "macos") != ModuleActive || x.svc.Has(x.ctx, "msp_clients") != ModuleAbsent {
				t.Fatalf("modules %v", x.svc.Entitlements(x.ctx).Modules)
			}
			if got := x.verdict(l.id); got != ProvidedInstalled {
				t.Fatalf("asks again after installing: %q", got)
			}
			x.must(x.svc.Refresh(x.ctx))
			x.inUse(l)
			e := x.audit.last(t, "license.claimed")
			raw, _ := json.Marshal(e.Metadata)
			if !e.Success || e.Metadata["licence_id"] != l.id || e.Metadata["provided"] != true {
				t.Fatalf("audit %+v", e)
			}
			if code := body["code"].(string); strings.Contains(string(raw), code) || strings.Contains(string(raw), x.secret) || strings.Contains(string(raw), x.hash) || strings.Contains(string(raw), "key") {
				t.Fatalf("audit holds a secret: %s", raw)
			}
		})
	}
}

func TestProvidedLicenceReplacesOnlyWhatIsDeadOrFree(t *testing.T) {
	past := time.Now().Add(-90 * 24 * time.Hour)
	for name, c := range map[string]struct {
		prepare  func(x *providedFixture) *lsLicence
		released bool
	}{
		"community":        {func(x *providedFixture) *lsLicence { return x.own(lsLicence{plan: "community"}) }, true},
		"provided earlier": {func(x *providedFixture) *lsLicence { return x.installed() }, true},
		"own, revoked":     {func(x *providedFixture) *lsLicence { return x.refused("revoked") }, true},
		"own, revoked but not told": {func(x *providedFixture) *lsLicence {
			return x.lapsed(past, func(l *lsLicence) { l.status = "revoked" })
		}, true},
		"own, ended": {func(x *providedFixture) *lsLicence { return x.lapsed(past, func(l *lsLicence) { l.term = past }) }, true},
		"own, key and token replaced": {func(x *providedFixture) *lsLicence {
			return x.lapsed(past, func(l *lsLicence) { l.token, l.key = "", "" })
		}, false},
		"own, moved to another server": {func(x *providedFixture) *lsLicence {
			return x.lapsed(past, func(l *lsLicence) { l.token, l.install = "", uuid.NewString() })
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			x := newProvidedFixture(t)
			old := c.prepare(x)
			if got := x.verdict(""); got != ProvidedAsk {
				t.Fatalf("verdict %q", got)
			}
			l := x.provided()
			if _, err := x.svc.RedeemProvidedClaim(x.ctx, x.claimFor(l, "")); err != nil {
				t.Fatal(err)
			}
			x.inUse(l)
			if got := slices.Contains(x.ls.releases, old.id); got != c.released {
				t.Fatalf("released %v, want the old one released: %v", x.ls.releases, c.released)
			}
			if slices.Contains(x.ls.releases, l.id) {
				t.Fatal("the provided licence was released")
			}
		})
	}
}

// refused leaves a stored licence that the licence server refused to renew for reason.
func (x *providedFixture) refused(reason string) *lsLicence {
	x.t.Helper()
	l := x.own(lsLicence{plan: "pro", grace: 30})
	x.ls.with(func() { l.status = reason })
	if err := x.svc.Refresh(x.ctx); flowCode(err) != "licence_inactive" {
		x.t.Fatalf("refresh of a %s licence: %v", reason, err)
	}
	return l
}

// lapsed leaves a licence of the client's own whose document and grace ran out while the server heard nothing about change.
func (x *providedFixture) lapsed(since time.Time, change func(*lsLicence)) *lsLicence {
	x.t.Helper()
	x.at(since.Add(-time.Hour))
	l := x.own(lsLicence{plan: "pro", grace: 30, term: since.Add(300 * 24 * time.Hour)})
	x.at(time.Now())
	x.ls.with(func() { change(l) })
	if v := x.held(); v.State != StateReadOnly {
		x.t.Fatalf("the licence did not lapse: %s", v.State)
	}
	return l
}

func TestALicenceOfTheClientsOwnIsNeverReplaced(t *testing.T) {
	past := time.Now().Add(-90 * 24 * time.Hour)
	for name, c := range map[string]struct {
		prepare func(x *providedFixture)
		want    ProvidedVerdict
		asks    bool
	}{
		"paid":                 {func(x *providedFixture) { x.own(lsLicence{plan: "pro"}) }, ProvidedOwn, false},
		"suspended":            {func(x *providedFixture) { x.refused("suspended") }, ProvidedOwnSuspended, false},
		"running trial":        {func(x *providedFixture) { x.own(lsLicence{plan: "pro", trial: true}) }, ProvidedOwn, false},
		"already installed":    {func(x *providedFixture) { x.installed() }, ProvidedInstalled, false},
		"lapsed but alive":     {func(x *providedFixture) { x.lapsed(past, func(*lsLicence) {}) }, ProvidedOwn, true},
		"lapsed and suspended": {func(x *providedFixture) { x.lapsed(past, func(l *lsLicence) { l.status = "suspended" }) }, ProvidedOwnSuspended, true},
		"community, paid since": {func(x *providedFixture) {
			l := x.own(lsLicence{plan: "community"})
			x.ls.with(func() { l.plan = "pro" })
		}, ProvidedOwn, true},
		"ended trial, paid since": {func(x *providedFixture) {
			x.at(past)
			l := x.own(lsLicence{plan: "pro", trial: true, term: past.Add(14 * 24 * time.Hour)})
			x.at(time.Now())
			x.ls.with(func() { l.trial, l.term = false, time.Now().Add(300*24*time.Hour) })
		}, ProvidedOwn, true},
		"clock behind": {func(x *providedFixture) {
			x.must(x.st.AdvanceClockHighWater(x.ctx, time.Now().UTC().Add(72*time.Hour)))
		}, ProvidedClock, false},
	} {
		t.Run(name, func(t *testing.T) {
			x := newProvidedFixture(t)
			c.prepare(x)
			id, state, redeems, releases := x.heldID(), x.held().State, x.ls.count("/v1/claims/redeem"), x.ls.count("/v1/release")
			installed := ""
			if c.want == ProvidedInstalled {
				installed = id
			}
			if got := x.verdict(installed); (got == ProvidedAsk) != c.asks {
				t.Fatalf("verdict %q, asks want %v", got, c.asks)
			}
			claim := x.claimFor(x.provided(), installed)
			_, err := x.svc.RedeemProvidedClaim(x.ctx, claim)
			if flowCode(err) != string(c.want) {
				t.Fatalf("redeem: %v, want %s", err, c.want)
			}
			if x.ls.count("/v1/claims/redeem") != redeems || x.ls.spent(claim.Code) || x.ls.count("/v1/release") != releases {
				t.Fatal("the claim was sent or something was released")
			}
			if got := x.heldID(); got != id || (state == StateActive && x.held().State != StateActive) {
				t.Fatalf("holds %q %s, want %q", got, x.held().State, id)
			}
		})
	}
}

func TestStoredLicenceIsCheckedBeforeTheCodeIsSpent(t *testing.T) {
	x := newProvidedFixture(t)
	own := x.own(lsLicence{plan: "community"})
	claim := x.claimFor(x.provided(), "")
	for code, r := range map[string]lsRefusal{
		"rate_limited":                {status: 429, code: "rate_limited", retry: 60},
		"license_service_unavailable": {status: 503, code: "service_unavailable"},
		"license_server_unreachable":  {status: 502},
	} {
		x.ls.with(func() { x.ls.refuse["/v1/refresh"] = r })
		if _, err := x.svc.RedeemProvidedClaim(x.ctx, claim); flowCode(err) != code {
			t.Fatalf("%s: %v", code, err)
		}
	}
	if x.ls.spent(claim.Code) || x.ls.count("/v1/claims/redeem") != 0 || x.heldID() != own.id {
		t.Fatal("the code was sent although the stored licence could not be checked")
	}
	x.ls.with(func() { delete(x.ls.refuse, "/v1/refresh") })
	if _, err := x.svc.RedeemProvidedClaim(x.ctx, claim); err != nil {
		t.Fatal(err)
	}
}

func TestProvidedClaimRefusals(t *testing.T) {
	x := newProvidedFixture(t)
	community := x.own(lsLicence{plan: "community"})
	l := x.provided()
	portal := x.ls.add(lsLicence{plan: "pro", install: x.install})
	_, otherHash := NewClaimSecret()
	stolen := x.ls.add(lsLicence{plan: ProvidedPlan, install: x.install, secretHash: otherHash})
	otherMember := x.claimFor(l, "")
	otherMember.Code = x.ls.claim(l, uuid.NewString())
	expired := x.claimFor(l, "")
	x.ls.with(func() { x.ls.claims[expired.Code].expires = time.Now().Add(-time.Second) })
	used := x.claimFor(l, "")
	x.ls.with(func() { x.ls.claims[used.Code].used = true })
	malformed := x.claimFor(l, "")
	malformed.Secret = "pmcs1_short"
	suspended := x.ls.add(lsLicence{plan: ProvidedPlan, install: x.install, secretHash: x.hash, status: "suspended"})

	for name, c := range map[string]struct {
		claim ProvidedClaim
		code  string
	}{
		"a claim from the portal":         {x.claimFor(portal, ""), "claim_invalid"},
		"the home put its own hash":       {x.claimFor(stolen, ""), "claim_invalid"},
		"the code of another member":      {otherMember, "claim_invalid"},
		"expired":                         {expired, "claim_expired"},
		"used":                            {used, "claim_used"},
		"a secret of the wrong form":      {malformed, "claim_invalid"},
		"suspended since it was given":    {x.claimFor(suspended, ""), "licence_inactive"},
		"a code of the wrong form":        {ProvidedClaim{Code: "x", Secret: x.secret, Active: x.active, Installing: x.installing}, "claim_invalid"},
		"a code with a line break in it":  {ProvidedClaim{Code: strings.Repeat("a", 43) + "\n", Secret: x.secret, Active: x.active, Installing: x.installing}, "claim_invalid"},
		"a code that does not exist here": {ProvidedClaim{Code: strings.Repeat("a", 43), Secret: x.secret, Active: x.active, Installing: x.installing}, "claim_invalid"},
	} {
		if _, err := x.svc.RedeemProvidedClaim(x.ctx, c.claim); flowCode(err) != c.code {
			t.Errorf("%s: %v, want %s", name, err, c.code)
		}
		if e := x.audit.last(t, "license.claimed"); e.Success || e.Metadata["code"] != c.code {
			t.Errorf("%s: audit %+v", name, e)
		}
	}
	for code, r := range map[string]lsRefusal{
		"rate_limited":                {status: 429, code: "rate_limited", retry: 90},
		"license_service_unavailable": {status: 503, code: "service_unavailable"},
		"no_acceptable_key":           {status: 422, code: "unsupported_doc_version"},
		"licence_bound_elsewhere":     {status: 409, code: "licence_bound_elsewhere"},
		"license_server_unreachable":  {status: 500},
	} {
		x.ls.with(func() { x.ls.refuse["/v1/claims/redeem"] = r })
		if _, err := x.svc.RedeemProvidedClaim(x.ctx, x.claimFor(l, "")); flowCode(err) != code {
			t.Errorf("%s: %v", code, err)
		}
	}
	if x.heldID() != community.id || x.ls.count("/v1/release") != 0 || x.verdict("") != ProvidedAsk {
		t.Fatalf("holds %q after refusals, %d releases", x.heldID(), x.ls.count("/v1/release"))
	}
	x.ls.with(func() { delete(x.ls.refuse, "/v1/claims/redeem") })
	if _, err := x.svc.RedeemProvidedClaim(x.ctx, x.claimFor(l, "")); err != nil {
		t.Fatal(err)
	}
	x.inUse(l)
}

func TestAWrongDocumentIsReleasedAndNotStored(t *testing.T) {
	for name, alter := range map[string]func(*licfmt.Payload){
		"another plan":    func(p *licfmt.Payload) { p.Plan = "pro" },
		"with msp":        func(p *licfmt.Payload) { p.Modules = append(p.Modules, "msp") },
		"another install": func(p *licfmt.Payload) { p.InstallID = uuid.NewString() },
	} {
		t.Run(name, func(t *testing.T) {
			x := newProvidedFixture(t)
			own := x.own(lsLicence{plan: "community"})
			l := x.provided()
			x.ls.with(func() {
				x.ls.alter = func(p *licfmt.Payload) {
					if p.LicenceID == l.id {
						alter(p)
					}
				}
			})
			if _, err := x.svc.RedeemProvidedClaim(x.ctx, x.claimFor(l, "")); flowCode(err) != "activation_document_rejected" {
				t.Fatalf("redeem: %v", err)
			}
			if x.heldID() != own.id || !slices.Equal(x.ls.releases, []string{l.id}) {
				t.Fatalf("holds %q, released %v", x.heldID(), x.ls.releases)
			}
		})
	}
}

func TestADocumentThatOnlyThisServerCannotUseIsNotReleased(t *testing.T) {
	for name, c := range map[string]struct {
		spoil func(x *providedFixture)
		cure  func(x *providedFixture)
	}{
		"clock 10 minutes slow": {func(x *providedFixture) { x.slow(10 * time.Minute) }, func(x *providedFixture) { x.svc.now = time.Now }},
		"no activation ID": {func(x *providedFixture) { x.ls.change = func(a map[string]any) { delete(a, "activation_id") } },
			func(x *providedFixture) { x.ls.change = nil }},
		"damaged document": {func(x *providedFixture) {
			x.ls.change = func(a map[string]any) { a["licence"] = map[string]any{"token": "pmlic1.x.y.z"} }
		},
			func(x *providedFixture) { x.ls.change = nil }},
		"no activation token": {func(x *providedFixture) { x.ls.change = func(a map[string]any) { delete(a, "activation_token") } },
			func(x *providedFixture) { x.ls.change = nil }},
		"lost answer": {func(x *providedFixture) { x.ls.drop["/v1/claims/redeem"] = true },
			func(x *providedFixture) { delete(x.ls.drop, "/v1/claims/redeem") }},
	} {
		t.Run(name, func(t *testing.T) {
			x := newProvidedFixture(t)
			l := x.provided()
			c.spoil(x)
			if _, err := x.svc.RedeemProvidedClaim(x.ctx, x.claimFor(l, "")); err == nil {
				t.Fatal("installed")
			}
			if x.state().Token != "" || x.ls.count("/v1/release") != 0 || x.ls.status(l) != "active" {
				t.Fatalf("stored, released or ended: %s", x.ls.status(l))
			}
			c.cure(x)
			if _, err := x.svc.RedeemProvidedClaim(x.ctx, x.claimFor(l, "")); err != nil {
				t.Fatal(err)
			}
			x.inUse(l)
		})
	}
}

func TestALostActivationIsReplacedWithTheSameLicence(t *testing.T) {
	x := newProvidedFixture(t)
	l := x.installed()
	x.ls.with(func() { l.token = "" })
	if err := x.svc.Refresh(x.ctx); err == nil {
		t.Fatal("renewed with a lost activation")
	}
	if got := x.verdict(l.id); got != ProvidedAsk {
		t.Fatalf("verdict %q", got)
	}
	x.ls.after["/v1/claims/redeem"] = func() {
		x.must(x.st.RecordRefreshFailure(x.ctx, x.state().Revision, store.RefreshFailure{Error: "unreachable", CountFailure: true}))
	}
	if _, err := x.svc.RedeemProvidedClaim(x.ctx, x.claimFor(l, l.id)); err != nil {
		t.Fatal(err)
	}
	x.inUse(l)
	if x.ls.count("/v1/release") != 0 || x.verdict(l.id) != ProvidedInstalled {
		t.Fatalf("%d releases, verdict %q", x.ls.count("/v1/release"), x.verdict(l.id))
	}
}

func TestARenewalAtTheSameMomentDoesNotEndTheProvidedLicence(t *testing.T) {
	x := newProvidedFixture(t)
	community := x.own(lsLicence{plan: "community"})
	l := x.provided()
	renewals := 0
	x.ls.after["/v1/claims/redeem"] = func() {
		x.must(x.svc.Refresh(x.ctx))
		renewals++
	}
	before := x.state().Revision
	if _, err := x.svc.RedeemProvidedClaim(x.ctx, x.claimFor(l, "")); err != nil {
		t.Fatal(err)
	}
	x.inUse(l)
	if renewals != 1 || x.state().Revision < before+3 || !slices.Equal(x.ls.releases, []string{community.id}) {
		t.Fatalf("%d renewals, released %v", renewals, x.ls.releases)
	}
}

func TestRenewalsRacingWithAProvidedClaim(t *testing.T) {
	x := newProvidedFixture(t)
	community := x.own(lsLicence{plan: "community"})
	l := x.provided()
	claim := x.claimFor(l, "")
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
					_ = x.svc.Refresh(x.ctx)
				}
			}
		})
	}
	var err error
	for range 50 {
		if _, err = x.svc.RedeemProvidedClaim(x.ctx, claim); err == nil || !slices.Contains([]string{"license_state_changed", "claim_used"}, flowCode(err)) {
			break
		}
		claim = x.claimFor(l, "")
	}
	close(stop)
	wg.Wait()
	if err != nil {
		t.Fatal(err)
	}
	x.inUse(l)
	if slices.Contains(x.ls.releases, l.id) || !slices.Contains(x.ls.releases, community.id) {
		t.Fatalf("released %v", x.ls.releases)
	}
}

func TestAKeyAppliedAtTheSameMomentWins(t *testing.T) {
	x := newProvidedFixture(t)
	x.own(lsLicence{plan: "community"})
	l := x.provided()
	paid := x.ls.add(lsLicence{plan: "pro"})
	x.ls.after["/v1/claims/redeem"] = func() { x.must(x.svc.Activate(x.ctx, "", paid.key)) }
	if _, err := x.svc.RedeemProvidedClaim(x.ctx, x.claimFor(l, "")); flowCode(err) != string(ProvidedOwn) {
		t.Fatalf("redeem: %v", err)
	}
	x.inUse(paid)
	if x.ls.status(l) != "revoked" || slices.Contains(x.ls.releases, paid.id) {
		t.Fatalf("provided licence %s, released %v", x.ls.status(l), x.ls.releases)
	}
}

func TestKeysRacingWithAProvidedClaim(t *testing.T) {
	x := newProvidedFixture(t)
	for i := range 12 {
		x.must(x.st.Clear(x.ctx, ""))
		x.own(lsLicence{plan: "community"})
		l := x.provided()
		paid := x.ls.add(lsLicence{plan: "pro"})
		claim := x.claimFor(l, "")
		var wg sync.WaitGroup
		wg.Go(func() {
			time.Sleep(time.Duration(i) * 2 * time.Millisecond)
			if err := x.svc.Activate(x.ctx, "", paid.key); err != nil {
				t.Errorf("activate: %v", err)
			}
		})
		wg.Go(func() { _, _ = x.svc.RedeemProvidedClaim(x.ctx, claim) })
		wg.Wait()
		x.inUse(paid)
	}
}

func TestParallelProvidedClaimsInstallOnce(t *testing.T) {
	x := newProvidedFixture(t)
	l := x.provided()
	claim := x.claimFor(l, "")
	var wg sync.WaitGroup
	var mu sync.Mutex
	installed := 0
	for range 8 {
		wg.Go(func() {
			_, err := x.svc.RedeemProvidedClaim(x.ctx, claim)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				installed++
			case !slices.Contains([]string{"provision_in_progress", string(ProvidedAsk), "claim_used"}, flowCode(err)):
				t.Errorf("redeem: %v", err)
			}
		})
	}
	wg.Wait()
	if installed != 1 {
		t.Fatalf("installed %d times", installed)
	}
	x.inUse(l)
}

func TestLeavingWhileAClaimIsRedeemed(t *testing.T) {
	for name, wait := range map[string]bool{"membership ended before the licence is stored": false, "released right after": true} {
		t.Run(name, func(t *testing.T) {
			x := newProvidedFixture(t)
			l := x.provided()
			left := make(chan error, 1)
			x.ls.after["/v1/claims/redeem"] = func() {
				if !wait {
					go func() { left <- x.leave() }()
					time.Sleep(50 * time.Millisecond)
				}
			}
			claim := x.claimFor(l, "")
			if wait {
				claim.Installing = func(ctx context.Context, in ProvidedInstall) (bool, error) {
					ok, err := x.installing(ctx, in)
					go func() { left <- x.leave() }()
					time.Sleep(50 * time.Millisecond)
					return ok, err
				}
			}
			_, err := x.svc.RedeemProvidedClaim(x.ctx, claim)
			if (err == nil) != wait || (err != nil && flowCode(err) != "membership_ended") {
				t.Fatalf("redeem: %v", err)
			}
			x.must(<-left)
			if x.state().Token != "" || x.ls.status(l) != "revoked" {
				t.Fatalf("a licence is left behind: %q, %s", x.heldID(), x.ls.status(l))
			}
		})
	}
}

func TestAClaimAfterLeavingIsNotSent(t *testing.T) {
	x := newProvidedFixture(t)
	claim := x.claimFor(x.provided(), "")
	x.endMembership()
	if _, err := x.svc.RedeemProvidedClaim(x.ctx, claim); flowCode(err) != "membership_ended" {
		t.Fatalf("redeem: %v", err)
	}
	claim.Active = func(context.Context) (bool, error) { return false, errors.New("database down") }
	if _, err := x.svc.RedeemProvidedClaim(x.ctx, claim); err == nil || flowCode(err) != "" {
		t.Fatalf("redeem without a readable membership: %v", err)
	}
	if x.ls.total() != 0 {
		t.Fatalf("%d calls to the licence server", x.ls.total())
	}
}

func TestReleaseProvided(t *testing.T) {
	t.Run("ends it and takes it off", func(t *testing.T) {
		x := newProvidedFixture(t)
		l := x.installed()
		in := x.noted
		x.must(x.leave())
		if st := x.state(); st.Source != SourceNone || st.ActivationTokenEnc != "" || x.ls.status(l) != "revoked" || x.svc.Has(x.ctx, "macos") != ModuleAbsent {
			t.Fatalf("state %+v, licence %s", st, x.ls.status(l))
		}
		if e := x.audit.last(t, "license.released"); !e.Success || e.Metadata["licence_id"] != l.id {
			t.Fatalf("audit %+v", e)
		}
		calls := x.ls.total()
		x.must(x.svc.ReleaseProvided(x.ctx, in))
		if x.ls.total() != calls {
			t.Fatal("released twice")
		}
	})
	for name, down := range map[string]func(x *providedFixture){
		"licence server answers 503": func(x *providedFixture) {
			x.ls.refuse["/v1/release"] = lsRefusal{status: 503, code: "service_unavailable"}
		},
		"licence server gone": func(x *providedFixture) { x.ls.Close() },
		"online calls off":    func(x *providedFixture) { x.svc.cfg.Online = false },
	} {
		t.Run(name, func(t *testing.T) {
			x := newProvidedFixture(t)
			x.installed()
			down(x)
			x.must(x.leave())
			if x.state().Token != "" {
				t.Fatal("the licence stayed")
			}
		})
	}
	t.Run("any other licence stays", func(t *testing.T) {
		x := newProvidedFixture(t)
		x.must(x.svc.ReleaseProvided(x.ctx, ProvidedInstall{}))
		for _, plan := range []string{"community", "pro"} {
			l := x.own(lsLicence{plan: plan})
			x.must(x.svc.ReleaseProvided(x.ctx, ProvidedInstall{LicenceID: l.id, ActivationID: x.state().ActivationID}))
			x.inUse(l)
		}
		if x.ls.count("/v1/release") != 0 {
			t.Fatal("something was released")
		}
	})
	t.Run("a renewal at the same moment", func(t *testing.T) {
		x := newProvidedFixture(t)
		x.installed()
		tok := x.state()
		x.ls.after["/v1/release"] = func() {
			doc := store.StoredDocument{Token: tok.Token, IssuedAt: time.Now().UTC(), NextRefreshAt: tok.NextRefreshAt}
			x.must(x.st.StoreRefreshed(x.ctx, tok.Revision, doc))
		}
		x.must(x.leave())
		if x.state().Token != "" || x.ls.count("/v1/release") != 1 {
			t.Fatalf("token kept or %d releases", x.ls.count("/v1/release"))
		}
	})
	t.Run("a key applied at the same moment stays", func(t *testing.T) {
		x := newProvidedFixture(t)
		l := x.installed()
		paid := x.ls.add(lsLicence{plan: "pro"})
		x.ls.after["/v1/release"] = func() { x.must(x.svc.Activate(x.ctx, "", paid.key)) }
		x.must(x.leave())
		x.inUse(paid)
		if x.ls.status(l) != "revoked" {
			t.Fatalf("provided licence %s", x.ls.status(l))
		}
	})
}

func TestALateReleaseLeavesALaterInstallAlone(t *testing.T) {
	x := newProvidedFixture(t)
	first := x.installed()
	due := x.noted
	again, err := x.svc.RedeemProvidedClaim(x.ctx, x.claimFor(first, ""))
	x.must(err)
	x.must(x.svc.ReleaseProvided(x.ctx, due))
	x.inUse(first)
	second := x.installed()
	x.must(x.svc.ReleaseProvided(x.ctx, again))
	x.inUse(second)
	x.must(x.svc.ReleaseProvided(x.ctx, ProvidedInstall{LicenceID: first.id, ActivationID: x.noted.ActivationID}))
	x.inUse(second)
	x.must(x.svc.ReleaseProvided(x.ctx, x.noted))
	if x.state().Token != "" || x.ls.status(second) != "revoked" {
		t.Fatalf("the last install stayed: %q", x.heldID())
	}
}

func (x *providedFixture) slow(by time.Duration) {
	x.svc.now = func() time.Time { return time.Now().Add(-by) }
	x.svc.EvictHost("")
}

func TestProvidedLicenceOnASlowClock(t *testing.T) {
	for _, by := range []time.Duration{2 * time.Second, 4 * time.Minute} {
		t.Run(by.String(), func(t *testing.T) {
			x := newProvidedFixture(t)
			x.slow(by)
			l := x.installed()
			for range 3 {
				x.svc.Sweep(x.ctx, "")
				x.must(x.svc.Refresh(x.ctx))
			}
			x.inUse(l)
			s, err := x.svc.Status(x.ctx)
			x.must(err)
			if s.State != StateActive || len(s.Flags) != 0 || x.verdict(l.id) != ProvidedInstalled || x.svc.View(x.ctx, true).Banner != nil {
				t.Fatalf("state %s, flags %v, verdict %s", s.State, s.Flags, x.verdict(l.id))
			}
		})
	}
	for name, held := range map[string]bool{"nothing held": false, "Community held": true} {
		t.Run("10 minutes, "+name, func(t *testing.T) {
			x := newProvidedFixture(t)
			if held {
				x.at(time.Now().Add(-24 * time.Hour))
				x.own(lsLicence{plan: "community"})
				x.at(time.Now())
			}
			x.ls.with(func() { x.ls.now = time.Now })
			x.slow(10 * time.Minute)
			l := x.provided()
			claim := x.claimFor(l, "")
			if _, err := x.svc.RedeemProvidedClaim(x.ctx, claim); flowCode(err) != string(ProvidedClock) {
				t.Fatalf("redeem: %v", err)
			}
			if x.ls.count("/v1/release") != 0 || x.ls.status(l) != "active" || x.ls.spent(claim.Code) == held {
				t.Fatalf("%d releases, licence %s, code spent %v", x.ls.count("/v1/release"), x.ls.status(l), x.ls.spent(claim.Code))
			}
			x.svc.now = time.Now
			_, err := x.svc.RedeemProvidedClaim(x.ctx, x.claimFor(l, ""))
			x.must(err)
			x.inUse(l)
		})
	}
}

func TestNoTimeLeftUnderTheLockSparesTheCode(t *testing.T) {
	x := newProvidedFixture(t)
	claim := x.claimFor(x.provided(), "")
	ctx, cancel := context.WithTimeout(x.ctx, providedRedeemNeeds-time.Second)
	defer cancel()
	if _, err := x.svc.redeemProvided(ctx, claim); flowCode(err) != "license_server_unreachable" || x.ls.total() != 0 {
		t.Fatalf("redeem: %v, %d calls", err, x.ls.total())
	}
}

func TestAFailedReleaseOfTheOldLicenceChangesNothing(t *testing.T) {
	x := newProvidedFixture(t)
	x.own(lsLicence{plan: "community"})
	x.ls.refuse["/v1/release"] = lsRefusal{status: 503, code: "service_unavailable"}
	x.inUse(x.installed())
}

func TestProvidedLicencesNeedASingleContextServer(t *testing.T) {
	x := newProvidedFixture(t)
	claim := x.claimFor(x.provided(), "")
	x.svc.cfg.MultiContext = true
	ctx := hostctx.WithEntry(x.ctx, &hostctx.Entry{Host: "a.example.invalid", Status: "active"})
	if _, err := x.svc.RedeemProvidedClaim(ctx, claim); flowCode(err) != string(ProvidedManaged) {
		t.Fatalf("redeem in a context: %v", err)
	}
	x.svc.cfg.MultiContext, x.svc.cfg.Online = false, false
	if _, err := x.svc.RedeemProvidedClaim(x.ctx, claim); flowCode(err) != "license_online_disabled" {
		t.Fatalf("redeem with online calls off: %v", err)
	}
	if x.ls.total() != 0 {
		t.Fatalf("%d calls", x.ls.total())
	}
}

func TestInstallProofForAnAudience(t *testing.T) {
	x := newProvidedFixture(t)
	x.own(lsLicence{plan: "msp"})
	for audience, want := range map[string]string{ProofForPortal: "pmip1_patchmon-portal", ProofForFleet: "pmip1_patchmon-fleet"} {
		if got, err := x.svc.InstallProofFor(x.ctx, audience); err != nil || got != want {
			t.Fatalf("%s: %q, %v", audience, got, err)
		}
	}
	if got, err := x.svc.InstallProof(x.ctx); err != nil || got != "pmip1_patchmon-portal" {
		t.Fatalf("default audience: %q, %v", got, err)
	}
	x.ls.with(func() { x.ls.refuse["/v1/install-proofs"] = lsRefusal{status: 422, code: "validation_failed"} })
	var pe *ProofError
	if _, err := x.svc.InstallProofFor(x.ctx, ProofForFleet); !errors.As(err, &pe) || pe.Code != "validation_failed" {
		t.Fatalf("an older licence server: %v", err)
	}
}

func TestAServerWithoutAFleetMakesNoNewCall(t *testing.T) {
	x := newProvidedFixture(t)
	look := func() {
		x.verdict("")
		x.svc.Sweep(x.ctx, "")
		x.svc.View(x.ctx, true)
		if _, err := x.svc.Status(x.ctx); err != nil {
			t.Fatal(err)
		}
		x.must(x.svc.ReleaseProvided(x.ctx, ProvidedInstall{}))
	}
	look()
	if x.ls.total() != 0 {
		t.Fatalf("%d calls without a licence", x.ls.total())
	}
	x.own(lsLicence{plan: "pro"})
	look()
	if x.ls.total() != 1 || x.ls.count("/v1/activate") != 1 {
		t.Fatalf("%d calls, want the activation only", x.ls.total())
	}
}

func TestProvidedLicenceStatusAndNotice(t *testing.T) {
	x := newProvidedFixture(t)
	x.own(lsLicence{plan: "pro"})
	s, err := x.svc.Status(x.ctx)
	x.must(err)
	if s.ProvidedBy != nil || s.Actions["release"] != true {
		t.Fatalf("own licence: provided_by %v, actions %v", s.ProvidedBy, s.Actions)
	}
	x.must(x.st.Clear(x.ctx, ""))
	l := x.installed()
	s, err = x.svc.Status(x.ctx)
	x.must(err)
	if s.ProvidedBy == nil || *s.ProvidedBy != fleetMSP || s.Licence.Plan != ProvidedPlan || s.Actions["release"] != false || s.Actions["activate"] != true || s.Actions["refresh"] != true || s.Actions["trial"] != false {
		t.Fatalf("provided by %v, licence %+v, actions %v", s.ProvidedBy, s.Licence, s.Actions)
	}
	if b := x.svc.View(x.ctx, true).Banner; b != nil {
		t.Fatalf("banner on a working licence: %v", b)
	}
	graceEnds := s.Licence.GraceEnds
	end := graceEnds.Format("2 Jan 2006")
	for reason, what := range map[string]string{"suspended": "Your licence is suspended.", "revoked": "Your licence has been revoked."} {
		x.at(time.Now())
		x.ls.with(func() { l.status = reason })
		if err := x.svc.Refresh(x.ctx); flowCode(err) != "licence_inactive" {
			t.Fatal(err)
		}
		for now, want := range map[time.Time][2]string{
			time.Now():                 {"warning", what + " PRO features stay on until " + end + ". Contact Example MSP, who provides it, or apply your own licence."},
			graceEnds.Add(time.Minute): {"danger", what + " PRO features stopped on " + end + ". Contact Example MSP, who provides it, or apply your own licence."},
		} {
			x.at(now)
			if b := x.svc.View(x.ctx, true).Banner; b["level"] != want[0] || b["message"] != want[1] {
				t.Errorf("%s: %v, want %v", reason, b, want)
			}
			if b := x.svc.View(x.ctx, false).Banner; b != nil {
				t.Errorf("%s: shown without can_manage_license: %v", reason, b)
			}
		}
	}
	x.at(time.Now())
	x.ls.with(func() { l.status = "active" })
	x.must(x.svc.Refresh(x.ctx))
	if b := x.svc.View(x.ctx, true).Banner; b != nil {
		t.Fatalf("banner after the licence was resumed: %v", b)
	}
}

func TestOwnRefusedLicenceHasNoNewBanner(t *testing.T) {
	x := newProvidedFixture(t)
	x.refused("suspended")
	if b := x.svc.View(x.ctx, true).Banner; b != nil {
		t.Fatalf("banner %v", b)
	}
}

func TestAnUploadedFileDropsTheProvidedActivation(t *testing.T) {
	x := newProvidedFixture(t)
	x.installed()
	now := time.Now().UTC().Truncate(time.Second)
	p := payload([]string{"core", "macos"}, 30)
	p.InstallID, p.Mode, p.Issued, p.NotBefore = x.install, licfmt.ModeOffline, now, now
	p.Expires, p.TermEnd, p.LicenceID = now.Add(30*24*time.Hour), now.Add(30*24*time.Hour), "lic_0000000000000000000000ZZZZ"
	tok, err := licfmt.Sign("on-unit", p, x.ls.priv)
	x.must(err)
	x.must(x.svc.Upload(x.ctx, "", tok))
	if st := x.state(); st.Source != SourceFile || st.ActivationTokenEnc != "" || st.ActivationID != "" {
		t.Fatalf("state %+v", st)
	}
	if blocked, err := x.svc.ProofBlocked(x.ctx); err != nil || blocked != ProofOfflineLicence {
		t.Fatalf("proof blocked %q, %v", blocked, err)
	}
	if x.verdict("") != ProvidedOwn {
		t.Fatal("asks although a file was uploaded")
	}
}

func TestNewClaimSecret(t *testing.T) {
	a, hash := NewClaimSecret()
	b, _ := NewClaimSecret()
	if !reClaimSecret.MatchString(a) || len(hash) != 64 || a == b {
		t.Fatalf("secret of %d characters, hash %q", len(a), hash)
	}
}

func TestProvidedRequestIsFlat(t *testing.T) {
	raw, err := json.Marshal(providedClaimRequest{"c", "s", installDescriptor{InstallID: "i", Usage: &usageBody{}}})
	if err != nil || !strings.HasPrefix(string(raw), `{"code":"c","claim_secret":"s","install_id":"i",`) || !strings.Contains(string(raw), `"usage":{`) {
		t.Fatalf("%s, %v", raw, err)
	}
}
