package fleet

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licensetest"
)

func (n *node) cluster() string {
	n.t.Helper()
	id := n.lic.ClusterIdentifier(context.Background())
	if id == "" {
		n.t.Fatal("the cluster identifier cannot be read")
	}
	return id
}

func TestAServerIsACopyWhenOnlyTheClusterChanged(t *testing.T) {
	stored := db.MspFleetFamily{ClusterID: textOrNil("111"), ActivationID: textOrNil("act_1")}
	for _, c := range []struct {
		me     serverID
		f      db.MspFleetFamily
		copied bool
	}{
		{serverID{"111", "act_1", true}, stored, false},
		{serverID{"222", "act_1", true}, stored, true},
		{serverID{"", "act_1", true}, stored, true},
		{serverID{"222", "act_2", true}, stored, false},
		{serverID{"222", "act_2", false}, stored, true},
		{serverID{"111", "act_2", false}, stored, false},
		{serverID{"222", "act_2", false}, db.MspFleetFamily{}, false},
		{serverID{"222", "", true}, stored, false},
		{serverID{"222", "act_1", true}, db.MspFleetFamily{ActivationID: textOrNil("act_1")}, false},
		{serverID{"222", "act_1", true}, db.MspFleetFamily{}, false},
	} {
		if got := c.me.copied(c.f); got != c.copied {
			t.Errorf("%+v against %v %v: %v", c.me, c.f.ClusterID, c.f.ActivationID, got)
		}
	}
}

func TestACopyOfTheHomeSendsNothing(t *testing.T) {
	p := newProvidedWorld(t)
	home, own := p.home()
	client := p.node("client")
	id := p.provideTo(home, client, "Harbour Dental")
	membership := home.membershipID(id)
	saved := func() (cluster, activation string) {
		home.scan(`SELECT COALESCE(cluster_id, ''), COALESCE(activation_id, '') FROM msp_fleet_family`, nil, &cluster, &activation)
		return cluster, activation
	}
	first, _, _ := home.lic.Activation(context.Background())
	if cluster, activation := saved(); cluster != home.cluster() || activation != first || first == "" {
		t.Fatalf("saved %q %q", cluster, activation)
	}

	home.exec(`UPDATE msp_fleet_family SET cluster_id = 'the original'`)
	if got := home.notice(); got != noticeServerCopied {
		t.Fatalf("before the first sync: %v", got)
	}
	home.must(200, "DELETE", "/fleet/clients/"+id, nil)
	calls, proofs, warned := p.portal.count(), p.ls.Count("/v1/install-proofs"), strings.Count(logs.String(), "on another cluster")
	for range 3 {
		home.sync()
	}
	if p.portal.count() != calls || p.ls.Count("/v1/install-proofs") != proofs || p.portal.row(membership).state != licenceIssued {
		t.Fatalf("a copy called the portal %d times", p.portal.count()-calls)
	}
	if n := strings.Count(logs.String(), "on another cluster") - warned; n != 1 || home.waits() != syncEvery {
		t.Fatalf("%d warnings, next try in %s", n, home.waits())
	}
	if out := home.api("POST", "/fleet/clients", map[string]any{"name": "Offered", "provide_licence": true}); out.status != 409 || out.code() != "licences_unavailable" {
		t.Fatalf("a copy offers a licence: %d %s", out.status, out.body)
	}
	home.must(201, "POST", "/fleet/clients", map[string]any{"name": "Without"})

	if err := home.lic.Activate(context.Background(), "a person", own.Key); err != nil {
		t.Fatal(err)
	}
	if got := home.notice(); got != noticeUnknown {
		t.Fatalf("after the key was entered: %v", got)
	}
	p.portal.refuseWith(502, "")
	home.sync()
	if cluster, _ := saved(); cluster != "the original" {
		t.Fatalf("an answer that was no good saved %q", cluster)
	}
	p.portal.accept()
	home.sync()
	if cluster, activation := saved(); cluster != home.cluster() || activation == first || home.notice() != nil {
		t.Fatalf("saved %q %q, notice %v", cluster, activation, home.notice())
	}
	if r := p.portal.row(membership); r.state != licenceEnded || r.reason != reasonRemoved {
		t.Fatalf("what waited on the new cluster: %+v", r)
	}
}

