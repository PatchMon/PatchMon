package fleet

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licensetest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
)

func (n *node) waits() time.Duration {
	n.t.Helper()
	var at time.Time
	n.scan(`SELECT not_before FROM msp_fleet_family`, nil, &at)
	return at.Sub(testUnit.now()).Round(time.Minute)
}

func TestSyncErrors(t *testing.T) {
	p := newProvidedWorld(t)
	home, homeLicence := p.home()
	client := p.node("client")
	id, code := home.addProvided("Harbour Dental", true)
	client.mustJoin(code)
	client.report()
	say := func(code, reason string) string {
		return fmt.Sprintf(`{"error":%q,"reason":%q,"retry_after":null}`, code, reason)
	}
	for _, c := range []struct {
		name   string
		status int
		body   string
		notice any
		wait   time.Duration
	}{
		{"switch off", 503, say("fleet_disabled", ""), noticeSwitchedOff, time.Hour},
		{"account link off", 503, say("link_disabled", ""), noticeSwitchedOff, time.Hour},
		{"older portal", 404, say("not_found", ""), noticeSwitchedOff, time.Hour},
		{"a page", 404, `<html>`, noticeSwitchedOff, time.Hour},
		{"no msp", 403, say("access_denied", "no_msp_licence"), noticeNoMSPLicence, time.Hour},
		{"company", 403, say("access_denied", "company_not_allowed"), noticeNoMSPLicence, time.Hour},
		{"a reason of a newer portal", 403, say("access_denied", "something_new"), noticeNoMSPLicence, time.Hour},
		{"inactive", 403, say("access_denied", "licence_inactive"), noticeLicenceInactive, time.Hour},
		{"copy", 403, say("access_denied", "copy_suspected"), noticeCopySuspected, time.Hour},
		{"busy keeps the notice", 429, `{"error":"rate_limited","retry_after":300}`, noticeCopySuspected, 5 * time.Minute},
		{"another sync keeps the notice", 503, `{"error":"temporarily_unavailable","retry_after":5}`, noticeCopySuspected, time.Minute},
		{"no wait given", 503, say("temporarily_unavailable", ""), noticeCopySuspected, time.Minute},
		{"our fault", 422, say("validation_failed", ""), noticeUnreachable, 6 * time.Hour},
		{"too large", 413, say("too_large", ""), noticeUnreachable, 6 * time.Hour},
		{"gateway", 502, `<html>`, noticeUnreachable, time.Minute},
		{"gateway again", 504, ``, noticeUnreachable, 2 * time.Minute},
		{"not JSON", 200, `<html>`, noticeUnreachable, 4 * time.Minute},
		{"no members", 200, `{}`, noticeUnreachable, 8 * time.Minute},
		{"a redirect", 302, ``, noticeUnreachable, 16 * time.Minute},
	} {
		p.portal.refuseWith(c.status, c.body)
		home.sync()
		if got := home.notice(); got != c.notice || home.waits() != c.wait {
			t.Errorf("%s: %v for %s, want %v for %s", c.name, got, home.waits(), c.notice, c.wait)
		}
		home.wantLicenceState(id, licenceQueued, nil)
	}
	calls := p.portal.count()
	home.syncIfDue("")
	if p.portal.count() != calls {
		t.Error("called again before the wait was over")
	}
	p.portal.accept()
	home.sync()
	if home.notice() != nil || home.count(`SELECT failures FROM msp_fleet_family`) != 0 {
		t.Errorf("after a good answer: %v", home.notice())
	}
	home.wantLicenceState(id, licenceIssued, nil)

	for _, c := range []struct {
		name    string
		refusal licensetest.Refusal
		notice  any
		wait    time.Duration
	}{
		{"older licence server", licensetest.Refusal{Status: 422, Code: "validation_failed"}, noticeSwitchedOff, 6 * time.Hour},
		{"proofs used up", licensetest.Refusal{Status: 429, Code: "rate_limited", Retry: 600}, noticeSwitchedOff, 10 * time.Minute},
		{"licence server down", licensetest.Refusal{Status: 503, Code: "service_unavailable"}, noticeUnreachable, time.Minute},
		{"activation gone", licensetest.Refusal{Status: 401, Code: "activation_unknown"}, noticeLicenceInactive, time.Hour},
	} {
		p.ls.With(func() { p.ls.Refuse["/v1/install-proofs"] = c.refusal })
		home.exec(`UPDATE msp_fleet_licences SET next_sync_at = NOW() - INTERVAL '1 minute'`)
		home.sync()
		if got := home.notice(); got != c.notice || home.waits() != c.wait {
			t.Errorf("%s: %v for %s, want %v for %s", c.name, got, home.waits(), c.notice, c.wait)
		}
	}
	p.ls.With(func() { delete(p.ls.Refuse, "/v1/install-proofs"); homeLicence.Status = "suspended" })
	home.must(200, "DELETE", "/fleet/clients/"+id, nil)
	home.sync()
	if home.notice() != noticeLicenceInactive || home.count(`SELECT COUNT(*) FROM msp_fleet_licences WHERE want = 'end' AND state <> 'ended' AND next_sync_at IS NOT NULL`) != 1 {
		t.Errorf("an end while the home's licence is suspended: %v", home.notice())
	}
	p.ls.With(func() { homeLicence.Status = "active" })
	home.sync()
	if home.count(`SELECT COUNT(*) FROM msp_fleet_licences WHERE state = 'ended'`) != 1 {
		t.Error("the end was lost")
	}
}

