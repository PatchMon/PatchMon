package fleet

import (
	"context"
	"net/http"
	"reflect"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licensetest"
)

func (n *node) wantManager(when string, want any) {
	n.t.Helper()
	for _, role := range []string{"superadmin", "readonly"} {
		out := n.request("GET", "/license/entitlements", n.signIn(role, nil), nil, nil)
		if got := out.get("managed_by"); out.status != http.StatusOK || !reflect.DeepEqual(got, want) {
			n.t.Fatalf("%s, as %s: %d, managed by %v, want %v", when, role, out.status, got, want)
		}
	}
}

func TestAJoinedServerSaysWhoLooksAfterIt(t *testing.T) {
	p := newProvidedWorld(t)
	home, _ := p.home()
	client := p.node("client")
	msp := map[string]any{"host": home.host, "name": licensetest.Customer}
	client.wantManager("without a fleet", nil)

	id, code := home.addProvided("Harbour Dental", false)
	home.goDown()
	client.send("", code)
	if client.state() != stateJoining {
		t.Fatalf("state %q", client.state())
	}
	client.wantManager("while joining", nil)
	serveTLS(t, home.host, http.HandlerFunc(home.serve), nil)
	client.exec(`UPDATE msp_fleet_homes SET next_at = '2000-01-01'`)
	client.send("", code)
	client.wantManager("joined, no licence yet", msp)

	home.confirm(id)
	client.report()
	home.sync()
	client.report()
	if client.memberLicence() != "installed <nil>" {
		t.Fatalf("licence: %s", client.memberLicence())
	}
	client.wantManager("with a provided licence", msp)

	client.exec(`UPDATE msp_fleet_homes SET home_name = NULL WHERE state = 'joined'`)
	client.wantManager("a home without a name", map[string]any{"host": home.host, "name": nil})

	p.activate(client, licensetest.Licence{Plan: "community"})
	client.wantManager("with a licence of its own", nil)
	if err := client.lic.Release(context.Background(), "", false); err != nil {
		t.Fatal(err)
	}
	client.wantManager("its own licence removed", map[string]any{"host": home.host, "name": nil})

	client.must(200, "POST", "/fleet-membership/leave", nil)
	client.wantManager("after leaving", nil)
}

func TestAContextOfASharedServerIsManagedByNobody(t *testing.T) {
	allowRegistry(t)
	home := newNode(t, "home", "core", "msp")
	s := newSharedServer(t, 1)
	c := s.contexts[0]
	_, code := home.addClient("Harbour Dental", false)
	if out := s.request("POST", "/fleet-membership/join", c.token, map[string]any{"code": code}, c.in()); out.json["state"] != stateJoined {
		t.Fatalf("join: %d %s", out.status, out.body)
	}
	out := s.request("GET", "/license/entitlements", c.token, nil, c.in())
	if by := out.get("managed_by"); out.status != http.StatusOK || out.json["state"] != "unlicensed" || by != nil {
		t.Fatalf("%d %s", out.status, out.body)
	}
}
