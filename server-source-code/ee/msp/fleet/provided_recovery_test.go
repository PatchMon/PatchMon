package fleet

import (
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licensetest"
)

func (p *providedWorld) account(membership, home string) {
	p.portal.with(func() { p.portal.rows[membership].home = home })
}

func TestAnEndAnsweredWithMismatchIsSentUntilItWorks(t *testing.T) {
	p := newProvidedWorld(t)
	home, homeLicence := p.home()
	client := p.node("client")
	id := p.provideTo(home, client, "Harbour Dental")
	membership := home.membershipID(id)
	p.account(membership, "another account")
	home.must(200, "DELETE", "/fleet/clients/"+id, nil)
	home.sync()
	if home.count(`SELECT COUNT(*) FROM msp_fleet_licences WHERE want = 'end' AND state = 'issued' AND reason = 'mismatch' AND next_sync_at BETWEEN NOW() + INTERVAL '59 minutes' AND NOW() + INTERVAL '61 minutes'`) != 1 || home.audits(auditLicenceEnded) != 0 {
		t.Fatalf("%d audit entries for an end that did not happen", home.audits(auditLicenceEnded))
	}
	p.account(membership, homeLicence.ID)
	advance(t, waitRefused+time.Minute)
	home.sync()
	if r := p.portal.row(membership); r.state != "ended" || p.ls.StatusOf(r.licence) != "suspended" || home.audits(auditLicenceEnded) != 1 || home.count(`SELECT COUNT(*) FROM msp_fleet_licences WHERE state = 'ended' AND next_sync_at IS NULL`) != 1 {
		t.Fatalf("after the right licence is back: %+v, %d audit entries", r, home.audits(auditLicenceEnded))
	}
}

func TestAMismatchIsAskedAboutDailyAndGoesAway(t *testing.T) {
	p := newProvidedWorld(t)
	home, homeLicence := p.home()
	client := p.node("client")
	id := p.provideTo(home, client, "Harbour Dental")
	membership := home.membershipID(id)
	p.account(membership, "another account")
	home.exec(`UPDATE msp_fleet_licences SET next_sync_at = NOW() - INTERVAL '1 minute'`)
	home.sync()
	home.wantLicenceState(id, licenceIssued, whyMismatch)
	client.report()
	home.sync()
	home.wantLicenceState(id, licenceIssued, whyMismatch)
	p.account(membership, homeLicence.ID)
	calls := p.portal.count()
	advance(t, 23*time.Hour)
	home.exec(`UPDATE msp_fleet_family SET family_due_at = NOW() + INTERVAL '23 hours 30 minutes'`)
	home.sync()
	if p.portal.count() != calls {
		t.Fatal("asked more than once a day")
	}
	advance(t, 2*time.Hour)
	home.sync()
	home.wantLicenceState(id, licenceIssued, nil)
	if client.report(); client.memberLicence() != "installed <nil>" || home.audits(auditLicenceIssued) != 1 {
		t.Fatalf("%s, %d entries for one licence", client.memberLicence(), home.audits(auditLicenceIssued))
	}
}

func TestAnOwnLicenceEndsAMismatchedOne(t *testing.T) {
	p := newProvidedWorld(t)
	home, _ := p.home()
	client := p.node("client")
	id := p.provideTo(home, client, "Harbour Dental")
	membership := home.membershipID(id)
	home.exec(`UPDATE msp_fleet_licences SET reason = 'mismatch'`)
	p.activate(client, licensetest.Licence{Plan: "pro", Grace: 30})
	client.report()
	home.sync()
	if r := p.portal.row(membership); r.state != "ended" || r.reason != endOwnLicence {
		t.Fatalf("%+v", r)
	}
}

func TestOnlyAWorkingOwnLicenceEndsTheProvidedOne(t *testing.T) {
	p := newProvidedWorld(t)
	home, _ := p.home()
	client := p.node("client")
	id := p.provideTo(home, client, "Harbour Dental")
	token := client.secretOf()
	number := client.current().ReportNumber
	for _, state := range []license.State{license.StateReadOnly, license.StateInvalid, license.StateUnlicensed} {
		number++
		sum := testSummary()
		sum.Licence = licenceInfo{State: string(state), Owner: ownerOwn}
		if out := home.public(reportPath, token, reportRequest{Number: number, ID: randomText(reportIDBytes), Summary: sum}); out.status != 200 {
			t.Fatalf("report: %d %s", out.status, out.body)
		}
		if home.count(`SELECT COUNT(*) FROM msp_fleet_licences WHERE want = 'end'`) != 0 {
			t.Fatalf("an own licence that is %s ended the provided one", state)
		}
	}
	home.wantLicenceState(id, licenceIssued, nil)
}

