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
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licensetest"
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
		{"clock behind, nothing held", store.LicenseState{Source: SourceNone, ClockHighWaterAt: mark(49 * time.Hour)}, Verified{State: StateUnlicensed}, ProvidedAsk},
		{"clock behind, own", store.LicenseState{Source: SourceOnline, Token: "x", ClockHighWaterAt: mark(49 * time.Hour)}, doc(own, "pro"), ProvidedClock},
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
				x.ls.Change = func(a map[string]any) { a["licence_key"] = key }
			}
			l := x.installed()
			x.inUse(l)
			st := x.state()
			if st.Source != SourceOnline || st.LicenceKeyEnc != "" || st.LicenceKeyHint != "" || st.NextRefreshAt == nil {
				t.Fatalf("state %+v", st)
			}
			body := x.ls.Redeems[0]
			if body["claim_secret"] != x.secret || body["install_id"] != x.install || body["usage"] == nil || body["install_fingerprint"] == "" || body["install"] != nil {
				t.Fatalf("request %v", body)
			}
			if x.svc.Has(x.ctx, "macos") != ModuleActive || x.svc.Has(x.ctx, "msp_clients") != ModuleAbsent {
				t.Fatalf("modules %v", x.svc.Entitlements(x.ctx).Modules)
			}
			if got := x.verdict(l.ID); got != ProvidedInstalled {
				t.Fatalf("asks again after installing: %q", got)
			}
			x.must(x.svc.Refresh(x.ctx))
			x.inUse(l)
			e := x.audit.last(t, "license.claimed")
			raw, _ := json.Marshal(e.Metadata)
			if !e.Success || e.Metadata["licence_id"] != l.ID || e.Metadata["provided"] != true {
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
		prepare  func(x *providedFixture) *licensetest.Licence
		released bool
	}{
		"community":        {func(x *providedFixture) *licensetest.Licence { return x.own(licensetest.Licence{Plan: "community"}) }, true},
		"provided earlier": {func(x *providedFixture) *licensetest.Licence { return x.installed() }, true},
		"own, revoked":     {func(x *providedFixture) *licensetest.Licence { return x.refused("revoked") }, true},
		"own, revoked but not told": {func(x *providedFixture) *licensetest.Licence {
			return x.lapsed(past, func(l *licensetest.Licence) { l.Status = "revoked" })
		}, true},
		"own, ended": {func(x *providedFixture) *licensetest.Licence {
			return x.lapsed(past, func(l *licensetest.Licence) { l.Term = past })
		}, true},
		"own, key and token replaced": {func(x *providedFixture) *licensetest.Licence {
			return x.lapsed(past, func(l *licensetest.Licence) { l.Token, l.Key = "", "" })
		}, false},
		"own, moved to another server": {func(x *providedFixture) *licensetest.Licence {
			return x.lapsed(past, func(l *licensetest.Licence) { l.Token, l.Install = "", uuid.NewString() })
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
			if got := slices.Contains(x.ls.Releases, old.ID); got != c.released {
				t.Fatalf("released %v, want the old one released: %v", x.ls.Releases, c.released)
			}
			if slices.Contains(x.ls.Releases, l.ID) {
				t.Fatal("the provided licence was released")
			}
		})
	}
}

// refused leaves a stored licence that the licence server refused to renew for reason.
func (x *providedFixture) refused(reason string) *licensetest.Licence {
	x.t.Helper()
	l := x.own(licensetest.Licence{Plan: "pro", Grace: 30})
	x.ls.With(func() { l.Status = reason })
	if err := x.svc.Refresh(x.ctx); flowCode(err) != "licence_inactive" {
		x.t.Fatalf("refresh of a %s licence: %v", reason, err)
	}
	return l
}

