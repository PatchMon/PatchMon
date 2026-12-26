package fleet

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licensetest"
)

func TestProvidedLicenceFromJoinToRenewal(t *testing.T) {
	p := newProvidedWorld(t)
	home, homeLicence := p.home()
	client := p.node("client")
	id, code := home.addProvided("Harbour Dental", false)

	if out := client.must(200, "POST", "/fleet-membership/lookup", map[string]string{"code": code}); out.json["licence_included"] != true {
		t.Fatalf("lookup: %s", out.body)
	}
	client.mustJoin(code)
	if got := client.memberLicence(); got != "on_its_way <nil>" {
		t.Fatalf("after the join: %s", got)
	}
	client.report()
	home.sync()
	if home.licence(id) != nil || p.portal.count() != 1 || len(p.portal.last()["members"].([]any)) != 0 {
		t.Fatalf("a member nobody confirmed was sent on: %v", p.portal.last())
	}
	home.confirm(id)
	home.wantLicenceState(id, licenceQueued, nil)
	home.sync()
	home.wantLicenceState(id, licenceIssued, nil)
	if client.heldLicence() != "" {
		t.Fatal("a licence before a claim")
	}
	client.report()
	home.sync()
	client.report()

	membership := home.membershipID(id)
	row := p.portal.row(membership)
	if client.heldLicence() != row.licence.ID || client.memberLicence() != "installed <nil>" || client.lic.Has(t.Context(), "msp") != license.ModuleAbsent {
		t.Fatalf("held %q, want %q", client.heldLicence(), row.licence.ID)
	}
	client.report()
	v := home.wantStatus(id, statusOK)
	if v.get("client.member.summary.licence.owner") != ownerProvided || v.get("client.member.summary.licence.state") != "active" ||
		v.get("client.reference") != strings.ToUpper(membership[:8]) || v.get("client.provide_licence") != true {
		t.Fatalf("on the home: %s", v.body)
	}
	calls := p.portal.count()
	for range 3 {
		client.report()
		home.sync()
	}
	if p.portal.count() != calls || row.claims != 1 || p.ls.Count("/v1/claims/redeem") != 1 {
		t.Fatalf("%d calls after everything was done, %d claims", p.portal.count()-calls, row.claims)
	}
	if err := client.lic.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	for event, want := range map[string]int{auditLicenceRequested: 1, auditLicenceIssued: 1, auditLicenceHandedOver: 1, auditLicenceEnded: 0, auditLicenceWaiting: 0} {
		if n := home.audits(event); n != want {
			t.Errorf("%s: %d, want %d", event, n, want)
		}
	}
	if p.ls.StatusOf(homeLicence) != "active" {
		t.Fatal("the home's licence changed")
	}
}

func TestNothingSecretAndNoClientNameLeavesTheHome(t *testing.T) {
	p := newProvidedWorld(t)
	home, _ := p.home()
	client := p.node("client")
	p.provideTo(home, client, "Harbour Dental")
	hash, _ := client.request1()
	for _, b := range p.portal.bodies {
		if strings.Contains(b, "Harbour") || strings.Contains(b, "Dental") {
			t.Fatalf("the client's name was sent: %s", b)
		}
		if strings.Contains(b, `"want":"licence"`) && !strings.Contains(b, `"label":null`) {
			t.Fatalf("no empty label: %s", b)
		}
	}
	code, _ := p.ls.Redeems[0]["code"].(string)
	secret, _ := p.ls.Redeems[0]["claim_secret"].(string)
	for name, n := range map[string]*node{"home": home, "client": client} {
		var all string
		n.scan(`SELECT COALESCE(string_agg(details, ' '), '') FROM audit_logs`, nil, &all)
		for what, text := range map[string]string{"code": code, "secret": secret, "hash": hash} {
			if strings.Contains(all, text) || strings.Contains(logs.String(), text) {
				t.Errorf("%s: the %s is in the audit log or the log", name, what)
			}
		}
	}
	var stored string
	home.scan(`SELECT string_agg(l::text, ' ') FROM msp_fleet_licences l`, nil, &stored)
	if strings.Contains(stored, code) || strings.Contains(stored, secret) {
		t.Error("the home keeps the code or knows the secret")
	}
	client.scan(`SELECT string_agg(l::text, ' ') FROM msp_fleet_licence_requests l`, nil, &stored)
	if strings.Contains(stored, secret) {
		t.Error("the secret is stored in the clear")
	}
}

