package fleet

import (
	"net/http"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licensetest"
)

func TestLeavingGivesTheLicenceBack(t *testing.T) {
	for name, c := range map[string]struct {
		homeDown, licencesDown bool
	}{"everything up": {}, "home down": {homeDown: true}, "licence server down": {licencesDown: true}, "both down": {true, true}} {
		t.Run(name, func(t *testing.T) {
			p := newProvidedWorld(t)
			home, _ := p.home()
			client := p.node("client")
			id := p.provideTo(home, client, "Harbour Dental")
			membership := home.membershipID(id)
			licence := p.portal.row(membership).licence
			address := world.addrs[home.host]
			if c.homeDown {
				home.goDown()
			}
			if c.licencesDown {
				p.ls.With(func() { p.ls.Refuse["/v1/release"] = licensetest.Refusal{Status: 502} })
			}
			client.must(200, "POST", "/fleet-membership/leave", nil)
			if client.heldLicence() != "" || client.count(`SELECT COUNT(*) FROM msp_fleet_licence_requests WHERE secret_enc IS NOT NULL OR release_due`) != 0 {
				t.Fatalf("still holds %q", client.heldLicence())
			}
			if got := p.ls.StatusOf(licence); (got == "revoked") == c.licencesDown {
				t.Fatalf("at the licence server: %s", got)
			}
			world.set(home.host, address)
			client.exec(`UPDATE msp_fleet_homes SET next_at = '2000-01-01'`)
			client.send("", "")
			home.wantStatus(id, statusLeft)
			home.sync()
			if r := p.portal.row(membership); r.state != "ended" || r.reason != reasonLeft || p.ls.StatusOf(licence) == "active" {
				t.Fatalf("at the portal: %+v, licence %s", r, p.ls.StatusOf(licence))
			}
		})
	}
}

func TestAReleaseIsFinishedAfterARestart(t *testing.T) {
	p := newProvidedWorld(t)
	home, _ := p.home()
	client := p.node("client")
	id := p.provideTo(home, client, "Harbour Dental")
	licence := p.portal.row(home.membershipID(id)).licence
	// The process stopped after the membership ended and before the licence was released.
	client.exec(`UPDATE msp_fleet_licence_requests SET secret_enc = NULL, release_due = true`)
	client.exec(`UPDATE msp_fleet_homes SET state = 'ended', ended_at = NOW(), ended_reason = 'left', token_enc = NULL, next_at = NULL`)
	client.send("", "")
	if client.heldLicence() != "" || p.ls.StatusOf(licence) != "revoked" || client.count(`SELECT COUNT(*) FROM msp_fleet_licence_requests WHERE release_due`) != 0 {
		t.Fatalf("holds %q, licence %s", client.heldLicence(), p.ls.StatusOf(licence))
	}
}

func TestALateReleaseSparesTheNextFleetsLicence(t *testing.T) {
	p := newProvidedWorld(t)
	first, _ := p.home()
	client := p.node("client")
	p.provideTo(first, client, "Harbour Dental")
	client.exec(`UPDATE msp_fleet_licence_requests SET secret_enc = NULL, release_due = true`)
	client.exec(`UPDATE msp_fleet_homes SET state = 'ended', ended_at = NOW(), ended_reason = 'left', token_enc = NULL, next_at = NULL`)
	client.exec(`CREATE TABLE later AS SELECT home_id, licence_id, activation_id FROM msp_fleet_licence_requests`)
	second := p.node("second")
	p.activate(second, licensetest.Licence{Plan: "msp", Modules: []string{"core", "msp"}, Grace: 14})
	client.exec(`UPDATE msp_fleet_licence_requests SET release_due = false`)
	id := p.provideTo(second, client, "Harbour Dental")
	client.exec(`UPDATE msp_fleet_licence_requests r SET release_due = true FROM later l WHERE l.home_id = r.home_id`)
	client.report()
	if want := p.portal.row(second.membershipID(id)).licence; client.heldLicence() != want.ID || p.ls.StatusOf(want) != "active" {
		t.Fatalf("holds %q, want %q, which is %s", client.heldLicence(), want.ID, p.ls.StatusOf(want))
	}
}