func TestACopyOfTheHomeStaysOneWhenItActivatesByItself(t *testing.T) {
	p := newProvidedWorld(t)
	home, own := p.home()
	client := p.node("client")
	id := p.provideTo(home, client, "Harbour Dental")
	membership := home.membershipID(id)
	home.exec(`UPDATE msp_fleet_family SET cluster_id = 'the original'`)
	home.must(200, "DELETE", "/fleet/clients/"+id, nil)
	before, byPerson, _ := home.lic.Activation(context.Background())
	p.ls.With(func() { own.Token = "pma1_of_the_original" })
	if err := home.lic.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	after, _, _ := home.lic.Activation(context.Background())
	home.sync()
	if after == before || home.notice() != noticeServerCopied || p.portal.row(membership).state != licenceIssued {
		t.Fatalf("activation %s then %s (by a person %v), notice %v, at the portal %s", before, after, byPerson, home.notice(), p.portal.row(membership).state)
	}

	home.must(200, "POST", "/license/activate", map[string]string{"licence_key": own.Key})
	home.sync()
	if home.notice() != nil || p.portal.row(membership).state != licenceEnded {
		t.Fatalf("a home that moved, after its key was entered: notice %v, at the portal %s", home.notice(), p.portal.row(membership).state)
	}
	p.ls.With(func() { own.Token = "pma1_lost" })
	if err := home.lic.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	home.sync()
	if home.notice() != nil {
		t.Fatalf("it activated again by itself on its own cluster: notice %v", home.notice())
	}
}

func TestAHomeAsksAgainSoonAfterItsKeyWasEntered(t *testing.T) {
	p := newProvidedWorld(t)
	home, own := p.home()
	home.addClient("Without a licence", false)
	home.sync()
	home.exec(`UPDATE msp_fleet_family SET cluster_id = 'the original', family_due_at = NOW() + INTERVAL '50 minutes', page_opened = true`)
	home.sync()
	if err := home.lic.Activate(context.Background(), "a person", own.Key); err != nil {
		t.Fatal(err)
	}
	calls := p.portal.count()
	home.sync()
	if n := home.count(`SELECT COUNT(*) FROM msp_fleet_family WHERE notice IS NULL AND cluster_id = $1`, home.cluster()); n != 1 || p.portal.count() != calls+1 {
		t.Fatalf("nobody opened the page: %d calls after the key was entered", p.portal.count()-calls)
	}
}

func TestACopyOfAMemberLeavesOnlyHere(t *testing.T) {
	for name, c := range map[string]struct {
		cluster string
		copied  bool
	}{
		"copied":                       {"the original", true},
		"same cluster":                 {"", false},
		"joined before this was saved": {"NULL", false},
	} {
		t.Run(name, func(t *testing.T) {
			p := newProvidedWorld(t)
			home, _ := p.home()
			client := p.node("client")
			id := p.provideTo(home, client, "Harbour Dental")
			held, membership := client.heldLicence(), home.membershipID(id)
			if got := deref(client.current().ClusterID); got != client.cluster() {
				t.Fatalf("saved at the join: %q", got)
			}
			if c.cluster != "" {
				client.exec(`UPDATE msp_fleet_homes SET cluster_id = NULLIF($1, 'NULL')`, c.cluster)
			}
			client.report()
			if home.wantStatus(id, statusOK); client.state() != stateJoined {
				t.Fatal("a copy must go on reporting")
			}
			if v := client.must(200, "GET", "/fleet-membership", nil); v.json["leaves_only_here"] != c.copied {
				t.Fatalf("the page does not say what leaving does: %s", v.body)
			}
			out := client.must(200, "POST", "/fleet-membership/leave", nil)
			client.exec(`UPDATE msp_fleet_homes SET next_at = '2000-01-01' WHERE next_at IS NOT NULL`)
			client.send("", "")
			home.sync()
			if out.json["state"] != stateNone || out.get("last.reason") != reasonLeft || out.get("last.home_told") != !c.copied {
				t.Fatalf("left: %s", out.body)
			}
			row := p.portal.row(membership)
			if c.copied {
				if home.wantStatus(id, statusOK); row.state != licenceIssued || p.ls.StatusOf(row.licence) != "active" || client.heldLicence() != held || len(p.ls.Releases) != 0 {
					t.Fatalf("the copy ended the licence of the original: %+v, released %v", row, p.ls.Releases)
				}
				if client.count(`SELECT COUNT(*) FROM msp_fleet_homes WHERE token_enc IS NOT NULL`)+client.count(`SELECT COUNT(*) FROM msp_fleet_licence_requests WHERE secret_enc IS NOT NULL OR release_due`) != 0 {
					t.Fatal("the copy kept a secret of the original")
				}
				return
			}
			if home.wantStatus(id, reasonLeft); row.state != licenceEnded || p.ls.StatusOf(row.licence) != "revoked" || client.heldLicence() != "" {
				t.Fatalf("an ordinary leave: %+v", row)
			}
		})
	}
}