func TestAnOfflineHomeSaysSoWithoutACall(t *testing.T) {
	p := newProvidedWorld(t)
	home := newNode(t, "home", "core", "msp")
	home.must(200, "GET", "/fleet/clients", nil)
	home.sync()
	if home.notice() != noticeOfflineLicence || home.waits() != time.Hour || p.portal.count() != 0 {
		t.Fatalf("%v for %s, %d calls", home.notice(), home.waits(), p.portal.count())
	}
}

func TestAUsedProofIsReplacedOnce(t *testing.T) {
	p := newProvidedWorld(t)
	home, _ := p.home()
	home.addProvided("Harbour Dental", false)
	p.portal.refuseWith(410, `{"error":"proof_invalid"}`)
	home.sync()
	if p.portal.count() != 2 || p.ls.Count("/v1/install-proofs") != 2 || home.notice() != noticeUnreachable {
		t.Fatalf("%d calls with %d proofs, %v", p.portal.count(), p.ls.Count("/v1/install-proofs"), home.notice())
	}
}

func TestWaitingBusySuspendedAndClosed(t *testing.T) {
	p := newProvidedWorld(t)
	home, _ := p.home()
	client := p.node("client")
	id, code := home.addProvided("Harbour Dental", true)
	client.mustJoin(code)
	client.report()
	membership := home.membershipID(id)
	for _, why := range []string{"overdue", "review", "overdue"} {
		p.portal.with(func() { p.portal.waitFor = why })
		home.exec(`UPDATE msp_fleet_licences SET next_sync_at = NOW() - INTERVAL '1 minute'`)
		home.sync()
		home.wantLicenceState(id, licenceWaiting, why)
	}
	out := client.must(200, "GET", "/fleet-membership", nil)
	if out.get("licence.state") != "on_its_way" || strings.Contains(string(out.body), "overdue") {
		t.Fatalf("the client was told why: %s", out.body)
	}
	calls := p.portal.count()
	client.report()
	home.sync()
	if p.portal.count() != calls || home.count(`SELECT COUNT(*) FROM msp_fleet_licences WHERE next_sync_at > NOW() + INTERVAL '50 minutes'`) != 1 {
		t.Fatal("a waiting row is asked for more than hourly")
	}
	p.portal.with(func() { p.portal.waitFor = "" })
	home.exec(`UPDATE msp_fleet_licences SET next_sync_at = NOW() - INTERVAL '1 minute'`)
	p.portal.with(func() { p.portal.rows[membership].claims = 10 })
	home.sync()
	home.wantLicenceState(id, licenceIssued, nil)
	calls = p.portal.count()
	client.report()
	home.sync()
	if p.portal.count() != calls {
		t.Fatal("asked again within the hour although the portal said busy")
	}
	p.portal.with(func() { p.portal.rows[membership].claims = 0 })
	advance(t, waitClaims+time.Minute)
	client.report()
	home.sync()
	client.report()
	if client.memberLicence() != "installed <nil>" {
		t.Fatal(client.memberLicence())
	}

	licence := p.portal.row(membership).licence
	p.ls.With(func() { licence.Status = "suspended" })
	home.exec(`UPDATE msp_fleet_family SET family_due_at = NULL`)
	home.sync()
	home.wantLicenceState(id, licenceIssued, whySuspended)
	p.ls.With(func() { licence.Status = "active" })
	home.exec(`UPDATE msp_fleet_family SET family_due_at = NULL`)
	home.sync()
	home.wantLicenceState(id, licenceIssued, nil)

	p.portal.with(func() { p.portal.rows[membership].state, p.portal.rows[membership].reason = "ended", "cloud" })
	home.exec(`UPDATE msp_fleet_licences SET synced_at = NOW() - INTERVAL '1 hour'`)
	home.exec(`UPDATE msp_fleet_family SET family_due_at = NULL`)
	home.sync()
	home.wantLicenceState(id, licenceIssued, nil)
	home.sync()
	home.wantLicenceState(id, licenceEnded, "cloud")
	home.wantStatus(id, statusOK)
	for range 3 {
		home.sync()
	}
	if home.audits(auditLicenceEnded) != 1 {
		t.Fatalf("%d audit entries for one end", home.audits(auditLicenceEnded))
	}
}