func TestAnEndWithoutARowIsStillSent(t *testing.T) {
	for name, c := range map[string]struct {
		end    func(p *providedWorld, home, client *node, id string)
		reason string
	}{
		"removed": {func(_ *providedWorld, home, _ *node, id string) { home.must(200, "DELETE", "/fleet/clients/"+id, nil) }, reasonRemoved},
		"not ours": {func(_ *providedWorld, home, _ *node, id string) {
			home.must(200, "POST", "/fleet/clients/"+id+"/not-ours", map[string]string{"membership_id": home.membershipID(id)})
		}, reasonRemoved},
		"left": {func(_ *providedWorld, _, client *node, _ string) {
			client.exec(`UPDATE msp_fleet_licence_requests SET licence_id = NULL, activation_id = NULL`)
			client.must(200, "POST", "/fleet-membership/leave", nil)
			client.exec(`UPDATE msp_fleet_homes SET next_at = '2000-01-01' WHERE next_at IS NOT NULL`)
			client.send("", "")
		}, reasonLeft},
		"replaced": {func(p *providedWorld, home, _ *node, id string) {
			code := home.must(201, "POST", "/fleet/clients/"+id+"/code", map[string]any{"confirms_itself": true, "provide_licence": false}).json["code"].(string)
			p.node("rebuilt").mustJoin(code)
		}, reasonReplaced},
		"own licence": {func(p *providedWorld, _, client *node, _ string) {
			p.activate(client, licensetest.Licence{Plan: "pro", Grace: 30})
			client.report()
		}, endOwnLicence},
	} {
		t.Run(name, func(t *testing.T) {
			p := newProvidedWorld(t)
			home, _ := p.home()
			client := p.node("client")
			id := p.provideTo(home, client, "Harbour Dental")
			membership := home.membershipID(id)
			client.report()
			home.exec(`DELETE FROM msp_fleet_licences`)
			c.end(p, home, client, id)
			home.sync()
			if r := p.portal.row(membership); r.state != "ended" || r.reason != c.reason || p.ls.StatusOf(r.licence) != "suspended" {
				t.Fatalf("at the portal: %+v, licence %s", r, p.ls.StatusOf(r.licence))
			}
			if home.audits(auditLicenceEnded) != 1 {
				t.Errorf("%d audit entries", home.audits(auditLicenceEnded))
			}
		})
	}
	t.Run("never had one", func(t *testing.T) {
		p := newProvidedWorld(t)
		home, _ := p.home()
		client := p.node("client")
		id, code := home.addClient("Harbour Dental", true)
		client.mustJoin(code)
		client.report()
		home.must(200, "DELETE", "/fleet/clients/"+id, nil)
		if n := home.count(`SELECT COUNT(*) FROM msp_fleet_licences`); n != 0 {
			t.Fatalf("%d rows", n)
		}
	})
}

func TestASyncWhileTheClockWasAheadStopsNothing(t *testing.T) {
	p := newProvidedWorld(t)
	home, _ := p.home()
	client, waiting := p.node("client"), p.node("waiting")
	id := p.provideTo(home, client, "Harbour Dental")
	second, code := home.addProvided("Second", true)
	waiting.mustJoin(code)
	waiting.report()
	membership := home.membershipID(id)
	p.portal.with(func() { p.portal.waitFor = "overdue" })
	home.exec(`UPDATE msp_fleet_family SET not_before = NULL, family_due_at = NULL`)
	home.exec(`UPDATE msp_fleet_licences SET no_claim_before = NOW() + INTERVAL '20 days'`)
	ahead := 20 * 24 * time.Hour
	clock.Add(int64(ahead))
	home.syncIfDue("")
	clock.Add(-int64(ahead))
	home.wantLicenceState(second, licenceWaiting, "overdue")
	p.portal.with(func() { p.portal.waitFor = "" })
	if got := home.notice(); got != noticeUnknown {
		t.Errorf("an answer from the future counts: %v", got)
	}
	home.must(200, "DELETE", "/fleet/clients/"+id, nil)
	waiting.report()
	home.syncIfDue("")
	if r := p.portal.row(membership); r.state != "ended" {
		t.Fatalf("the end was not sent: %+v", r)
	}
	home.wantLicenceState(second, licenceIssued, nil)
	if p.portal.last()["family"] != true || home.notice() != nil {
		t.Errorf("total asked for: %v, notice %v", p.portal.last()["family"], home.notice())
	}
	waiting.exec(`UPDATE msp_fleet_licence_requests SET next_try_at = NOW() + INTERVAL '20 days'`)
	waiting.report()
	home.sync()
	waiting.report()
	if got := waiting.memberLicence(); got != "installed <nil>" {
		t.Errorf("a member whose own clock was ahead: %s", got)
	}
}

