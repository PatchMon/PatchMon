package fleet

import (
	"context"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licensetest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
)

func (n *node) becomeACopy() {
	n.t.Helper()
	n.exec(`UPDATE msp_fleet_homes SET cluster_id = 'the original'`)
}

func (n *node) tellTheHome() {
	n.t.Helper()
	n.exec(`UPDATE msp_fleet_homes SET next_at = '2000-01-01' WHERE next_at IS NOT NULL`)
	n.send("", "")
}

func TestNothingOnACopyEndsTheLicenceOfTheOriginal(t *testing.T) {
	leave := func(_ *providedWorld, client *node) { client.must(200, "POST", "/fleet-membership/leave", nil) }
	connect := func(p *providedWorld, client *node) {
		install, _ := client.lic.InstallID(context.Background())
		own := p.ls.Add(licensetest.Licence{Plan: "pro", Grace: 30})
		if err := client.lic.RedeemClaim(context.Background(), "", p.ls.Claim(own, install), true); err != nil || client.heldLicence() != own.ID {
			client.t.Fatalf("claim: %v, holds %q", err, client.heldLicence())
		}
	}
	for name, c := range map[string]struct {
		drop  func(p *providedWorld, client *node)
		keeps bool
	}{
		"Leave fleet":       {leave, false},
		"Connect my server": {connect, false},
		"a key":             {func(p *providedWorld, client *node) { p.activate(client, licensetest.Licence{Plan: "pro", Grace: 30}) }, false},
		"a file": {func(_ *providedWorld, client *node) {
			licenceFor(client.t, context.Background(), client.lic, "Harbour Dental", "core")
		}, false},
		"Remove licence": {func(_ *providedWorld, client *node) {
			for _, localOnly := range []bool{false, true} {
				if out := client.api("POST", "/license/release", map[string]bool{"local_only": localOnly}); out.status != 409 || out.code() != "leave_fleet_instead" {
					client.t.Fatalf("release: %d %s", out.status, out.body)
				}
			}
		}, true},
		"a release that waited when the copy was made": {func(_ *providedWorld, client *node) {
			client.exec(`UPDATE msp_fleet_licence_requests SET secret_enc = NULL, release_due = true`)
			client.exec(`UPDATE msp_fleet_homes SET state = 'ended', ended_at = NOW(), ended_reason = 'left', token_enc = NULL, next_at = NULL`)
			client.send("", "")
			if client.heldLicence() != "" {
				client.t.Fatal("the licence is still installed here")
			}
		}, false},
		"Connect my server after leaving": {func(p *providedWorld, client *node) {
			client.exec(`UPDATE msp_fleet_homes SET state = 'ended', ended_at = NOW(), ended_reason = 'removed', token_enc = NULL, next_at = NULL`)
			connect(p, client)
		}, false},
		"the licence of another fleet": {func(p *providedWorld, client *node) {
			client.exec(`UPDATE msp_fleet_homes SET state = 'ended', ended_at = NOW(), ended_reason = 'removed', token_enc = NULL, next_at = NULL`)
			second, _ := p.newHome("second")
			second.portalAnswered()
			p.provideTo(second, client, "Harbour Dental")
		}, false},
	} {
		for _, isCopy := range []bool{true, false} {
			t.Run(map[bool]string{true: "copy: ", false: "original: "}[isCopy]+name, func(t *testing.T) {
				p := newProvidedWorld(t)
				home, _ := p.home()
				client := p.node("client")
				id := p.provideTo(home, client, "Harbour Dental")
				membership := home.membershipID(id)
				licence := p.portal.row(membership).licence
				if isCopy {
					client.becomeACopy()
				}
				c.drop(p, client)
				client.tellTheHome()
				home.sync()
				alive := p.ls.StatusOf(licence) == "active" && !slices.Contains(p.ls.Releases, licence.ID) && p.portal.row(membership).state == licenceIssued
				if want := isCopy || c.keeps; alive != want {
					t.Fatalf("the licence is %s, released %v, at the portal %s", p.ls.StatusOf(licence), p.ls.Releases, p.portal.row(membership).state)
				}
			})
		}
	}
}

func TestACopyThatLeavesDuringAClaimKeepsTheLicenceAlive(t *testing.T) {
	p := newProvidedWorld(t)
	home, _ := p.home()
	client := p.node("client")
	id, code := home.addProvided("Harbour Dental", true)
	client.mustJoin(code)
	client.report()
	home.sync()
	client.becomeACopy()
	left := make(chan reply, 1)
	p.ls.With(func() {
		p.ls.After["/v1/claims/redeem"] = func() {
			go func() { left <- client.api("POST", "/fleet-membership/leave", nil) }()
			for client.state() != stateNone {
			}
		}
	})
	client.report()
	if out := <-left; out.status != 200 || out.get("last.home_told") != false {
		t.Fatalf("leave: %d %s", out.status, out.body)
	}
	licence := p.portal.row(home.membershipID(id)).licence
	if client.heldLicence() != "" || p.ls.StatusOf(licence) != "active" || p.ls.Count("/v1/release") != 0 {
		t.Fatalf("holds %q, licence %s, %d releases", client.heldLicence(), p.ls.StatusOf(licence), p.ls.Count("/v1/release"))
	}
}