func TestAClaimIsGivenOutOnce(t *testing.T) {
	p := newProvidedWorld(t)
	home, _ := p.home()
	client := p.node("client")
	id, code := home.addProvided("Harbour Dental", true)
	client.mustJoin(code)
	client.report()
	home.sync()
	seen := home.loseAnswers(reportPath, 1)
	client.report()
	if seen.Load() != 1 || home.count(`SELECT COUNT(*) FROM msp_fleet_licences WHERE claim_code IS NOT NULL`) != 0 || home.audits(auditLicenceHandedOver) != 1 {
		t.Fatalf("the code was not given out with the lost answer: %d", seen.Load())
	}
	client.report()
	if client.heldLicence() != "" || p.ls.Count("/v1/claims/redeem") != 0 {
		t.Fatal("a repeated report got the code again")
	}
	client.report()
	home.sync()
	client.report()
	if client.memberLicence() != "installed <nil>" || p.portal.row(home.membershipID(id)).claims != 2 {
		t.Fatalf("after the lost answer: %s, %d claims", client.memberLicence(), p.portal.row(home.membershipID(id)).claims)
	}
}

func TestAnOldClaimIsNotGivenOut(t *testing.T) {
	p := newProvidedWorld(t)
	home, _ := p.home()
	client := p.node("client")
	_, code := home.addProvided("Harbour Dental", true)
	client.mustJoin(code)
	client.report()
	home.sync()
	advance(t, claimKept+time.Second)
	client.report()
	if home.audits(auditLicenceHandedOver) != 0 {
		t.Fatal("an old code was given out")
	}
	home.sync()
	client.report()
	if client.memberLicence() != "installed <nil>" {
		t.Fatal(client.memberLicence())
	}
}

func TestPausedAndUnconfirmedMembersGetNoClaim(t *testing.T) {
	p := newProvidedWorld(t)
	home, _ := p.home()
	client := p.node("client")
	id, code := home.addProvided("Harbour Dental", false)
	client.mustJoin(code)
	client.report()
	home.sync()
	if n := home.count(`SELECT COUNT(*) FROM msp_fleet_licences`); n != 0 {
		t.Fatalf("%d licences before anybody confirmed", n)
	}
	home.confirm(id)
	client.report()
	home.exec(`UPDATE msp_fleet_members SET paused_at = NOW(), paused_ip = '192.0.2.1'`)
	home.sync()
	if m := p.portal.last()["members"].([]any)[0].(map[string]any); m["claim"] != false {
		t.Fatalf("a claim was fetched for a paused member: %v", m)
	}
	home.exec(`UPDATE msp_fleet_licences SET claim_code = $1, claim_received_at = NOW()`, randomText(secretBytes))
	client.report()
	if p.ls.Count("/v1/claims/redeem") != 0 || home.audits(auditLicenceHandedOver) != 0 {
		t.Fatal("a paused member got a claim")
	}
}

func TestTheClientsOwnLicenceStaysAndEndsTheProvidedOne(t *testing.T) {
	p := newProvidedWorld(t)
	home, _ := p.home()
	client := p.node("client")
	own := p.activate(client, licensetest.Licence{Plan: "pro", Grace: 30})
	id, code := home.addProvided("Harbour Dental", true)
	client.mustJoin(code)
	client.report()
	home.sync()
	client.report()
	if client.memberLicence() != "own <nil>" || home.licence(id) != nil || client.heldLicence() != own.ID {
		t.Fatalf("with a licence of its own: %s, %v", client.memberLicence(), home.licence(id))
	}

	other := p.node("other")
	id2 := p.provideTo(home, other, "Second")
	membership := home.membershipID(id2)
	paid := p.activate(other, licensetest.Licence{Plan: "pro", Grace: 30})
	other.report()
	home.sync()
	home.wantLicenceState(id2, licenceEnded, nil)
	if r := p.portal.row(membership); r.state != "ended" || r.reason != endOwnLicence || other.heldLicence() != paid.ID {
		t.Fatalf("at the portal: %+v", r)
	}
	home.wantStatus(id2, statusOK)
	if err := other.lic.Release(t.Context(), "", false); err != nil {
		t.Fatal(err)
	}
	calls := p.portal.count()
	for range 2 {
		other.report()
		home.sync()
	}
	home.wantLicenceState(id2, licenceEnded, nil)
	if other.heldLicence() != "" || p.portal.count() != calls {
		t.Fatalf("an ended licence was asked for again: %d calls", p.portal.count()-calls)
	}
}