func TestALicenceLostAtTheLicenceServerStepsBack(t *testing.T) {
	p := newProvidedWorld(t)
	home, _ := p.home()
	client := p.node("client")
	id := p.provideTo(home, client, "Harbour Dental")
	membership, held := home.membershipID(id), client.heldLicence()
	lost := p.portal.row(membership).licence
	p.ls.Forget(lost)
	p.ls.With(func() { lost.Status = "gone" })
	home.exec(`UPDATE msp_fleet_licences SET synced_at = NOW() - INTERVAL '1 hour'`)
	home.exec(`UPDATE msp_fleet_family SET family_due_at = NULL`)
	home.sync()
	home.wantLicenceState(id, licenceIssued, nil)
	home.sync()
	home.wantLicenceState(id, licenceWaiting, "review")
	client.report()
	if client.heldLicence() != held || client.lic.Has(t.Context(), "macos") == license.ModuleReadOnly || client.memberLicence() != "installed <nil>" {
		t.Fatalf("the client was told: %s", client.memberLicence())
	}
	if client.lic.Refresh(t.Context()) == nil {
		t.Fatal("renewed a licence that is gone")
	}
	p.portal.with(func() { p.portal.rows[membership].reason = "" })
	home.exec(`UPDATE msp_fleet_licences SET next_sync_at = NOW() - INTERVAL '1 minute'`)
	client.report()
	home.sync()
	client.report()
	again := p.portal.row(membership).licence
	if again == nil || again == lost || client.heldLicence() != again.ID || client.memberLicence() != "installed <nil>" {
		t.Fatalf("after the approval: holds %q, %s", client.heldLicence(), client.memberLicence())
	}
	home.wantLicenceState(id, licenceIssued, nil)
}

func TestFamilyTotal(t *testing.T) {
	p := newProvidedWorld(t)
	home, _ := p.home()
	client := p.node("client")
	id := p.provideTo(home, client, "Harbour Dental")
	membership := home.membershipID(id)
	p.portal.with(func() { p.portal.hosts[membership] = 118 })
	home.exec(`UPDATE msp_fleet_family SET called_at = NOW() - INTERVAL '11 minutes'`)
	home.must(200, "GET", "/fleet/clients", nil)
	home.sync()
	v := home.must(200, "GET", "/fleet/clients", nil)
	if v.get("family.hosts") != 130.0 || v.get("family.home_hosts") != 12.0 || v.get("family.min_hosts") != 50.0 || v.get("family.billed_hosts") != 130.0 || v.get("family.pool") != 200.0 || v.get("family.read_at") == nil {
		t.Fatalf("%s", v.body)
	}
	if l := home.licence(id); l["hosts"] != 118.0 || l["last_reported_at"] == nil {
		t.Fatalf("%v", l)
	}
	calls := p.portal.count()
	home.must(200, "GET", "/fleet/clients", nil)
	home.sync()
	if p.portal.count() != calls {
		t.Fatal("the page asks again within ten minutes")
	}
	readAt := v.get("family.read_at")
	p.portal.with(func() { p.portal.noFamily = true })
	home.exec(`UPDATE msp_fleet_family SET family_due_at = NULL`)
	home.sync()
	if v := home.must(200, "GET", "/fleet/clients", nil); v.get("family.hosts") != 130.0 || v.get("family.read_at") != readAt || v.get("family.notice") != nil {
		t.Fatalf("without a total in the answer: %s", v.body)
	}
	home.wantLicenceState(id, licenceIssued, nil)
}