func TestAnUnreachableHomeCountsAsTold(t *testing.T) {
	home := newNode(t, "home", "core", "msp")
	client := newNode(t, "client")
	_, code := home.addClient("Harbour Dental", true)
	client.mustJoin(code)
	home.goDown()
	client.must(200, "POST", "/fleet-membership/leave", nil)
	client.send("", "")
	if v := client.must(200, "GET", "/fleet-membership", nil); v.get("last.home_told") != true {
		t.Fatalf("%s", v.body)
	}
}

func TestWhatTheCodeWasMadeWithCounts(t *testing.T) {
	p := newProvidedWorld(t)
	home, _ := p.home()
	with, codeWith := home.addProvided("With", true)
	without, codeWithout := home.addClient("Without", true)
	home.exec(`UPDATE msp_fleet_clients SET provide_licence = NOT provide_licence`)
	for _, c := range []struct {
		id, code string
		licence  bool
	}{{with, codeWith, true}, {without, codeWithout, false}} {
		client := p.node("client")
		if v := client.must(200, "POST", "/fleet-membership/lookup", map[string]string{"code": c.code}); v.json["licence_included"] != c.licence {
			t.Fatalf("lookup: %s", v.body)
		}
		client.mustJoin(c.code)
		client.report()
		home.sync()
		if (home.licence(c.id) != nil) != c.licence {
			t.Fatalf("made with a licence %v, got %v", c.licence, home.licence(c.id))
		}
	}
}

// aHome is a home that somebody else wrote: it answers what the test says.
type aHome struct {
	mu       sync.Mutex
	claim    string
	requests []*licenceRequest
}

func (h *aHome) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch {
	case strings.HasSuffix(r.URL.Path, lookupPath):
		_, _ = w.Write([]byte(`{"name":"Example MSP","confirms_itself":true,"licence_included":false,"expires_at":"2030-01-01T00:00:00Z"}`))
	case strings.HasSuffix(r.URL.Path, joinPath):
		_, _ = fmt.Fprintf(w, `{"membership_id":%q,"name":"Example MSP","report_interval":60,"licence_included":true}`, uuid.NewString())
	default:
		var req reportRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		h.requests = append(h.requests, req.LicenceRequest)
		_, _ = fmt.Fprintf(w, `{"report_interval":60,"claim":%q}`, h.claim)
	}
}

func (h *aHome) serve(t *testing.T) (code string) {
	host := "home-" + uuid.NewString()[:8] + ".example.test"
	serveTLS(t, host, h, nil)
	code, _ = newJoinCode(host)
	return code
}