func TestAMemberKeepsAskingWhileItWaits(t *testing.T) {
	p := newProvidedWorld(t)
	home, _ := p.home()
	client := p.node("client")
	dead := p.activate(client, licensetest.Licence{Plan: "pro", Grace: 30})
	p.ls.With(func() { dead.Status = "revoked" })
	if client.lic.Refresh(t.Context()) == nil {
		t.Fatal("renewed a revoked licence")
	}
	id, code := home.addProvided("Harbour Dental", true)
	client.mustJoin(code)
	client.report()
	home.sync()
	p.ls.With(func() {
		p.ls.Refuse["/v1/claims/redeem"] = licensetest.Refusal{Status: 503, Code: "service_unavailable"}
	})
	client.report()
	if got := client.memberLicence(); got != "on_its_way "+tryUnreachable {
		t.Fatal(got)
	}
	var bodies strings.Builder
	home.recordBodies(&bodies)
	for range 3 {
		client.report()
		home.sync()
	}
	if n := strings.Count(bodies.String(), `"licence_request":{`); n != 3 || strings.Count(bodies.String(), `"claim":false`) != 3 || !strings.Contains(bodies.String(), `"last_error":"`+tryUnreachable+`"`) {
		t.Fatalf("%d requests while backing off: %s", n, bodies.String())
	}
	v := home.wantStatus(id, statusOK)
	if v.get("client.member.summary.licence.owner") != ownerOwn || v.get("client.member.summary.licence.state") != "active" {
		t.Fatalf("%s", v.body)
	}
	home.wantLicenceState(id, licenceIssued, nil)
	p.ls.With(func() { delete(p.ls.Refuse, "/v1/claims/redeem") })
	advance(t, 16*time.Minute)
	client.report()
	home.sync()
	client.report()
	if client.memberLicence() != "installed <nil>" {
		t.Fatal(client.memberLicence())
	}
}

func TestAReportWithoutAJudgementIsNotSent(t *testing.T) {
	p := newProvidedWorld(t)
	home, _ := p.home()
	client := p.node("client")
	p.provideTo(home, client, "Harbour Dental")
	before := client.current().ReportNumber
	client.exec(`ALTER TABLE license_state RENAME TO license_state_gone`)
	client.exec(`UPDATE msp_fleet_homes SET next_at = '2000-01-01'`)
	m := &member{d: client.d, lic: client.lic, ent: client.lic.Entitlements, enc: client.enc, client: homeClient{net: testUnit.net}, now: testUnit.now, log: testLog}
	m.install, _ = client.lic.InstallID(t.Context())
	if err := m.work(t.Context(), ""); err == nil {
		t.Fatal("a report without knowing the own licence")
	}
	if after := client.current().ReportNumber; after != before {
		t.Fatalf("report %d after %d", after, before)
	}
	client.exec(`ALTER TABLE license_state_gone RENAME TO license_state`)
}

func TestAnotherSecretForTheSameMembershipIsNotSent(t *testing.T) {
	p := newProvidedWorld(t)
	home, _ := p.home()
	client := p.node("client")
	id, code := home.addProvided("Harbour Dental", true)
	client.mustJoin(code)
	client.report()
	home.sync()
	calls := p.portal.count()
	client.exec(`UPDATE msp_fleet_licence_requests SET secret_hash = $1`, hashToken("another secret"))
	client.report()
	home.wantLicenceState(id, licenceIssued, whyMismatch)
	client.report()
	home.sync()
	if p.portal.count() != calls || p.ls.Count("/v1/claims/redeem") != 0 {
		t.Fatalf("%d calls, %d claims", p.portal.count()-calls, p.ls.Count("/v1/claims/redeem"))
	}
	home.must(200, "DELETE", "/fleet/clients/"+id, nil)
	home.sync()
	if home.count(`SELECT COUNT(*) FROM msp_fleet_licences WHERE state = 'ended'`) != 1 {
		t.Fatal("a mismatch cannot be ended")
	}
}