func TestLeavingWhileTheClaimIsRedeemed(t *testing.T) {
	p := newProvidedWorld(t)
	home, _ := p.home()
	client := p.node("client")
	id, code := home.addProvided("Harbour Dental", true)
	client.mustJoin(code)
	client.report()
	home.sync()
	left := make(chan reply, 1)
	p.ls.With(func() {
		p.ls.After["/v1/claims/redeem"] = func() {
			go func() { left <- client.api("POST", "/fleet-membership/leave", nil) }()
			for client.state() != stateNone {
			}
		}
	})
	client.report()
	if out := <-left; out.status != 200 {
		t.Fatalf("leave: %d %s", out.status, out.body)
	}
	licence := p.portal.row(home.membershipID(id)).licence
	if licence == nil {
		licence = p.portal.rows[home.lastMembership(id)].licence
	}
	if client.heldLicence() != "" || p.ls.StatusOf(licence) == "active" && p.portal.row(home.lastMembership(id)).state != "issued" {
		t.Fatalf("left with %q, licence %s", client.heldLicence(), p.ls.StatusOf(licence))
	}
	if p.ls.StatusOf(licence) != "revoked" {
		t.Fatalf("the licence is %s", p.ls.StatusOf(licence))
	}
}

func (n *node) lastMembership(clientID string) string {
	n.t.Helper()
	var id string
	n.scan(`SELECT id FROM msp_fleet_members WHERE client_id = $1 ORDER BY joined_at DESC LIMIT 1`, []any{clientID}, &id)
	return id
}

func TestRemovedMembersKeepTheirLicenceUntilItRunsOut(t *testing.T) {
	for name, end := range map[string]func(home *node, id string){
		"removed": func(home *node, id string) { home.must(200, "DELETE", "/fleet/clients/"+id, nil) },
		"not ours": func(home *node, id string) {
			home.must(200, "POST", "/fleet/clients/"+id+"/not-ours", map[string]string{"membership_id": home.membershipID(id)})
		},
	} {
		t.Run(name, func(t *testing.T) {
			p := newProvidedWorld(t)
			home, _ := p.home()
			client := p.node("client")
			id := p.provideTo(home, client, "Harbour Dental")
			membership, held := home.membershipID(id), client.heldLicence()
			end(home, id)
			home.sync()
			if r := p.portal.row(membership); r.state != "ended" || r.reason != reasonRemoved || p.ls.StatusOf(r.licence) != "suspended" {
				t.Fatalf("at the portal: %+v", r)
			}
			client.report()
			if client.state() != stateNone || client.heldLicence() != held || p.ls.Count("/v1/release") != 0 || client.count(`SELECT COUNT(*) FROM msp_fleet_licence_requests WHERE secret_enc IS NOT NULL OR release_due`) != 0 {
				t.Fatalf("holds %q, want %q, %d releases", client.heldLicence(), held, p.ls.Count("/v1/release"))
			}
			if home.audits(auditLicenceEnded) != 1 {
				t.Fatalf("%d audit entries", home.audits(auditLicenceEnded))
			}
		})
	}
}

func TestARejoinEndsTheOldLicenceAndGetsANewOne(t *testing.T) {
	p := newProvidedWorld(t)
	home, _ := p.home()
	client := p.node("client")
	id := p.provideTo(home, client, "Harbour Dental")
	old := home.membershipID(id)
	out := home.must(201, "POST", "/fleet/clients/"+id+"/code", map[string]any{"confirms_itself": true})
	if out.get("client.provide_licence") != true {
		t.Fatalf("a new code without a choice changed it: %s", out.body)
	}
	rebuilt := p.node("rebuilt")
	rebuilt.mustJoin(out.json["code"].(string))
	rebuilt.report()
	home.sync()
	rebuilt.report()
	if r := p.portal.row(old); r.state != "ended" || r.reason != reasonReplaced {
		t.Fatalf("the old one: %+v", r)
	}
	if rebuilt.memberLicence() != "installed <nil>" || home.membershipID(id) == old {
		t.Fatalf("the new one: %s", rebuilt.memberLicence())
	}
	home.wantLicenceState(id, licenceIssued, nil)
	out = home.must(201, "POST", "/fleet/clients/"+id+"/code", map[string]any{"confirms_itself": true, "provide_licence": false})
	if out.get("client.provide_licence") != false {
		t.Fatalf("%s", out.body)
	}
	if l := rebuilt.must(200, "GET", "/fleet-membership", nil).get("licence.state"); l != "installed" {
		t.Fatalf("a new code changed the licence of the current member: %v", l)
	}
	third := p.node("third")
	if l := third.must(200, "POST", "/fleet-membership/lookup", map[string]string{"code": out.json["code"].(string)}); l.json["licence_included"] != false {
		t.Fatalf("lookup: %s", l.body)
	}
	third.mustJoin(out.json["code"].(string))
	third.report()
	if v := third.must(200, "GET", "/fleet-membership", nil); v.json["licence"] != nil || home.licence(id) != nil {
		t.Fatalf("asks although nothing was offered: %s", v.body)
	}
}