// lapsed leaves a licence of the client's own whose document and grace ran out while the server heard nothing about change.
func (x *providedFixture) lapsed(since time.Time, change func(*licensetest.Licence)) *licensetest.Licence {
	x.t.Helper()
	x.at(since.Add(-time.Hour))
	l := x.own(licensetest.Licence{Plan: "pro", Grace: 30, Term: since.Add(300 * 24 * time.Hour)})
	x.at(time.Now())
	x.ls.With(func() { change(l) })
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
		"paid":                 {func(x *providedFixture) { x.own(licensetest.Licence{Plan: "pro"}) }, ProvidedOwn, false},
		"suspended":            {func(x *providedFixture) { x.refused("suspended") }, ProvidedOwnSuspended, false},
		"running trial":        {func(x *providedFixture) { x.own(licensetest.Licence{Plan: "pro", Trial: true}) }, ProvidedOwn, false},
		"already installed":    {func(x *providedFixture) { x.installed() }, ProvidedInstalled, false},
		"lapsed but alive":     {func(x *providedFixture) { x.lapsed(past, func(*licensetest.Licence) {}) }, ProvidedOwn, true},
		"lapsed and suspended": {func(x *providedFixture) { x.lapsed(past, func(l *licensetest.Licence) { l.Status = "suspended" }) }, ProvidedOwnSuspended, true},
		"community, paid since": {func(x *providedFixture) {
			l := x.own(licensetest.Licence{Plan: "community"})
			x.ls.With(func() { l.Plan = "pro" })
		}, ProvidedOwn, true},
		"ended trial, paid since": {func(x *providedFixture) {
			x.at(past)
			l := x.own(licensetest.Licence{Plan: "pro", Trial: true, Term: past.Add(14 * 24 * time.Hour)})
			x.at(time.Now())
			x.ls.With(func() { l.Trial, l.Term = false, time.Now().Add(300*24*time.Hour) })
		}, ProvidedOwn, true},
		"clock behind": {func(x *providedFixture) {
			x.own(licensetest.Licence{Plan: "pro"})
			x.must(x.st.AdvanceClockHighWater(x.ctx, time.Now().UTC().Add(72*time.Hour)))
		}, ProvidedClock, false},
	} {
		t.Run(name, func(t *testing.T) {
			x := newProvidedFixture(t)
			c.prepare(x)
			id, state, redeems, releases := x.heldID(), x.held().State, x.ls.Count("/v1/claims/redeem"), x.ls.Count("/v1/release")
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
			if x.ls.Count("/v1/claims/redeem") != redeems || x.ls.Spent(claim.Code) || x.ls.Count("/v1/release") != releases {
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
	own := x.own(licensetest.Licence{Plan: "community"})
	claim := x.claimFor(x.provided(), "")
	for code, r := range map[string]licensetest.Refusal{
		"rate_limited":                {Status: 429, Code: "rate_limited", Retry: 60},
		"license_service_unavailable": {Status: 503, Code: "service_unavailable"},
		"license_server_unreachable":  {Status: 502},
	} {
		x.ls.With(func() { x.ls.Refuse["/v1/refresh"] = r })
		if _, err := x.svc.RedeemProvidedClaim(x.ctx, claim); flowCode(err) != code {
			t.Fatalf("%s: %v", code, err)
		}
	}
	if x.ls.Spent(claim.Code) || x.ls.Count("/v1/claims/redeem") != 0 || x.heldID() != own.ID {
		t.Fatal("the code was sent although the stored licence could not be checked")
	}
	x.ls.With(func() { delete(x.ls.Refuse, "/v1/refresh") })
	if _, err := x.svc.RedeemProvidedClaim(x.ctx, claim); err != nil {
		t.Fatal(err)
	}
}

func TestProvidedClaimRefusals(t *testing.T) {
	x := newProvidedFixture(t)
	community := x.own(licensetest.Licence{Plan: "community"})
	l := x.provided()
	portal := x.ls.Add(licensetest.Licence{Plan: "pro", Install: x.install})
	_, otherHash := NewClaimSecret()
	stolen := x.ls.Add(licensetest.Licence{Plan: ProvidedPlan, Install: x.install, SecretHash: otherHash})
	otherMember := x.claimFor(l, "")
	otherMember.Code = x.ls.Claim(l, uuid.NewString())
	expired := x.claimFor(l, "")
	x.ls.With(func() { x.ls.Claims[expired.Code].Expires = time.Now().Add(-time.Second) })
	used := x.claimFor(l, "")
	x.ls.With(func() { x.ls.Claims[used.Code].Used = true })
	malformed := x.claimFor(l, "")
	malformed.Secret = "pmcs1_short"
	suspended := x.ls.Add(licensetest.Licence{Plan: ProvidedPlan, Install: x.install, SecretHash: x.hash, Status: "suspended"})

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
	for code, r := range map[string]licensetest.Refusal{
		"rate_limited":                {Status: 429, Code: "rate_limited", Retry: 90},
		"license_service_unavailable": {Status: 503, Code: "service_unavailable"},
		"no_acceptable_key":           {Status: 422, Code: "unsupported_doc_version"},
		"licence_bound_elsewhere":     {Status: 409, Code: "licence_bound_elsewhere"},
		"license_server_unreachable":  {Status: 500},
	} {
		x.ls.With(func() { x.ls.Refuse["/v1/claims/redeem"] = r })
		if _, err := x.svc.RedeemProvidedClaim(x.ctx, x.claimFor(l, "")); flowCode(err) != code {
			t.Errorf("%s: %v", code, err)
		}
	}
	if x.heldID() != community.ID || x.ls.Count("/v1/release") != 0 || x.verdict("") != ProvidedAsk {
		t.Fatalf("holds %q after refusals, %d releases", x.heldID(), x.ls.Count("/v1/release"))
	}
	x.ls.With(func() { delete(x.ls.Refuse, "/v1/claims/redeem") })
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
			own := x.own(licensetest.Licence{Plan: "community"})
			l := x.provided()
			x.ls.With(func() {
				x.ls.Alter = func(p *licfmt.Payload) {
					if p.LicenceID == l.ID {
						alter(p)
					}
				}
			})
			if _, err := x.svc.RedeemProvidedClaim(x.ctx, x.claimFor(l, "")); flowCode(err) != "activation_document_rejected" {
				t.Fatalf("redeem: %v", err)
			}
			if x.heldID() != own.ID || !slices.Equal(x.ls.Releases, []string{l.ID}) {
				t.Fatalf("holds %q, released %v", x.heldID(), x.ls.Releases)
			}
		})
	}
}