func TestAMemberTakesNoClaimItDidNotAskFor(t *testing.T) {
	p := newProvidedWorld(t)
	client := p.node("client")
	serveTLS(t, "pushy.example.test", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, joinPath) {
			_, _ = w.Write([]byte(`{"membership_id":"5a0c0c3e-6f0a-4a63-9a53-6f0f4d3c1f10","name":"Example MSP","report_interval":300,"licence_included":true}`))
			return
		}
		_, _ = w.Write([]byte(`{"report_interval":300,"claim":"` + randomText(secretBytes) + `"}`))
	}), nil)
	text, _ := newJoinCode("pushy.example.test")
	client.mustJoin(text)
	client.exec(`UPDATE msp_fleet_licence_requests SET next_try_at = NOW() + INTERVAL '1 hour'`)
	client.report()
	if p.ls.Total() != 0 {
		t.Fatal("a claim was redeemed while the member waits")
	}
	client.exec(`UPDATE msp_fleet_licence_requests SET next_try_at = NULL`)
	client.report()
	if p.ls.Count("/v1/claims/redeem") != 1 {
		t.Fatal("a claim that was asked for was not redeemed")
	}
	p.activate(client, licensetest.Licence{Plan: "pro", Grace: 30})
	client.report()
	if p.ls.Count("/v1/claims/redeem") != 1 {
		t.Fatal("a claim was redeemed although the server has its own licence")
	}
}

func TestWhatTheClientIsShown(t *testing.T) {
	p := newProvidedWorld(t)
	home, _ := p.home()
	client := p.node("client")
	_, code := home.addProvided("Harbour Dental", true)
	client.mustJoin(code)
	client.report()
	home.sync()
	p.ls.With(func() {
		p.ls.Refuse["/v1/claims/redeem"] = licensetest.Refusal{Status: 422, Code: "no_acceptable_key"}
	})
	client.report()
	if got := client.memberLicence(); got != "on_its_way "+tryUpgrade {
		t.Error(got)
	}
	for why, shown := range map[string]string{tryClock: "on_its_way " + tryClock, tryClaimRefused: "on_its_way <nil>"} {
		client.exec(`UPDATE msp_fleet_licence_requests SET last_error = $1`, why)
		if got := client.memberLicence(); got != shown {
			t.Errorf("%s: %s", why, got)
		}
	}
	own := p.activate(client, licensetest.Licence{Plan: "pro", Grace: 30})
	p.ls.With(func() { own.Status = "suspended" })
	_ = client.lic.Refresh(t.Context())
	if got := client.memberLicence(); got != "own_suspended <nil>" {
		t.Error(got)
	}
}