func TestALicenceNobodyWasShownIsNotAskedFor(t *testing.T) {
	for name, c := range map[string]struct {
		body map[string]any
		asks bool
	}{
		"not shown": {map[string]any{"licence_included": false}, false},
		"not said":  {map[string]any{}, false},
		"shown":     {map[string]any{"licence_included": true}, true},
	} {
		t.Run(name, func(t *testing.T) {
			p := newProvidedWorld(t)
			client := p.node("client")
			community := p.activate(client, licensetest.Licence{Plan: "community"})
			h := &aHome{claim: randomText(secretBytes)}
			c.body["code"] = h.serve(t)
			out := client.must(200, "POST", "/fleet-membership/join", c.body)
			client.report()
			client.report()
			if out.json["state"] != stateJoined || (out.json["licence"] != nil) != c.asks || len(h.requests) != 2 {
				t.Fatalf("%d reports, %s", len(h.requests), out.body)
			}
			if asked := slices.ContainsFunc(h.requests, func(r *licenceRequest) bool { return r != nil }); asked != c.asks || (p.ls.Count("/v1/claims/redeem") > 0) != c.asks || client.heldLicence() != community.ID {
				t.Fatalf("asked %v, %d redeems, holds %s", asked, p.ls.Count("/v1/claims/redeem"), client.heldLicence())
			}
		})
	}
	client := newNode(t, "client")
	if out := client.api("POST", "/fleet-membership/lookup", map[string]any{"code": "x", "licence_included": true}); out.status != 400 || out.code() != "invalid_request" {
		t.Fatalf("lookup with a field it does not know: %d %s", out.status, out.body)
	}
}

func TestTheVariableFollowsTheAnswerOfTheHome(t *testing.T) {
	p := newProvidedWorld(t)
	client := p.node("client")
	h := &aHome{}
	client.send("", h.serve(t))
	if client.state() != stateJoined || client.count(`SELECT COUNT(*) FROM msp_fleet_licence_requests`) != 1 {
		t.Fatalf("%s without a request for a licence", client.state())
	}
}

func TestACodeThatIsRefusedAgainAndAgain(t *testing.T) {
	for name, change := range map[string]func(c *licensetest.ClaimCode){
		"claim_expired": func(c *licensetest.ClaimCode) { c.Expires = time.Now().Add(-time.Hour) },
		"claim_used":    func(c *licensetest.ClaimCode) { c.Used = true },
	} {
		t.Run(name, func(t *testing.T) {
			p := newProvidedWorld(t)
			client := p.node("client")
			h := &aHome{}
			client.mustJoin(h.serve(t))
			client.report()
			install, _ := client.lic.InstallID(context.Background())
			l := p.ls.Add(licensetest.Licence{Plan: license.ProvidedPlan, Install: install, SecretHash: h.requests[0].SecretHash})
			h.claim = p.ls.Claim(l, install)
			p.ls.With(func() { change(p.ls.Claims[h.claim]) })
			for range 10 {
				client.report()
			}
			if n := p.ls.Count("/v1/claims/redeem"); n != refusalsShown || client.memberLicence() != "on_its_way claim_refused" {
				t.Fatalf("%d redeems in ten reports, %s", n, client.memberLicence())
			}
			advance(t, time.Hour+time.Minute)
			for range 3 {
				client.report()
				advance(t, 30*time.Minute)
			}
			if n := p.ls.Count("/v1/claims/redeem"); n != refusalsShown+1 {
				t.Fatalf("%d redeems: the second wait is not longer than the first", n)
			}
		})
	}
}