func TestAnAnswerThatArrivesAfterTheMemberLeft(t *testing.T) {
	p := newProvidedWorld(t)
	home, _ := p.home()
	client := p.node("client")
	id, code := home.addProvided("Harbour Dental", true)
	client.mustJoin(code)
	client.report()
	membership := home.membershipID(id)
	p.portal.with(func() {
		p.portal.before = func() { home.must(200, "DELETE", "/fleet/clients/"+id, nil) }
	})
	home.sync()
	var want, state string
	home.scan(`SELECT want, state FROM msp_fleet_licences WHERE claim_code IS NULL`, nil, &want, &state)
	if want != wantEnd || state != licenceQueued {
		t.Fatalf("the late answer won: %s %s", want, state)
	}
	p.portal.with(func() { p.portal.before = nil })
	home.sync()
	if r := p.portal.row(membership); r.state != "ended" || p.ls.StatusOf(r.licence) != "suspended" {
		t.Fatalf("at the portal: %+v", r)
	}
	home.scan(`SELECT want, state FROM msp_fleet_licences WHERE next_sync_at IS NULL`, nil, &want, &state)
	if state != licenceEnded {
		t.Fatalf("on the home: %s", state)
	}
}

func TestAWrongSecretOrPortalClaimInstallsNothing(t *testing.T) {
	p := newProvidedWorld(t)
	home, _ := p.home()
	client := p.node("client")
	community := p.activate(client, licensetest.Licence{Plan: "community"})
	_, code := home.addProvided("Harbour Dental", true)
	client.mustJoin(code)
	client.report()
	home.sync()
	install, _ := client.lic.InstallID(t.Context())
	portal := p.ls.Add(licensetest.Licence{Plan: "pro", Install: install})
	stolen := p.ls.Add(licensetest.Licence{Plan: "msp_client", Install: install, SecretHash: hashToken("the home's own secret")})
	for i, l := range []*licensetest.Licence{portal, stolen, portal} {
		home.exec(`UPDATE msp_fleet_licences SET claim_code = $1, claim_received_at = NOW()`, p.ls.Claim(l, install))
		client.report()
		if client.heldLicence() != community.ID || p.ls.Count("/v1/claims/redeem") != i+1 {
			t.Fatalf("try %d: holds %q after %d claims", i, client.heldLicence(), p.ls.Count("/v1/claims/redeem"))
		}
	}
	if got := client.memberLicence(); got != "on_its_way "+tryClaimRefused {
		t.Fatalf("after three refusals: %s", got)
	}
	home.exec(`UPDATE msp_fleet_licences SET claim_code = $1, claim_received_at = NOW()`, p.ls.Claim(portal, install))
	client.report()
	if p.ls.Count("/v1/claims/redeem") != 3 || home.audits(auditLicenceHandedOver) != 3 {
		t.Fatal("a member that waits got another code")
	}
}

func TestServersOutsideAFleetSendNothing(t *testing.T) {
	p := newProvidedWorld(t)
	alone := p.node("alone")
	p.activate(alone, licensetest.Licence{Plan: "msp", Modules: []string{"core", "msp"}, Grace: 14})
	calls, dials := p.ls.Total(), world.dials.Load()
	alone.must(200, "GET", "/fleet/clients", nil)
	alone.must(200, "GET", "/fleet-membership", nil)
	alone.send("", "")
	alone.syncIfDue("")
	sweep := testUnit.sweeper(alone.options(), alone.lic, "")
	if err := sweep.ProcessTask(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	if p.ls.Total() != calls || p.portal.count() != 0 || world.dials.Load() != dials {
		t.Fatalf("%d calls to the licence server, %d to the portal, %d dials", p.ls.Total()-calls, p.portal.count(), world.dials.Load()-dials)
	}
	member, plainHome := p.node("member"), newNode(t, "plain", "core", "msp")
	_, code := plainHome.addClient("Harbour Dental", true)
	member.mustJoin(code)
	calls = p.ls.Total()
	var bodies strings.Builder
	plainHome.recordBodies(&bodies)
	member.report()
	if p.ls.Total() != calls || p.portal.count() != 0 || strings.Contains(bodies.String(), "licence_request") {
		t.Fatalf("a member without a provided licence: %s", bodies.String())
	}
}

func TestOlderHomeWithoutLicences(t *testing.T) {
	client := newNode(t, "client")
	serveTLS(t, "older.example.test", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, joinPath) {
			_, _ = w.Write([]byte(`{"membership_id":"5a0c0c3e-6f0a-4a63-9a53-6f0f4d3c1f10","name":"Example MSP","report_interval":300}`))
			return
		}
		_, _ = w.Write([]byte(`{"report_interval":300,"claim":"` + randomText(secretBytes) + `"}`))
	}), nil)
	text, _ := newJoinCode("older.example.test")
	client.mustJoin(text)
	client.report()
	if v := client.must(200, "GET", "/fleet-membership", nil); v.json["licence"] != nil || client.current().ReportNumber != 1 {
		t.Fatalf("%s", v.body)
	}
}