func TestJudgeTry(t *testing.T) {
	flow := func(code string) error { return &license.FlowError{Code: code} }
	for _, c := range []struct {
		err      error
		refusals int32
		why      string
		refused  int32
		wait     time.Duration
	}{
		{flow("claim_invalid"), 0, tryClaimRefused, 1, 0},
		{flow("claim_invalid"), 1, tryClaimRefused, 2, 0},
		{flow("claim_invalid"), 2, tryClaimRefused, 3, time.Hour},
		{flow("claim_invalid"), 3, tryClaimRefused, 4, 2 * time.Hour},
		{flow("claim_expired"), 0, tryClaimRefused, 1, 0},
		{flow("claim_expired"), 2, tryClaimRefused, 3, time.Hour},
		{flow("claim_expired"), 6, tryClaimRefused, 7, 16 * time.Hour},
		{flow("claim_used"), 1, tryClaimRefused, 2, 0},
		{flow("claim_used"), 7, tryClaimRefused, 8, 24 * time.Hour},
		{flow("claim_used"), 1_000_000, tryClaimRefused, 1_000_001, 24 * time.Hour},
		{flow("provision_in_progress"), 0, "", 0, 0},
		{flow("license_state_changed"), 0, "", 0, 0},
		{flow("licence_inactive"), 0, tryClaimRefused, 0, time.Hour},
		{flow("licence_bound_elsewhere"), 0, tryClaimRefused, 0, time.Hour},
		{flow("activation_document_rejected"), 0, tryClaimRefused, 0, time.Hour},
		{flow("no_acceptable_key"), 0, tryUpgrade, 0, 6 * time.Hour},
		{flow("clock_rollback"), 0, tryClock, 0, 3 * time.Hour},
		{flow("license_server_unreachable"), 0, tryUnreachable, 0, 15 * time.Minute},
		{flow("license_service_unavailable"), 0, tryUnreachable, 0, 15 * time.Minute},
		{&license.FlowError{Code: "rate_limited", Extra: map[string]any{"retry_after": 1800}}, 0, tryUnreachable, 0, 30 * time.Minute},
		{flow("rate_limited"), 0, tryUnreachable, 0, time.Minute},
		{flow("own_licence"), 0, "", 0, 0},
		{errors.New("database"), 2, "", 2, 0},
	} {
		if why, refused, wait := judgeTry(c.err, c.refusals); why != c.why || refused != c.refused || wait != c.wait {
			t.Errorf("%v after %d: %q %d %s, want %q %d %s", c.err, c.refusals, why, refused, wait, c.why, c.refused, c.wait)
		}
	}
}

func TestAMemberCannotAskForALicenceNobodyOffered(t *testing.T) {
	home := newNode(t, "home", "core", "msp")
	id, code := home.addClient("Harbour Dental", true)
	token := randomText(secretBytes)
	join := rawJoin(code)
	join.TokenHash = hashToken(token)
	if out := home.public(joinPath, "", join); out.status != 200 || out.json["licence_included"] != false {
		t.Fatalf("join: %d %s", out.status, out.body)
	}
	ask := reportRequest{Number: 1, ID: randomText(reportIDBytes), Summary: testSummary(), LicenceRequest: &licenceRequest{SecretHash: hashToken("x"), Claim: true}}
	if out := home.public(reportPath, token, ask); out.status != 200 || out.json["report_interval"] != 300.0 {
		t.Fatalf("report: %d %s", out.status, out.body)
	}
	if home.licence(id) != nil || home.count(`SELECT COUNT(*) FROM msp_fleet_licences`) != 0 {
		t.Fatal("a member got a licence that the MSP did not offer")
	}
	ask.Number, ask.ID, ask.LicenceRequest.SecretHash = 2, randomText(reportIDBytes), "not a hash"
	if out := home.public(reportPath, token, ask); out.status != 403 {
		t.Fatalf("a request with a bad hash: %d %s", out.status, out.body)
	}
}

func TestAClientThatRemovesItsOwnLicenceLaterGetsTheProvidedOne(t *testing.T) {
	for name, status := range map[string]string{"active": "active", "suspended": "suspended"} {
		t.Run(name, func(t *testing.T) {
			p := newProvidedWorld(t)
			home, _ := p.home()
			client := p.node("client")
			own := p.activate(client, licensetest.Licence{Plan: "pro", Grace: 30})
			p.ls.With(func() { own.Status = status })
			_ = client.lic.Refresh(t.Context())
			id, code := home.addProvided("Harbour Dental", true)
			client.mustJoin(code)
			for range 2 {
				client.report()
				home.sync()
			}
			if home.licence(id) != nil || client.heldLicence() != own.ID {
				t.Fatalf("before: %v, holds %q", home.licence(id), client.heldLicence())
			}
			if err := client.lic.Release(t.Context(), "", true); err != nil {
				t.Fatal(err)
			}
			client.report()
			home.sync()
			client.report()
			if got := client.memberLicence(); got != "installed <nil>" {
				t.Fatal(got)
			}
		})
	}
}