func TestOnlyKnownWordsFromThePortalAreStored(t *testing.T) {
	for name, c := range map[string]struct {
		state, reason string
		stored        string
		failures      int
	}{
		"nul":            {licenceWaiting, "a\x00b", licenceWaiting, 0},
		"long":           {licenceWaiting, strings.Repeat("x", 600_000), licenceWaiting, 0},
		"a word":         {licenceWaiting, "added_later", licenceWaiting, 0},
		"a state":        {"added_later", "review", licenceQueued, 1},
		"a state with a": {"wait\x00ing", "", licenceQueued, 1},
	} {
		t.Run(name, func(t *testing.T) {
			p := newProvidedWorld(t)
			home, _ := p.home()
			client := p.node("client")
			id, code := home.addProvided("Harbour Dental", true)
			client.mustJoin(code)
			client.report()
			body, _ := json.Marshal(map[string]any{
				"members": []map[string]any{{"membership_id": home.membershipID(id), "state": c.state, "reason": c.reason}},
				"family": map[string]any{"read_at": time.Now().UTC(), "hosts": 99, "home_hosts": 1, "min_hosts": 1, "billed_hosts": 99, "pool": nil,
					"members": []map[string]any{{"membership_id": "a\x00b", "hosts": 1, "last_reported_at": nil, "suspended": false}}},
			})
			p.portal.refuseWith(200, string(body))
			home.sync()
			home.wantLicenceState(id, c.stored, nil)
			if home.count(`SELECT COUNT(*) FROM msp_fleet_licences WHERE reason IS NULL AND failures = $1 AND next_sync_at > NOW()`, c.failures) != 1 {
				t.Fatal("something else was stored")
			}
			if home.count(`SELECT COUNT(*) FROM msp_fleet_family WHERE answered_at IS NOT NULL AND hosts IS NULL`) != 1 {
				t.Fatal("a total with a member that is not a membership was stored")
			}
			if n := home.count(`SELECT COALESCE(MAX(length(details)), 0) FROM audit_logs`); n > 2000 {
				t.Fatalf("%d characters in the audit log", n)
			}
		})
	}
}

func TestAnUnpaidInvoiceIsForPeopleWhoManageTheFleet(t *testing.T) {
	p := newProvidedWorld(t)
	home, _ := p.home()
	client := p.node("client")
	id, code := home.addProvided("Harbour Dental", true)
	client.mustJoin(code)
	client.report()
	for role, manages := range map[string]bool{"fleet_viewer": false, "fleet_manager": true} {
		home.exec(`INSERT INTO role_permissions (id, role, can_view_fleet, can_manage_fleet, updated_at) VALUES ($1, $2, true, $3, NOW())`, uuid.NewString(), role, manages)
	}
	viewer, manager := home.signIn("fleet_viewer", nil), home.signIn("fleet_manager", nil)
	reasons := func(token string) string {
		t.Helper()
		one, all := home.request("GET", "/fleet/clients/"+id, token, nil, nil), home.request("GET", "/fleet/clients", token, nil, nil)
		if one.status != 200 || all.status != 200 || one.get("client.licence.state") != licenceWaiting {
			t.Fatalf("%d %s, %d %s", one.status, one.body, all.status, all.body)
		}
		if strings.Contains(string(one.body)+string(all.body), whyOverdue) != (one.get("client.licence.reason") == whyOverdue) {
			t.Fatalf("%s, %s", one.body, all.body)
		}
		return fmt.Sprint(one.get("client.licence.reason"))
	}
	for _, c := range []struct{ why, viewer string }{{whyOverdue, "<nil>"}, {whyReview, whyReview}, {whyCloud, whyCloud}} {
		p.portal.with(func() { p.portal.waitFor = c.why })
		home.exec(`UPDATE msp_fleet_licences SET next_sync_at = '2000-01-01'`)
		home.sync()
		if v, m := reasons(viewer), reasons(manager); v != c.viewer || m != c.why {
			t.Fatalf("%s: with view only %s, with manage %s", c.why, v, m)
		}
	}
}

func TestTheClientIsToldThatItsInstallIDIsSent(t *testing.T) {
	home, client := newNode(t, "home", "core", "msp"), newNode(t, "client")
	_, code := home.addClient("Harbour Dental", true)
	for path, v := range map[string]reply{"lookup": client.must(200, "POST", "/fleet-membership/lookup", map[string]string{"code": code}), "membership": client.must(200, "GET", "/fleet-membership", nil)} {
		if shares, _ := v.json["shares"].([]any); !slices.Contains(shares, any("install_id")) {
			t.Errorf("%s: %v", path, shares)
		}
	}
}