func TestNotHandledIsNoFailure(t *testing.T) {
	p := newProvidedWorld(t)
	home, _ := p.home()
	for range 13 {
		_, code := home.addProvided("Client "+randomText(4), true)
		p.node("client").mustJoin(code)
	}
	home.exec(`INSERT INTO msp_fleet_licences (membership_id, client_id, install_id, secret_hash, next_sync_at, created_at)
		SELECT id, client_id, install_id, token_hash, NOW() - INTERVAL '1 minute', NOW() FROM msp_fleet_members`)
	p.portal.with(func() { p.portal.limit = 4 })
	for n := 1; n <= 4; n++ {
		home.sync()
		sent := len(p.portal.last()["members"].([]any))
		if want := min(10, 13-4*(n-1)); sent != want || home.count(`SELECT COUNT(*) FROM msp_fleet_licences WHERE state = 'issued'`) != min(13, 4*n) {
			t.Fatalf("sync %d: %d sent, want %d", n, sent, want)
		}
		if home.count(`SELECT COUNT(*) FROM msp_fleet_licences WHERE failures > 0`) != 0 || home.notice() != nil {
			t.Fatal("not handled counts as a failure")
		}
	}
}

func TestEndsAreSentFirst(t *testing.T) {
	p := newProvidedWorld(t)
	home, _ := p.home()
	home.addProvided("Harbour Dental", false)
	for i := range 12 {
		want, why := "licence", any(nil)
		if i == 11 {
			want, why = "end", "removed"
		}
		home.exec(`INSERT INTO msp_fleet_licences (membership_id, client_id, install_id, secret_hash, want, end_reason, next_sync_at, created_at)
			VALUES (gen_random_uuid(), 'x', gen_random_uuid(), $1, $2, $3, NOW() - ($4 || ' minutes')::interval, NOW())`, hashToken("x"), want, why, fmt.Sprint(60-i))
	}
	home.sync()
	members := p.portal.last()["members"].([]any)
	if first := members[0].(map[string]any); len(members) != 10 || first["want"] != "end" || len(first) != 3 {
		t.Fatalf("%d members, first %v", len(members), first)
	}
}

func TestTwoSyncsAtOnceMakeOneCall(t *testing.T) {
	p := newProvidedWorld(t)
	home, _ := p.home()
	home.addProvided("Harbour Dental", false)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { home.syncIfDue("") })
	}
	wg.Wait()
	if p.portal.count() != 1 {
		t.Fatalf("%d calls", p.portal.count())
	}
}

func TestReportsAndSyncsRacing(t *testing.T) {
	p := newProvidedWorld(t)
	home, _ := p.home()
	client := p.node("client")
	id, code := home.addProvided("Harbour Dental", true)
	client.mustJoin(code)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			select {
			case <-stop:
				return
			default:
				home.exec(`UPDATE msp_fleet_family SET not_before = NULL`)
				home.syncIfDue("")
			}
		}
	})
	for range 12 {
		client.report()
	}
	close(stop)
	wg.Wait()
	row := p.portal.row(home.membershipID(id))
	if client.memberLicence() != "installed <nil>" || client.heldLicence() != row.licence.ID || home.audits(auditLicenceHandedOver) != p.ls.Count("/v1/claims/redeem") {
		t.Fatalf("%s, %d handed over, %d redeemed", client.memberLicence(), home.audits(auditLicenceHandedOver), p.ls.Count("/v1/claims/redeem"))
	}
}