func TestSettleCluster(t *testing.T) {
	now := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) pgtype.Timestamp { return pgtime.From(now.Add(-d)) }
	row := func(next *string, since, last pgtype.Timestamp) db.MspFleetHome {
		return db.MspFleetHome{ClusterID: textOrNil("old"), NewClusterID: next, NewClusterSince: since, LastOkAt: last}
	}
	moving, none, recent := textOrNil("new"), pgtype.Timestamp{}, ago(5*time.Minute)
	for name, c := range map[string]struct {
		row       db.MspFleetHome
		cluster   string
		own, next string
		since     pgtype.Timestamp
	}{
		"same cluster":                     {row(nil, none, recent), "old", "old", "", none},
		"back on the same cluster":         {row(moving, ago(time.Hour), recent), "old", "old", "", none},
		"joined before this was saved":     {db.MspFleetHome{LastOkAt: recent}, "new", "", "", none},
		"first report":                     {row(nil, none, recent), "new", "old", "new", ago(0)},
		"almost a day":                     {row(moving, ago(movedAfter-time.Second), recent), "new", "old", "new", ago(movedAfter - time.Second)},
		"a day":                            {row(moving, ago(movedAfter), recent), "new", "new", "", none},
		"a day, last report just in time":  {row(moving, ago(movedAfter), ago(movedPause)), "new", "new", "", none},
		"a day with a gap":                 {row(moving, ago(movedAfter), ago(movedPause+time.Second)), "new", "old", "new", ago(movedAfter - movedPause - time.Second)},
		"a day beside the gap":             {row(moving, ago(movedAfter+10*time.Hour), ago(10*time.Hour)), "new", "new", "", none},
		"a day, clock set back":            {row(moving, ago(movedAfter), ago(-time.Minute)), "new", "old", "new", ago(0)},
		"a day, but on yet another":        {row(moving, ago(movedAfter), recent), "third", "old", "third", ago(0)},
		"a day without a readable cluster": {row(textOrNil(""), ago(movedAfter), recent), "", "", "", none},
	} {
		own, next, since := settleCluster(c.row, c.cluster, now)
		if deref(own) != c.own || deref(next) != c.next || since != c.since {
			t.Errorf("%s: %q %q %v, want %q %q %v", name, deref(own), deref(next), since, c.own, c.next, c.since)
		}
	}
}

func (n *node) onItsOwnCluster() bool {
	n.t.Helper()
	return deref(n.current().ClusterID) == n.cluster()
}

func (n *node) reportHourly(hours int) {
	n.t.Helper()
	for range hours {
		advance(n.t, time.Hour)
		n.report()
	}
}

func TestAMovedServerIsItselfAgainAfterADay(t *testing.T) {
	p := newProvidedWorld(t)
	home, _ := p.home()
	client := p.node("client")
	id := p.provideTo(home, client, "Harbour Dental")
	membership := home.membershipID(id)
	client.becomeACopy()
	client.report()
	client.reportHourly(23)
	if client.onItsOwnCluster() {
		t.Fatal("moved after less than a day")
	}
	own := p.activate(client, licensetest.Licence{Plan: "pro", Grace: 30})
	client.report()
	home.sync()
	if p.portal.row(membership).state != licenceIssued {
		t.Fatal("the provided licence ended before the server counted as moved")
	}
	client.reportHourly(2)
	home.sync()
	if r := p.portal.row(membership); !client.onItsOwnCluster() || r.state != licenceEnded || r.reason != endOwnLicence || client.heldLicence() != own.ID {
		t.Fatalf("on its own cluster %v, at the portal %s %s", client.onItsOwnCluster(), r.state, r.reason)
	}
	if out := client.must(200, "POST", "/fleet-membership/leave", nil); out.get("last.home_told") != true {
		t.Fatalf("%s", out.body)
	}
	client.tellTheHome()
	home.wantStatus(id, reasonLeft)
}

func TestTheDayOfAMovedServerStartsAgain(t *testing.T) {
	for name, c := range map[string]struct {
		disturb func(home, client *node)
		again   bool
	}{
		"after a refusal": {func(home, client *node) {
			home.intercept(func(w http.ResponseWriter, _ *http.Request, _ http.Handler) {
				writeError(w, http.StatusForbidden, codeRefusedByHome, "Request refused")
			})
			client.report()
			home.direct()
		}, true},
		"not when the home is away for an hour": {func(home, client *node) {
			home.intercept(func(w http.ResponseWriter, _ *http.Request, _ http.Handler) { w.WriteHeader(http.StatusBadGateway) })
			client.report()
			home.direct()
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			home, client, _ := joined(t)
			client.becomeACopy()
			client.report()
			client.reportHourly(20)
			c.disturb(home, client)
			client.reportHourly(5)
			if got := client.onItsOwnCluster(); got == c.again {
				t.Fatalf("25 hours after the first report on its own cluster: %v", got)
			}
			client.reportHourly(18)
			if c.again && client.onItsOwnCluster() {
				t.Fatal("moved less than a day after the disturbance")
			}
			client.reportHourly(3)
			if !client.onItsOwnCluster() {
				t.Fatal("never moved")
			}
		})
	}
}