func TestTheHomeShowsWhyALicenceWasNotInstalled(t *testing.T) {
	p := newProvidedWorld(t)
	home, _ := p.home()
	id, code := home.addProvided("Harbour Dental", false)
	token := randomText(secretBytes)
	join := rawJoin(code)
	join.TokenHash = hashToken(token)
	if out := home.public(joinPath, "", join); out.status != 200 {
		t.Fatalf("join: %d %s", out.status, out.body)
	}
	number := int64(0)
	say := func(want int, ask *licenceRequest) {
		t.Helper()
		number++
		sum := testSummary()
		sum.Licence = licenceInfo{State: string(license.StateUnlicensed), Owner: ownerNone}
		if out := home.public(reportPath, token, reportRequest{Number: number, ID: randomText(reportIDBytes), Summary: sum, LicenceRequest: ask}); out.status != want {
			t.Fatalf("report: %d %s", out.status, out.body)
		}
	}
	with := func(word string) *licenceRequest {
		return &licenceRequest{SecretHash: hashToken("x"), LastError: &word}
	}
	shows := func(what string, word any, attention bool) {
		t.Helper()
		l := home.licence(id)
		if v := home.clientView(id); l == nil || l["install_error"] != word || v.get("client.needs_attention") != attention {
			t.Fatalf("%s: %v, needs attention %v", what, l, v.get("client.needs_attention"))
		}
	}
	say(200, with(tryClock))
	if home.licence(id) != nil || home.count(`SELECT COUNT(*) FROM msp_fleet_licences`) != 0 {
		t.Fatal("a member nobody confirmed has a licence row")
	}
	home.confirm(id)
	home.exec(`UPDATE msp_fleet_members SET new_address = NULL`)
	shows("only confirmed", nil, false)
	for word, attention := range map[string]bool{tryClaimRefused: true, tryUpgrade: true, tryOffline: true, tryClock: true, tryUnreachable: false} {
		say(200, with(word))
		shows(word, word, attention)
		if state := home.licence(id)["state"]; state != licenceQueued {
			t.Errorf("%s changed the state to %v", word, state)
		}
	}
	say(200, with(tryClock))
	say(200, with("format the disk"))
	shows("an unknown word", nil, false)
	say(200, with(tryClock))
	say(200, &licenceRequest{SecretHash: hashToken("x")})
	shows("a report without an error", nil, false)
	say(200, with(tryClock))
	say(200, nil)
	shows("a report without a request", nil, false)

	say(200, with(tryUpgrade))
	home.exec(`UPDATE msp_fleet_members SET paused_at = NOW(), paused_ip = '192.0.2.1'`)
	say(403, with(tryClock))
	if l := home.licence(id); l["install_error"] != tryUpgrade {
		t.Fatalf("a paused member changed it: %v", l)
	}
	home.exec(`UPDATE msp_fleet_members SET paused_at = NULL, paused_ip = NULL`)
	say(200, with(tryUpgrade))
	home.sync()
	shows("after a sync", tryUpgrade, true)
	p.portal.with(func() { p.portal.rows[home.membershipID(id)].state = "ended" })
	home.exec(`UPDATE msp_fleet_licences SET next_sync_at = NOW() - INTERVAL '1 minute'`)
	home.sync()
	home.wantLicenceState(id, licenceEnded, nil)
	shows("ended by PatchMon", nil, false)
}

func TestAnInstallErrorGoesAwayWithTheInstall(t *testing.T) {
	p := newProvidedWorld(t)
	home, _ := p.home()
	client := p.node("client")
	id, code := home.addProvided("Harbour Dental", true)
	client.mustJoin(code)
	client.report()
	home.sync()
	p.ls.With(func() {
		p.ls.Refuse["/v1/claims/redeem"] = licensetest.Refusal{Status: 422, Code: "no_acceptable_key"}
	})
	client.report()
	client.report()
	if l := home.licence(id); l["install_error"] != tryUpgrade {
		t.Fatalf("%v", l)
	}
	p.ls.With(func() { delete(p.ls.Refuse, "/v1/claims/redeem") })
	client.exec(`UPDATE msp_fleet_licence_requests SET next_try_at = NULL`)
	client.report()
	home.sync()
	client.report()
	client.report()
	if l := home.licence(id); client.memberLicence() != "installed <nil>" || l["install_error"] != nil || l["state"] != licenceIssued {
		t.Fatalf("%s, %v", client.memberLicence(), l)
	}
}