func TestOpeningThePageDuringOtherSyncs(t *testing.T) {
	p := newProvidedWorld(t)
	home, _ := p.home()
	client := p.node("client")
	id := p.provideTo(home, client, "Harbour Dental")
	p.portal.with(func() { p.portal.hosts[home.membershipID(id)] = 118 })
	home.exec(`UPDATE msp_fleet_family SET read_at = NOW() - INTERVAL '40 minutes', asked_at = NOW() - INTERVAL '40 minutes', family_due_at = NOW() + INTERVAL '20 minutes'`)
	home.exec(`UPDATE msp_fleet_licences SET next_sync_at = NOW() - INTERVAL '1 minute'`)
	home.sync()
	if p.portal.last()["family"] != false {
		t.Fatal("this sync was meant for one client only")
	}
	home.notice()
	home.sync()
	if v := home.must(200, "GET", "/fleet/clients", nil); v.get("family.hosts") != 130.0 {
		t.Fatalf("an old total after opening the page: %v", v.get("family.hosts"))
	}
	p.portal.with(func() { p.portal.noFamily = true })
	home.exec(`UPDATE msp_fleet_family SET read_at = NOW() - INTERVAL '40 minutes'`)
	calls := p.portal.count()
	home.notice()
	home.sync()
	if p.portal.count() != calls {
		t.Fatal("asked twice within ten minutes")
	}
}

func TestANewCodeDoesNotChangeWhatTheCurrentMemberWasPromised(t *testing.T) {
	p := newProvidedWorld(t)
	home, _ := p.home()
	client := p.node("client")
	id, code := home.addProvided("Harbour Dental", false)
	client.mustJoin(code)
	client.report()
	home.must(201, "POST", "/fleet/clients/"+id+"/code", map[string]any{"provide_licence": false})
	home.must(200, "DELETE", "/fleet/clients/"+id+"/code", nil)
	home.confirm(id)
	client.report()
	home.sync()
	client.report()
	if got := client.memberLicence(); got != "installed <nil>" {
		t.Fatalf("the member that was promised a licence: %s", got)
	}

	other := p.node("other")
	id, code = home.addClient("Without", false)
	other.mustJoin(code)
	home.must(201, "POST", "/fleet/clients/"+id+"/code", map[string]any{"provide_licence": true})
	home.confirm(id)
	other.report()
	if other.must(200, "GET", "/fleet-membership", nil).json["licence"] != nil || home.licence(id) != nil {
		t.Fatal("a later code gave the current member a licence")
	}
}

func TestAMemberMissingInTheAnswerWaits(t *testing.T) {
	p := newProvidedWorld(t)
	home, _ := p.home()
	client := p.node("client")
	id, code := home.addProvided("Harbour Dental", true)
	client.mustJoin(code)
	client.report()
	p.portal.refuseWith(200, `{"members":[],"family":null}`)
	home.sync()
	calls := p.portal.count()
	for range 3 {
		home.sync()
	}
	home.wantLicenceState(id, licenceQueued, nil)
	if p.portal.count() != calls || home.count(`SELECT COUNT(*) FROM msp_fleet_licences WHERE failures = 1 AND next_sync_at > NOW()`) != 1 {
		t.Fatalf("a row without an answer goes out again without a pause: %d calls", p.portal.count()-calls)
	}
	p.portal.accept()
	advance(t, maxSyncPause+time.Minute)
	client.report()
	home.sync()
	client.report()
	if got := client.memberLicence(); got != "installed <nil>" {
		t.Fatal(got)
	}
}

func TestTheLicenceServiceCannotStopTheHomeForLong(t *testing.T) {
	p := newProvidedWorld(t)
	home, _ := p.home()
	home.addProvided("Harbour Dental", false)
	p.ls.With(func() {
		p.ls.Refuse["/v1/install-proofs"] = licensetest.Refusal{Status: 429, Code: "rate_limited", Retry: 30 * 24 * 60 * 60}
	})
	home.sync()
	if got := home.waits(); got != maxRetryAfter {
		t.Fatalf("waits %s", got)
	}
}