func TestReportInterval(t *testing.T) {
	p := newProvidedWorld(t)
	home, _ := p.home()
	client := p.node("client")
	_, code := home.addProvided("Harbour Dental", true)
	every := func() time.Duration {
		t.Helper()
		row := client.current()
		d := row.NextAt.Time.Sub(row.LastOkAt.Time)
		if d < 54*time.Second || (d > 66*time.Second && d < 270*time.Second) || d > 330*time.Second {
			t.Fatalf("next report in %s", d)
		}
		if d < 2*time.Minute {
			return time.Minute
		}
		return 5 * time.Minute
	}
	client.mustJoin(code)
	if every() != time.Minute {
		t.Fatal("the first report of a member that gets a licence is late")
	}
	client.report()
	if every() != time.Minute {
		t.Fatal("slow while a licence is on its way")
	}
	p.portal.refuseWith(503, `{"error":"fleet_disabled"}`)
	home.sync()
	client.report()
	if every() != 5*time.Minute {
		t.Fatal("fast although the portal is switched off for an hour")
	}
	p.portal.accept()
	home.sync()
	client.report()
	if client.memberLicence() != "installed <nil>" {
		t.Fatal(client.memberLicence())
	}
	client.report()
	if every() != 5*time.Minute {
		t.Fatal("fast although the licence is installed")
	}
}

func TestSweepQueuesASyncOnlyWhenDue(t *testing.T) {
	p := newProvidedWorld(t)
	home, _ := p.home()
	now := func() bool {
		due, err := home.d.Queries.FleetSyncDue(t.Context(), pgtime.From(testUnit.now()))
		if err != nil {
			t.Fatal(err)
		}
		return due
	}
	if now() {
		t.Fatal("due without a client entry")
	}
	home.addProvided("Harbour Dental", false)
	if !now() {
		t.Fatal("not due with a client entry")
	}
	home.sync()
	if now() {
		t.Fatal("due right after a sync")
	}
	advance(t, familyEvery+time.Minute)
	if !now() {
		t.Fatal("not due after an hour")
	}
}