func TestADocumentThatOnlyThisServerCannotUseIsNotReleased(t *testing.T) {
	for name, c := range map[string]struct {
		spoil func(x *providedFixture)
		cure  func(x *providedFixture)
	}{
		"clock 11 minutes slow": {func(x *providedFixture) { x.slow(11 * time.Minute) }, func(x *providedFixture) { x.svc.now = time.Now }},
		"offline licence":       {func(x *providedFixture) { x.offline = true }, func(x *providedFixture) { x.offline = false }},
		"no activation ID": {func(x *providedFixture) { x.ls.Change = func(a map[string]any) { delete(a, "activation_id") } },
			func(x *providedFixture) { x.ls.Change = nil }},
		"damaged document": {func(x *providedFixture) {
			x.ls.Change = func(a map[string]any) { a["licence"] = map[string]any{"token": "pmlic1.x.y.z"} }
		},
			func(x *providedFixture) { x.ls.Change = nil }},
		"no activation token": {func(x *providedFixture) { x.ls.Change = func(a map[string]any) { delete(a, "activation_token") } },
			func(x *providedFixture) { x.ls.Change = nil }},
		"lost answer": {func(x *providedFixture) { x.ls.Drop["/v1/claims/redeem"] = true },
			func(x *providedFixture) { delete(x.ls.Drop, "/v1/claims/redeem") }},
	} {
		t.Run(name, func(t *testing.T) {
			x := newProvidedFixture(t)
			l := x.provided()
			c.spoil(x)
			if _, err := x.svc.RedeemProvidedClaim(x.ctx, x.claimFor(l, "")); err == nil {
				t.Fatal("installed")
			}
			if x.state().Token != "" || x.ls.Count("/v1/release") != 0 || x.ls.StatusOf(l) != "active" {
				t.Fatalf("stored, released or ended: %s", x.ls.StatusOf(l))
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
	x.ls.With(func() { l.Token = "" })
	if err := x.svc.Refresh(x.ctx); err == nil {
		t.Fatal("renewed with a lost activation")
	}
	if got := x.verdict(l.ID); got != ProvidedAsk {
		t.Fatalf("verdict %q", got)
	}
	x.ls.After["/v1/claims/redeem"] = func() {
		x.must(x.st.RecordRefreshFailure(x.ctx, x.state().Revision, store.RefreshFailure{Error: "unreachable", CountFailure: true}))
	}
	if _, err := x.svc.RedeemProvidedClaim(x.ctx, x.claimFor(l, l.ID)); err != nil {
		t.Fatal(err)
	}
	x.inUse(l)
	if x.ls.Count("/v1/release") != 0 || x.verdict(l.ID) != ProvidedInstalled {
		t.Fatalf("%d releases, verdict %q", x.ls.Count("/v1/release"), x.verdict(l.ID))
	}
}

func TestARenewalAtTheSameMomentDoesNotEndTheProvidedLicence(t *testing.T) {
	x := newProvidedFixture(t)
	community := x.own(licensetest.Licence{Plan: "community"})
	l := x.provided()
	renewals := 0
	x.ls.After["/v1/claims/redeem"] = func() {
		x.must(x.svc.Refresh(x.ctx))
		renewals++
	}
	before := x.state().Revision
	if _, err := x.svc.RedeemProvidedClaim(x.ctx, x.claimFor(l, "")); err != nil {
		t.Fatal(err)
	}
	x.inUse(l)
	if renewals != 1 || x.state().Revision < before+3 || !slices.Equal(x.ls.Releases, []string{community.ID}) {
		t.Fatalf("%d renewals, released %v", renewals, x.ls.Releases)
	}
}

func TestRenewalsRacingWithAProvidedClaim(t *testing.T) {
	x := newProvidedFixture(t)
	community := x.own(licensetest.Licence{Plan: "community"})
	l := x.provided()
	claim := x.claimFor(l, "")
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			for {
				select {
				case <-stop:
					return
				case <-time.After(10 * time.Millisecond):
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
	if slices.Contains(x.ls.Releases, l.ID) || !slices.Contains(x.ls.Releases, community.ID) {
		t.Fatalf("released %v", x.ls.Releases)
	}
}

func TestAKeyAppliedAtTheSameMomentWins(t *testing.T) {
	x := newProvidedFixture(t)
	x.own(licensetest.Licence{Plan: "community"})
	l := x.provided()
	paid := x.ls.Add(licensetest.Licence{Plan: "pro"})
	x.ls.After["/v1/claims/redeem"] = func() { x.must(x.svc.Activate(x.ctx, "", paid.Key)) }
	if _, err := x.svc.RedeemProvidedClaim(x.ctx, x.claimFor(l, "")); flowCode(err) != string(ProvidedOwn) {
		t.Fatalf("redeem: %v", err)
	}
	x.inUse(paid)
	if x.ls.StatusOf(l) != "revoked" || slices.Contains(x.ls.Releases, paid.ID) {
		t.Fatalf("provided licence %s, released %v", x.ls.StatusOf(l), x.ls.Releases)
	}
}

func TestKeysRacingWithAProvidedClaim(t *testing.T) {
	x := newProvidedFixture(t)
	for i := range 12 {
		x.must(x.st.Clear(x.ctx, ""))
		x.own(licensetest.Licence{Plan: "community"})
		l := x.provided()
		paid := x.ls.Add(licensetest.Licence{Plan: "pro"})
		claim := x.claimFor(l, "")
		var wg sync.WaitGroup
		wg.Go(func() {
			time.Sleep(time.Duration(i) * 2 * time.Millisecond)
			if err := x.svc.Activate(x.ctx, "", paid.Key); err != nil {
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
			x.ls.After["/v1/claims/redeem"] = func() {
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
			if x.state().Token != "" || x.ls.StatusOf(l) != "revoked" {
				t.Fatalf("a licence is left behind: %q, %s", x.heldID(), x.ls.StatusOf(l))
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
	if x.ls.Total() != 0 {
		t.Fatalf("%d calls to the licence server", x.ls.Total())
	}
}

func TestReleaseProvided(t *testing.T) {
	t.Run("ends it and takes it off", func(t *testing.T) {
		x := newProvidedFixture(t)
		l := x.installed()
		in := x.noted
		x.must(x.leave())
		if st := x.state(); st.Source != SourceNone || st.ActivationTokenEnc != "" || x.ls.StatusOf(l) != "revoked" || x.svc.Has(x.ctx, "macos") != ModuleAbsent {
			t.Fatalf("state %+v, licence %s", st, x.ls.StatusOf(l))
		}
		if e := x.audit.last(t, "license.released"); !e.Success || e.Metadata["licence_id"] != l.ID {
			t.Fatalf("audit %+v", e)
		}
		calls := x.ls.Total()
		x.must(x.svc.ReleaseProvided(x.ctx, in))
		if x.ls.Total() != calls {
			t.Fatal("released twice")
		}
	})
	for name, down := range map[string]func(x *providedFixture){
		"licence server answers 503": func(x *providedFixture) {
			x.ls.Refuse["/v1/release"] = licensetest.Refusal{Status: 503, Code: "service_unavailable"}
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
			l := x.own(licensetest.Licence{Plan: plan})
			x.must(x.svc.ReleaseProvided(x.ctx, ProvidedInstall{LicenceID: l.ID, ActivationID: x.state().ActivationID}))
			x.inUse(l)
		}
		if x.ls.Count("/v1/release") != 0 {
			t.Fatal("something was released")
		}
	})
	t.Run("a renewal at the same moment", func(t *testing.T) {
		x := newProvidedFixture(t)
		x.installed()
		tok := x.state()
		x.ls.After["/v1/release"] = func() {
			doc := store.StoredDocument{Token: tok.Token, IssuedAt: time.Now().UTC(), NextRefreshAt: tok.NextRefreshAt}
			x.must(x.st.StoreRefreshed(x.ctx, tok.Revision, doc))
		}
		x.must(x.leave())
		if x.state().Token != "" || x.ls.Count("/v1/release") != 1 {
			t.Fatalf("token kept or %d releases", x.ls.Count("/v1/release"))
		}
	})
	t.Run("a key applied at the same moment stays", func(t *testing.T) {
		x := newProvidedFixture(t)
		l := x.installed()
		paid := x.ls.Add(licensetest.Licence{Plan: "pro"})
		x.ls.After["/v1/release"] = func() { x.must(x.svc.Activate(x.ctx, "", paid.Key)) }
		x.must(x.leave())
		x.inUse(paid)
		if x.ls.StatusOf(l) != "revoked" {
			t.Fatalf("provided licence %s", x.ls.StatusOf(l))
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
	x.must(x.svc.ReleaseProvided(x.ctx, ProvidedInstall{LicenceID: first.ID, ActivationID: x.noted.ActivationID}))
	x.inUse(second)
	x.must(x.svc.ReleaseProvided(x.ctx, x.noted))
	if x.state().Token != "" || x.ls.StatusOf(second) != "revoked" {
		t.Fatalf("the last install stayed: %q", x.heldID())
	}
}

func (x *providedFixture) slow(by time.Duration) {
	x.svc.now = func() time.Time { return time.Now().Add(-by) }
	x.svc.EvictHost("")
}

func TestProvidedLicenceOnASlowClock(t *testing.T) {
	for _, by := range []time.Duration{2 * time.Second, 4 * time.Minute, 9 * time.Minute} {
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
			if s.State != StateActive || len(s.Flags) != 0 || x.verdict(l.ID) != ProvidedInstalled || x.svc.View(x.ctx, true).Banner != nil {
				t.Fatalf("state %s, flags %v, verdict %s", s.State, s.Flags, x.verdict(l.ID))
			}
		})
	}
	for name, held := range map[string]bool{"nothing held": false, "Community held": true} {
		t.Run("11 minutes, "+name, func(t *testing.T) {
			x := newProvidedFixture(t)
			if held {
				x.at(time.Now().Add(-24 * time.Hour))
				x.own(licensetest.Licence{Plan: "community"})
				x.at(time.Now())
			}
			x.ls.With(func() { x.ls.Now = time.Now })
			x.slow(11 * time.Minute)
			l := x.provided()
			claim := x.claimFor(l, "")
			if _, err := x.svc.RedeemProvidedClaim(x.ctx, claim); flowCode(err) != string(ProvidedClock) {
				t.Fatalf("redeem: %v", err)
			}
			if x.ls.Count("/v1/release") != 0 || x.ls.StatusOf(l) != "active" || x.ls.Spent(claim.Code) == held {
				t.Fatalf("%d releases, licence %s, code spent %v", x.ls.Count("/v1/release"), x.ls.StatusOf(l), x.ls.Spent(claim.Code))
			}
			x.svc.now = time.Now
			_, err := x.svc.RedeemProvidedClaim(x.ctx, x.claimFor(l, ""))
			x.must(err)
			x.inUse(l)
		})
	}
}

func TestAProvidedLicenceCorrectsAClockMarkInTheFuture(t *testing.T) {
	x := newProvidedFixture(t)
	x.must(x.st.AdvanceClockHighWater(x.ctx, time.Now().UTC().AddDate(10, 0, 0)))
	if got := x.verdict(""); got != ProvidedAsk {
		t.Fatalf("verdict %q, want %q", got, ProvidedAsk)
	}
	l := x.provided()
	_, err := x.svc.RedeemProvidedClaim(x.ctx, x.claimFor(l, ""))
	x.must(err)
	x.inUse(l)
	if mark := x.state().ClockHighWaterAt; mark == nil || time.Until(*mark) > 5*time.Minute {
		t.Fatalf("clock mark %v is still in the future", mark)
	}
}

func TestNoTimeLeftUnderTheLockSparesTheCode(t *testing.T) {
	x := newProvidedFixture(t)
	claim := x.claimFor(x.provided(), "")
	ctx, cancel := context.WithTimeout(x.ctx, providedRedeemNeeds-time.Second)
	defer cancel()
	if _, err := x.svc.redeemProvided(ctx, claim); flowCode(err) != "license_server_unreachable" || x.ls.Total() != 0 {
		t.Fatalf("redeem: %v, %d calls", err, x.ls.Total())
	}
}

func TestAFailedReleaseOfTheOldLicenceChangesNothing(t *testing.T) {
	x := newProvidedFixture(t)
	x.own(licensetest.Licence{Plan: "community"})
	x.ls.Refuse["/v1/release"] = licensetest.Refusal{Status: 503, Code: "service_unavailable"}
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
	if x.ls.Total() != 0 {
		t.Fatalf("%d calls", x.ls.Total())
	}
}

func TestInstallProofForAnAudience(t *testing.T) {
	x := newProvidedFixture(t)
	l := x.own(licensetest.Licence{Plan: "msp"})
	for audience, proof := range map[string]func(context.Context) (string, error){
		"patchmon-portal": x.svc.InstallProof,
		"patchmon-fleet":  func(ctx context.Context) (string, error) { return x.svc.InstallProofFor(ctx, ProofForFleet) },
	} {
		got, err := proof(x.ctx)
		x.must(err)
		for _, other := range []string{"patchmon-portal", "patchmon-fleet"} {
			if other != audience && x.ls.RedeemProof(got, other) != nil {
				t.Fatalf("a proof for %s works for %s", audience, other)
			}
		}
		if x.ls.RedeemProof(got, audience) != l {
			t.Fatalf("no proof for %s", audience)
		}
	}
	x.ls.With(func() {
		x.ls.Refuse["/v1/install-proofs"] = licensetest.Refusal{Status: 422, Code: "validation_failed"}
	})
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
	if x.ls.Total() != 0 {
		t.Fatalf("%d calls without a licence", x.ls.Total())
	}
	x.own(licensetest.Licence{Plan: "pro"})
	look()
	if x.ls.Total() != 1 || x.ls.Count("/v1/activate") != 1 {
		t.Fatalf("%d calls, want the activation only", x.ls.Total())
	}
}

func TestProvidedLicenceStatusAndNotice(t *testing.T) {
	inFleetOf(t, func() (*FleetHome, error) { return &FleetHome{}, nil })
	x := newProvidedFixture(t)
	x.own(licensetest.Licence{Plan: "pro"})
	s, err := x.svc.Status(x.ctx)
	x.must(err)
	if s.ProvidedBy != nil || s.Actions["release"] != true {
		t.Fatalf("own licence: provided_by %v, actions %v", s.ProvidedBy, s.Actions)
	}
	x.must(x.st.Clear(x.ctx, ""))
	l := x.installed()
	s, err = x.svc.Status(x.ctx)
	x.must(err)
	if s.ProvidedBy == nil || *s.ProvidedBy != licensetest.Customer || s.Licence.Plan != ProvidedPlan || s.Actions["release"] != false || s.Actions["activate"] != true || s.Actions["refresh"] != true || s.Actions["trial"] != false {
		t.Fatalf("provided by %v, licence %+v, actions %v", s.ProvidedBy, s.Licence, s.Actions)
	}
	if b := x.svc.View(x.ctx, true).Banner; b != nil {
		t.Fatalf("banner on a working licence: %v", b)
	}
	graceEnds := s.Licence.GraceEnds
	end := graceEnds.Format("2 Jan 2006")
	for reason, what := range map[string]string{"suspended": "Your licence is suspended.", "revoked": "Your licence has been revoked."} {
		x.at(time.Now())
		x.ls.With(func() { l.Status = reason })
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
	x.ls.With(func() { l.Status = "active" })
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
	tok, err := x.sign(p)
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

func TestEntitlementsSayThatALicenceIsProvidedInEveryState(t *testing.T) {
	x := newProvidedFixture(t)
	view := func() (EntitlementsView, map[string]any, string) {
		t.Helper()
		x.svc.EvictHost("")
		v := x.svc.View(x.ctx, false)
		raw, err := json.Marshal(v)
		x.must(err)
		var body map[string]any
		x.must(json.Unmarshal(raw, &body))
		return v, body, string(raw)
	}
	without := func(name string) {
		t.Helper()
		if _, body, raw := view(); strings.Contains(raw, `"provided"`) {
			t.Errorf("%s: %v", name, body["provided"])
		}
	}
	without("no licence")
	own := x.own(licensetest.Licence{Plan: "pro", Grace: 14})
	without("an ordinary licence")
	x.at(time.Now().Add(60 * 24 * time.Hour))
	without("an ordinary licence that ended")
	x.at(time.Now())
	x.must(x.st.Clear(x.ctx, ""))
	x.ls.With(func() { own.Token = "" })

	l := x.installed()
	in := func(state State, plan any) {
		t.Helper()
		v, body, raw := view()
		if v.State != state || body["provided"] != true || body["plan"] != plan {
			t.Errorf("%s: %s", state, raw)
		}
		for _, private := range []string{licensetest.Customer, "suspended", "revoked", l.ID} {
			if strings.Contains(raw, private) {
				t.Errorf("%s: %q is sent without can_manage_license", state, private)
			}
		}
	}
	in(StateActive, ProvidedPlan)
	for _, reason := range []string{"suspended", "revoked"} {
		x.ls.With(func() { l.Status = reason })
		if err := x.svc.Refresh(x.ctx); flowCode(err) != "licence_inactive" {
			t.Fatal(err)
		}
		in(StateActive, ProvidedPlan)
	}
	x.at(time.Now().Add(32 * 24 * time.Hour))
	in(StateGrace, ProvidedPlan)
	x.at(time.Now().Add(60 * 24 * time.Hour))
	in(StateReadOnly, nil)
}

func TestALicenceIsNotJudgedWhenItsRenewalWasNotStored(t *testing.T) {
	past := time.Now().Add(-90 * 24 * time.Hour)
	lapsed := func(change func(*licensetest.Licence)) func(x *providedFixture) *licensetest.Licence {
		return func(x *providedFixture) *licensetest.Licence { return x.lapsed(past, change) }
	}
	for name, c := range map[string]struct {
		prepare func(x *providedFixture) *licensetest.Licence
		path    string
		next    ProvidedVerdict
	}{
		"paid, lapsed here":          {lapsed(func(*licensetest.Licence) {}), "/v1/refresh", ProvidedOwn},
		"suspended":                  {lapsed(func(l *licensetest.Licence) { l.Status = "suspended" }), "/v1/refresh", ProvidedOwnSuspended},
		"suspended, activation gone": {lapsed(func(l *licensetest.Licence) { l.Status, l.Token = "suspended", "" }), "/v1/activate", ProvidedOwnSuspended},
		"paid, activation gone":      {lapsed(func(l *licensetest.Licence) { l.Token = "" }), "/v1/activate", ProvidedOwn},
		"Community, paid since": {func(x *providedFixture) *licensetest.Licence {
			l := x.own(licensetest.Licence{Plan: "community"})
			x.ls.With(func() { l.Plan = "pro" })
			return l
		}, "/v1/refresh", ProvidedOwn},
	} {
		t.Run(name, func(t *testing.T) {
			x := newProvidedFixture(t)
			own := c.prepare(x)
			claim := x.claimFor(x.provided(), "")
			x.ls.With(func() {
				x.ls.After[c.path] = func() {
					x.must(x.st.RecordRefreshFailure(x.ctx, x.state().Revision, store.RefreshFailure{Error: "unreachable", CountFailure: true, NextRefreshAt: time.Now().Add(time.Hour)}))
				}
			})
			if _, err := x.svc.RedeemProvidedClaim(x.ctx, claim); flowCode(err) != "license_state_changed" || x.ls.Spent(claim.Code) || x.heldID() != own.ID || len(x.ls.Releases) != 0 {
				t.Fatalf("redeem: %v, code spent %v, holds %q, released %v", err, x.ls.Spent(claim.Code), x.heldID(), x.ls.Releases)
			}
			x.ls.With(func() { delete(x.ls.After, c.path) })
			if _, err := x.svc.RedeemProvidedClaim(x.ctx, claim); flowCode(err) != string(c.next) || x.ls.Spent(claim.Code) || x.heldID() != own.ID || x.state().LicenceKeyEnc == "" {
				t.Fatalf("the next try: %v, code spent %v, holds %q", err, x.ls.Spent(claim.Code), x.heldID())
			}
		})
	}
}

func TestALicenceAliveAtTheServiceIsNotDeadWhenItsActivationIsGone(t *testing.T) {
	for name, c := range map[string]struct {
		refusal licensetest.Refusal
		stored  string
		first   string
	}{
		"now a file licence":     {licensetest.Refusal{Status: 403, Code: "licence_inactive", Reason: "offline_licence"}, "licence_inactive:offline_licence", string(ProvidedOwn)},
		"a reason not known yet": {licensetest.Refusal{Status: 403, Code: "licence_inactive", Reason: "added_later"}, "licence_inactive:unknown", string(ProvidedOwn)},
		"needs a newer PatchMon": {licensetest.Refusal{Status: 422, Code: "no_acceptable_key"}, renewalUpgradeRequired, "no_acceptable_key"},
	} {
		t.Run(name, func(t *testing.T) {
			x := newProvidedFixture(t)
			own := x.lapsed(time.Now().Add(-90*24*time.Hour), func(l *licensetest.Licence) { l.Token = "" })
			x.ls.With(func() { x.ls.Refuse["/v1/activate"] = c.refusal })
			before, claim := x.state(), x.claimFor(x.provided(), "")
			for _, want := range []string{c.first, string(ProvidedOwn)} {
				if _, err := x.svc.RedeemProvidedClaim(x.ctx, claim); flowCode(err) != want || x.ls.Spent(claim.Code) || x.heldID() != own.ID {
					t.Fatalf("redeem: %v, want %s, code spent %v, holds %q", err, want, x.ls.Spent(claim.Code), x.heldID())
				}
			}
			after := x.state()
			if after.LastRefreshError != c.stored || !after.NextRefreshAt.Equal(*before.NextRefreshAt) || after.RefreshFailures != before.RefreshFailures || after.RefreshBlockedReason != "" {
				t.Fatalf("before %+v, after %+v", before, after)
			}
			_ = x.svc.Refresh(x.ctx)
			if again := x.state(); again.Revision != after.Revision {
				t.Fatalf("the same answer was stored again: revision %d, then %d", after.Revision, again.Revision)
			}
		})
	}
}

func TestAnUnclearAnswerToAReactivationKeepsTheSuspension(t *testing.T) {
	x := newProvidedFixture(t)
	x.refused("suspended")
	x.ls.With(func() {
		x.ls.Refuse["/v1/refresh"] = licensetest.Refusal{Status: 401, Code: "activation_unknown"}
		x.ls.Refuse["/v1/activate"] = licensetest.Refusal{Status: 403, Code: "licence_inactive", Reason: "added_later"}
	})
	if err := x.svc.Refresh(x.ctx); flowCode(err) != "licence_inactive" {
		t.Fatalf("refresh: %v", err)
	}
	if got := x.state().LastRefreshError; got != "refused_renewal=suspended;licence_inactive:unknown" || x.verdict("") != ProvidedOwnSuspended {
		t.Fatalf("stored %q, verdict %s", got, x.verdict(""))
	}
}

func inFleetOf(t *testing.T, home func() (*FleetHome, error)) {
	t.Helper()
	RegisterFleet(Fleet{Home: func(context.Context, *database.DB) (*FleetHome, error) { return home() }})
	t.Cleanup(func() { RegisterFleet(Fleet{}) })
}

func TestAnMSPLooksAfterAServerThatHasNothingOfItsOwn(t *testing.T) {
	name := "Northbridge IT"
	home, broken, asked := &FleetHome{Host: "home.example.test", Name: &name}, error(nil), 0
	inFleetOf(t, func() (*FleetHome, error) { asked++; return home, broken })
	past := time.Now().Add(-90 * 24 * time.Hour)
	ended := func(l licensetest.Licence) func(x *providedFixture) {
		return func(x *providedFixture) {
			x.at(past)
			l.Grace, l.Term = 30, past.Add(24*time.Hour)
			x.own(l)
			x.at(time.Now())
			if v := x.held(); v.State != StateReadOnly {
				x.t.Fatalf("the licence did not end: %s", v.State)
			}
		}
	}
	own := func(l licensetest.Licence) func(x *providedFixture) { return func(x *providedFixture) { x.own(l) } }
	for name, c := range map[string]struct {
		prepare func(x *providedFixture)
		managed bool
	}{
		"no licence":                      {func(*providedFixture) {}, true},
		"provided":                        {func(x *providedFixture) { x.installed() }, true},
		"provided, ended":                 {func(x *providedFixture) { x.installed(); x.at(time.Now().Add(400 * 24 * time.Hour)) }, true},
		"trial that ended":                {ended(licensetest.Licence{Plan: "pro", Trial: true}), true},
		"Community Registered that ended": {ended(licensetest.Licence{Plan: "community"}), true},
		"paid":                            {own(licensetest.Licence{Plan: "pro"}), false},
		"Community Registered":            {own(licensetest.Licence{Plan: "community"}), false},
		"running trial":                   {own(licensetest.Licence{Plan: "pro", Trial: true}), false},
		"paid that ended":                 {ended(licensetest.Licence{Plan: "pro"}), false},
		"Community Registered, clock back": {func(x *providedFixture) {
			x.own(licensetest.Licence{Plan: "community"})
			x.at(time.Now().Add(-72 * time.Hour))
			if v := x.held(); v.Reason != ReasonClockRollback {
				x.t.Fatalf("the clock is fine: %s %s", v.State, v.Reason)
			}
		}, false},
		"not readable": {func(x *providedFixture) {
			x.own(licensetest.Licence{Plan: "community"})
			exec(x.t, x.d, `UPDATE license_state SET revision = revision + 1, token = 'PMLIC1.damaged.damaged'`)
			x.at(time.Now())
			if v := x.held(); v.State != StateInvalid {
				x.t.Fatalf("the licence can be read: %s", v.State)
			}
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			x := newProvidedFixture(t)
			c.prepare(x)
			if got := x.svc.View(x.ctx, false).ManagedBy; (got == home) != c.managed || (got != nil) != c.managed {
				t.Fatalf("managed by %+v, want %v", got, c.managed)
			}
		})
	}

	x := newProvidedFixture(t)
	home = nil
	if got := x.svc.View(x.ctx, true).ManagedBy; got != nil {
		t.Fatalf("outside a fleet: %+v", got)
	}
	home, broken = &FleetHome{Host: "home.example.test"}, errors.New("database")
	if got := x.svc.View(x.ctx, true).ManagedBy; got != nil {
		t.Fatalf("the fleet could not be read: %+v", got)
	}
	broken, asked = nil, 0
	for _, cfg := range []Config{{MultiContext: true}, {AdminMode: true}} {
		x.svc.cfg = cfg
		if got := x.svc.View(x.ctx, true).ManagedBy; got != nil || asked != 0 {
			t.Fatalf("%+v: %+v, asked %d times", cfg, got, asked)
		}
	}
}

func TestAProvidedLicenceIsReleasedByLeavingItsFleet(t *testing.T) {
	inFleet, broken := true, error(nil)
	inFleetOf(t, func() (*FleetHome, error) {
		if inFleet {
			return &FleetHome{}, broken
		}
		return nil, broken
	})
	for _, localOnly := range []bool{false, true} {
		x := newProvidedFixture(t)
		offered := func() any {
			s, err := x.svc.Status(x.ctx)
			x.must(err)
			return s.Actions["release"]
		}
		l := x.installed()
		inFleet = true
		if err := x.svc.Release(x.ctx, "", localOnly); flowCode(err) != "leave_fleet_instead" || offered() != false {
			t.Fatalf("in the fleet, local only %v: %v, offered %v", localOnly, err, offered())
		}
		x.inUse(l)
		inFleet, broken = false, errors.New("database")
		if err := x.svc.Release(x.ctx, "", localOnly); err == nil {
			t.Fatal("released without knowing about the fleet")
		}
		x.inUse(l)
		broken = nil
		if offered() != true {
			t.Fatal("not offered without a fleet")
		}
		if err := x.svc.Release(x.ctx, "", localOnly); err != nil || x.state().Token != "" || x.ls.Count("/v1/release") != 0 || x.ls.StatusOf(l) != "active" {
			t.Fatalf("without a fleet, local only %v: %v, %d releases, licence %s", localOnly, err, x.ls.Count("/v1/release"), x.ls.StatusOf(l))
		}
		inFleet = true
		own := x.own(licensetest.Licence{Plan: "pro"})
		if err := x.svc.Release(x.ctx, "", localOnly); err != nil || x.state().Token != "" || (own.Install == "") == localOnly {
			t.Fatalf("a licence of its own, local only %v: %v, bound to %q", localOnly, err, own.Install)
		}
	}
}

func TestALicenceWithoutAKeyIsDeadWhenItsActivationIsGone(t *testing.T) {
	x := newProvidedFixture(t)
	x.lapsed(time.Now().Add(-90*24*time.Hour), func(l *licensetest.Licence) { l.Token = "" })
	exec(t, x.d, `UPDATE license_state SET licence_key_enc = NULL, licence_key_hint = NULL`)
	l := x.provided()
	if _, err := x.svc.RedeemProvidedClaim(x.ctx, x.claimFor(l, "")); err != nil {
		t.Fatal(err)
	}
	x.inUse(l)
}

func TestARenewalOfAProvidedLicenceOnASlowClock(t *testing.T) {
	x := newProvidedFixture(t)
	x.at(time.Now().Add(-24 * time.Hour))
	l := x.installed()
	x.at(time.Now())
	x.slow(11 * time.Minute)
	if err := x.svc.Refresh(x.ctx); flowCode(err) != "activation_document_rejected" {
		t.Fatalf("renewal: %v", err)
	}
	s, err := x.svc.Status(x.ctx)
	x.must(err)
	if s.Online["last_error"] != "clock_slow" || s.State != StateActive || s.ProvidedBy == nil {
		t.Fatalf("last_error %v, state %s", s.Online["last_error"], s.State)
	}
	claim := x.claimFor(l, l.ID)
	if _, err := x.svc.RedeemProvidedClaim(x.ctx, claim); x.verdict(l.ID) != ProvidedInstalled || flowCode(err) != string(ProvidedInstalled) {
		t.Fatalf("asks for a second licence: %q, %v", x.verdict(l.ID), err)
	}
	x.inUse(l)
	if x.ls.Count("/v1/release") != 0 || x.ls.Count("/v1/claims/redeem") != 1 {
		t.Fatalf("%d releases, %d claims", x.ls.Count("/v1/release"), x.ls.Count("/v1/claims/redeem"))
	}
	x.at(time.Now())
	x.must(x.svc.Refresh(x.ctx))
	s, err = x.svc.Status(x.ctx)
	x.must(err)
	if s.Online["last_error"] != nil {
		t.Fatalf("after the clock was corrected: %v", s.Online["last_error"])
	}
	x.inUse(l)
}