func TestAMovedServerThatIsOffAtNightSettles(t *testing.T) {
	p := newProvidedWorld(t)
	home, _ := p.home()
	client := p.node("client")
	id := p.provideTo(home, client, "Harbour Dental")
	membership := home.membershipID(id)
	client.becomeACopy()
	client.report()
	p.activate(client, licensetest.Licence{Plan: "pro", Grace: 30})
	client.reportHourly(12)
	advance(t, 11*time.Hour)
	client.reportHourly(1)
	if v := home.clientView(id); v.get("client.member.summary.licence.owner") != unknown || client.onItsOwnCluster() {
		t.Fatalf("after twelve hours and a night: %s", v.body)
	}
	client.reportHourly(11)
	if client.onItsOwnCluster() {
		t.Fatal("the night counts as accepted")
	}
	client.reportHourly(2)
	home.sync()
	if r := p.portal.row(membership); !client.onItsOwnCluster() || r.state != licenceEnded || r.reason != endOwnLicence {
		t.Fatalf("on its own cluster %v, at the portal %s %s", client.onItsOwnCluster(), r.state, r.reason)
	}
}

func TestACopyThatWasOffDoesNotSettleOverTheOriginal(t *testing.T) {
	home, client, id := joined(t)
	client.report()
	client.becomeACopy()
	token, number := client.secretOf(), client.current().ReportNumber
	original := func() int {
		number++
		return home.public(reportPath, token, reportRequest{Number: number, ID: randomText(reportIDBytes), Summary: testSummary()}).status
	}
	client.reportHourly(12)
	original()
	home.must(200, "POST", "/fleet/clients/"+id+"/resume", map[string]any{"membership_id": home.membershipID(id)})
	if got := original(); got != 200 {
		t.Fatalf("the original after Resume: %d", got)
	}
	advance(t, 13*time.Hour)
	client.report()
	if client.onItsOwnCluster() {
		t.Fatal("settled with the hours it was off")
	}
	original()
	client.reportHourly(13)
	if client.onItsOwnCluster() {
		t.Fatal("settled beside the original")
	}
}

func TestAProvidedLicenceWithoutAFleetCanBeRemoved(t *testing.T) {
	for name, end := range map[string]func(home, client *node, id string){
		"removed by the MSP": func(home, client *node, id string) {
			home.must(200, "DELETE", "/fleet/clients/"+id, nil)
			client.report()
		},
		"left while it counted as a copy": func(_, client *node, _ string) {
			client.becomeACopy()
			client.must(200, "POST", "/fleet-membership/leave", nil)
		},
	} {
		t.Run(name, func(t *testing.T) {
			p := newProvidedWorld(t)
			home, _ := p.home()
			client := p.node("client")
			id := p.provideTo(home, client, "Harbour Dental")
			if v := client.must(200, "GET", "/license/status", nil); v.get("actions.release") != false {
				t.Fatalf("Remove licence is offered in the fleet: %s", v.body)
			}
			end(home, client, id)
			if v := client.must(200, "GET", "/license/status", nil); client.state() != stateNone || v.get("actions.release") != true {
				t.Fatalf("Remove licence is not offered without a fleet: %s", v.body)
			}
			out := client.api("POST", "/license/release", map[string]bool{"local_only": false})
			if out.status != 200 || client.heldLicence() != "" || p.ls.Count("/v1/release") != 0 {
				t.Fatalf("%d %s, holds %q, %d releases", out.status, out.body, client.heldLicence(), p.ls.Count("/v1/release"))
			}
		})
	}
}

func TestACopyBesideTheOriginalNeverCountsAsMoved(t *testing.T) {
	for name, copyFirst := range map[string]bool{"the copy reports first": true, "the original reports first": false} {
		t.Run(name, func(t *testing.T) {
			home, client, id := joined(t)
			client.report()
			client.becomeACopy()
			token, number := client.secretOf(), client.current().ReportNumber
			original := func() {
				if out := home.public(reportPath, token, reportRequest{Number: number + 1, ID: randomText(reportIDBytes), Summary: testSummary()}); out.status == 200 {
					number++
				}
			}
			for hour := range 30 {
				advance(t, time.Hour)
				for range 2 {
					if copyFirst {
						client.report()
						original()
					} else {
						original()
						client.report()
					}
				}
				if v := home.clientView(id); v.get("client.status") == statusPaused {
					home.must(200, "POST", "/fleet/clients/"+id+"/resume", map[string]any{"membership_id": home.membershipID(id)})
				}
				if client.onItsOwnCluster() {
					t.Fatalf("the copy counts as moved after %d hours", hour+1)
				}
			}
		})
	}
}
