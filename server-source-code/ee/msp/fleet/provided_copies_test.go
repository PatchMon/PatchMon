package fleet

import (
	"context"
	"slices"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licensetest"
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