func TestLicencesOfTwoContextsStayApart(t *testing.T) {
	allowRegistry(t)
	p := newProvidedWorld(t)
	s := newSharedServer(t, 2)
	a, b := s.contexts[0], s.contexts[1]
	kr, _ := licenceKeys()
	enc, err := util.NewEncryption()
	if err != nil {
		t.Fatal(err)
	}
	lic := license.NewService(store.NewLicenseStore(&hostctx.DBResolver{Default: s.d}), kr, nil, license.Config{ServerURL: p.lsURL, Online: true}, testLog)
	lic.SetDeps(license.Deps{Enc: enc, HTTP: p.http})
	s.lic = lic
	for _, c := range s.contexts {
		l := p.ls.Add(licensetest.Licence{Plan: "msp", Modules: []string{"core", "msp"}, Grace: 14})
		if err := lic.Activate(hostctx.WithDB(context.Background(), c.d), "", l.Key); err != nil {
			t.Fatal(err)
		}
	}
	for i, c := range s.contexts {
		if _, err := c.d.Exec(t.Context(), `INSERT INTO msp_fleet_clients (id, name, created_at) VALUES ($1, $1, NOW())`, fmt.Sprint("client", i)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := a.d.Exec(t.Context(), `INSERT INTO msp_fleet_licences (membership_id, client_id, install_id, secret_hash, next_sync_at, created_at)
		VALUES (gen_random_uuid(), 'client0', gen_random_uuid(), $1, NOW() - INTERVAL '1 minute', NOW())`, hashToken("x")); err != nil {
		t.Fatal(err)
	}
	s.syncIfDue("")
	if p.portal.count() != 0 {
		t.Fatal("a sync without a context")
	}
	s.syncIfDue(b.host)
	if p.portal.count() != 1 || len(p.portal.last()["members"].([]any)) != 0 {
		t.Fatalf("the other context sent %v", p.portal.last())
	}
	s.syncIfDue(a.host)
	if p.portal.count() != 2 || len(p.portal.last()["members"].([]any)) != 1 {
		t.Fatalf("%v", p.portal.last())
	}
	for i, c := range []struct {
		c *contextNode
		n int
	}{{a, 1}, {b, 0}} {
		var issued int
		if err := c.c.d.RawQueryRow(t.Context(), `SELECT COUNT(*) FROM msp_fleet_licences WHERE state = 'issued'`).Scan(&issued); err != nil || issued != c.n {
			t.Errorf("context %d: %d issued %v", i, issued, err)
		}
	}
}

func TestPortalAddressFollowsTheHandoffAddress(t *testing.T) {
	t.Setenv("PORTAL_HANDOFF_URL", "")
	if got := newPortal().origin; got != "https://portal.patchmon.net" {
		t.Errorf("default %q", got)
	}
	t.Setenv("PORTAL_HANDOFF_URL", "https://portal.example.test/patchmon/handoff")
	pt := newPortal()
	if pt.origin != "https://portal.example.test" || pt.http.Timeout != portalTimeout || pt.http.CheckRedirect(nil, nil) != http.ErrUseLastResponse {
		t.Errorf("%q", pt.origin)
	}
}

func TestNobodyIsPromisedALicenceThatMayNotCome(t *testing.T) {
	p := newProvidedWorld(t)
	home, _ := p.newHome("home")
	p.portal.refuseWith(503, `{"error":"fleet_disabled"}`)
	home.syncIfDue("")
	if p.portal.count() != 0 {
		t.Fatal("a call before anybody opened the page")
	}
	offer := map[string]any{"name": "Harbour Dental", "provide_licence": true}
	refused := func(code string) {
		t.Helper()
		if out := home.api("POST", "/fleet/clients", offer); out.status != 409 || out.code() != code || home.count(`SELECT COUNT(*) FROM msp_fleet_clients WHERE name = 'Harbour Dental'`) != 0 {
			t.Fatalf("%d %s, want %s", out.status, out.body, code)
		}
	}
	if got := home.notice(); got != noticeUnknown {
		t.Fatalf("before any answer: %v", got)
	}
	refused("licences_unknown")
	home.syncIfDue("")
	if got := home.notice(); got != noticeSwitchedOff || p.portal.count() != 1 {
		t.Fatalf("switched off: %v after %d calls", got, p.portal.count())
	}
	refused("licences_switched_off")
	id, _ := home.addClient("Without a licence", false)
	home.syncIfDue("")
	if p.portal.count() != 1 {
		t.Fatal("asked again within the hour")
	}
	p.portal.accept()
	home.notice()
	advance(t, time.Hour+time.Minute)
	home.syncIfDue("")
	if got := home.notice(); got != nil || p.portal.count() != 2 {
		t.Fatalf("switched on: %v after %d calls", got, p.portal.count())
	}
	home.must(201, "POST", "/fleet/clients", offer)
	home.must(201, "POST", "/fleet/clients/"+id+"/code", map[string]any{"provide_licence": true})

	p.portal.refuseWith(502, "")
	advance(t, 2*time.Hour)
	home.syncIfDue("")
	if got := home.notice(); got != noticeUnreachable {
		t.Fatalf("unreachable for a moment: %v", got)
	}
	home.must(201, "POST", "/fleet/clients/"+id+"/code", map[string]any{"provide_licence": true})
	advance(t, answerKept)
	home.syncIfDue("")
	if got := home.notice(); got != noticeUnknown {
		t.Fatalf("no good answer for a day: %v", got)
	}
	for _, body := range []map[string]any{{"provide_licence": true}, {}} {
		if out := home.api("POST", "/fleet/clients/"+id+"/code", body); out.status != 409 || out.code() != "licences_unknown" {
			t.Fatalf("a new code that offers a licence: %d %s", out.status, out.body)
		}
	}
	home.must(201, "POST", "/fleet/clients/"+id+"/code", map[string]any{"provide_licence": false})
}

func TestOpeningThePageAsksAtMostEveryTenMinutes(t *testing.T) {
	p := newProvidedWorld(t)
	home, _ := p.newHome("home")
	open := func() int {
		home.notice()
		home.sync()
		return p.portal.count()
	}
	for range 2 {
		if n := open(); n != 1 {
			t.Fatalf("%d calls for two visits", n)
		}
	}
	advance(t, familyKept+time.Second)
	if open() != 2 {
		t.Fatalf("%d calls after ten minutes", p.portal.count())
	}
	advance(t, 3*familyEvery)
	home.sync()
	if p.portal.count() != 2 {
		t.Fatal("a call without a client and without a visit")
	}
}

func TestExistingLicencesDoNotCareAboutTheNotice(t *testing.T) {
	p := newProvidedWorld(t)
	home, _ := p.home()
	client := p.node("client")
	id, code := home.addProvided("Harbour Dental", false)
	home.exec(`UPDATE msp_fleet_family SET answered_at = NULL`)
	client.mustJoin(code)
	home.confirm(id)
	client.report()
	home.wantLicenceState(id, licenceQueued, nil)
	home.sync()
	client.report()
	if got := client.memberLicence(); got != "installed <nil>" {
		t.Fatal(got)
	}
}

func TestNoLicenceIsOfferedWhileTheHomeCannotProvideOne(t *testing.T) {
	p := newProvidedWorld(t)
	home, _ := p.home()
	client := p.node("client")
	id := p.provideTo(home, client, "Harbour Dental")
	for notice, code := range map[string]string{
		noticeOfflineLicence: "licences_unavailable", noticeNoMSPLicence: "licences_unavailable", noticeLicenceInactive: "licences_unavailable", noticeCopySuspected: "licences_unavailable",
		noticeSwitchedOff: "licences_switched_off", noticeUnreachable: "",
	} {
		home.exec(`UPDATE msp_fleet_family SET notice = $1`, notice)
		for path, body := range map[string]map[string]any{
			"/fleet/clients":                 {"name": "Offered " + notice, "provide_licence": true},
			"/fleet/clients/" + id + "/code": {"provide_licence": true},
		} {
			out := home.api("POST", path, body)
			if code == "" && out.status != 201 || code != "" && (out.status != 409 || out.code() != code) {
				t.Errorf("%s, %s: %d %s", notice, path, out.status, out.body)
			}
		}
		home.must(201, "POST", "/fleet/clients", map[string]any{"name": "Without " + notice})
		home.must(201, "POST", "/fleet/clients/"+id+"/code", map[string]any{"provide_licence": false})
		home.wantLicenceState(id, licenceIssued, nil)
		client.report()
		if got := client.memberLicence(); got != "installed <nil>" {
			t.Errorf("%s: %s", notice, got)
		}
	}
}

func TestALostPortalAnswerIsAskedForAgain(t *testing.T) {
	p := newProvidedWorld(t)
	home, _ := p.home()
	client := p.node("client")
	id, code := home.addProvided("Harbour Dental", true)
	client.mustJoin(code)
	client.report()
	p.portal.with(func() { p.portal.loseAnswers = true })
	home.sync()
	first := p.portal.row(home.membershipID(id)).licence
	if first == nil || home.count(`SELECT COUNT(*) FROM msp_fleet_licences WHERE claim_code IS NOT NULL`) != 0 {
		t.Fatal("the answer was not lost")
	}
	home.wantLicenceState(id, licenceQueued, nil)
	p.portal.with(func() { p.portal.loseAnswers = false })
	client.report()
	home.sync()
	client.report()
	if got := client.memberLicence(); got != "installed <nil>" || client.heldLicence() != first.ID {
		t.Fatalf("%s with %q, want %q", got, client.heldLicence(), first.ID)
	}
}

func TestAHomeWithoutTheModuleStillSendsEnds(t *testing.T) {
	p := newProvidedWorld(t)
	home, homeLicence := p.home()
	client := p.node("client")
	id := p.provideTo(home, client, "Harbour Dental")
	membership := home.membershipID(id)
	p.ls.With(func() { homeLicence.Modules = []string{"core"} })
	if err := home.lic.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	client.must(200, "POST", "/fleet-membership/leave", nil)
	client.exec(`UPDATE msp_fleet_homes SET next_at = '2000-01-01'`)
	client.send("", "")
	calls := p.portal.count()
	home.sync()
	if p.portal.count() != calls+1 || p.portal.last()["family"] != false || home.count(`SELECT COUNT(*) FROM msp_fleet_licences WHERE want = 'end' AND next_sync_at IS NOT NULL`) != 1 {
		t.Fatalf("%d calls, the last one %v", p.portal.count()-calls, p.portal.last())
	}
	p.ls.With(func() { homeLicence.Modules = []string{"core", "msp"} })
	home.sync()
	if r := p.portal.row(membership); r.state != "ended" || r.reason != reasonLeft {
		t.Fatalf("%+v", r)
	}
}
