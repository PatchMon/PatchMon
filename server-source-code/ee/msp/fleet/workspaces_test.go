package fleet

import (
	"context"
	"net/http"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/PatchMon/PatchMon/server-source-code/ee/msp/workspace/engine"
	"github.com/PatchMon/PatchMon/server-source-code/ee/msp/workspace/engine/enginetest"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

type workspacesNode struct {
	*node
	acme *contextNode
}

var usedElsewhere = license.Usage{TotalHosts: 40, ActiveHosts30d: 30, Outdated: 20, Security: 10, SecurityUpdates: 7}

// newWorkspacesNode is newNode for a server that also serves a workspace.
func newWorkspacesNode(t *testing.T, name string, modules ...string) *workspacesNode {
	t.Helper()
	host := name + "-" + uuid.NewString()[:8] + ".example.test"
	cfg := nodeEnv(t, host)
	acme := &contextNode{host: "acme-" + host, d: emptyDatabase(t, "")}
	if _, err := acme.d.Exec(t.Context(), `INSERT INTO install_state (id, setup_completed_at) VALUES (1, now()) ON CONFLICT DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	n := &node{t: t, host: host, d: emptyDatabase(t, "https://"+host)}
	row := engine.Workspace{ID: "acme", Address: acme.host, State: engine.WorkspaceActive, DatabaseURL: "postgresql://u:p@127.0.0.1:1/x"}
	ws := enginetest.Workspaces(t, enginetest.NewSource(row), map[string]*database.DB{acme.host: acme.d})
	n.poolCache = ws.Pools()
	kr, _ := licenceKeys()
	n.lic = license.NewService(store.NewLicenseStore(hostctx.NormalDB(n.d)), kr, nil, license.Config{}, testLog)
	ws.CountWith(func(_ context.Context, own string, _ bool) (license.Usage, error) {
		if own != "" {
			t.Errorf("counted for %q", own)
		}
		return usedElsewhere, nil
	})
	n.lic.ServeWorkspaces(ws)
	if len(modules) > 0 {
		licenceFor(t, hostctx.WithMain(t.Context(), ws), n.lic, "Example MSP", modules...)
	}
	n.start(cfg, nil)
	serveTLS(t, host, http.HandlerFunc(n.serve), nil)
	serveTLS(t, acme.host, http.HandlerFunc(n.serve), nil)
	n.token = n.signIn("superadmin", nil)
	acme.token = signInOn(n, acme.d, "superadmin", acme.in())
	return &workspacesNode{node: n, acme: acme}
}

func TestFleetOnServersWithWorkspaces(t *testing.T) {
	home, client := newWorkspacesNode(t, "home", "core", "msp"), newWorkspacesNode(t, "client")
	client.addHosts(3, 1)
	id, code := home.addClient("Harbour Dental", false)

	for name, n := range map[string]*workspacesNode{"home": home, "client": client} {
		for _, rt := range []struct{ method, path string }{{"GET", "/fleet/clients"}, {"POST", "/fleet/clients"}, {"POST", "/fleet-membership/lookup"}, {"POST", "/fleet-membership/join"}, {"POST", "/fleet-membership/leave"}} {
			if out := n.request(rt.method, rt.path, n.acme.token, map[string]string{"code": code, "name": "x"}, n.acme.in()); out.status != http.StatusNotFound || out.code() != "fleet_unavailable" {
				t.Errorf("%s: %s %s in a workspace: %d %s", name, rt.method, rt.path, out.status, out.body)
			}
		}
		if out := n.request("GET", "/fleet-membership", n.acme.token, nil, n.acme.in()); out.status != http.StatusOK || out.json["available"] != false {
			t.Errorf("%s: membership of a workspace: %d %s", name, out.status, out.body)
		}
		for _, path := range []string{lookupPath, joinPath, reportPath, leavePath} {
			if out := n.request("POST", path, "", rawJoin(code), n.acme.in()); out.status != http.StatusNotFound || out.code() != "fleet_unavailable" {
				t.Errorf("%s: %s in a workspace: %d %s", name, path, out.status, out.body)
			}
		}
		if hosts := testUnit.sweeper(n.options(), n.lic, code); !slices.Equal(hosts.contexts(), []string{""}) || hosts.envCode == nil {
			t.Errorf("%s: the sweep looks at %q", name, hosts.contexts())
		}
	}

	client.send("", code)
	home.wantStatus(id, statusConfirm)
	home.confirm(id)
	client.report()
	v := home.wantStatus(id, statusOK)
	for path, want := range map[string]any{"hosts.total": 43.0, "hosts.active_30d": 33.0, "hosts.outdated": 23.0, "hosts.security": 11.0, "security_updates": 8.0} {
		if got := v.get("client.member.summary." + path); got != want {
			t.Errorf("%s = %v, want %v", path, got, want)
		}
	}
	ctx := hostctx.WithDB(hostctx.WithMain(t.Context(), client.poolCache.Workspaces()), client.d)
	m, err := testUnit.member(ctx, client.d, client.lic, client.enc, testLog)
	if err != nil {
		t.Fatal(err)
	}
	for _, shareClients := range []bool{false, true} {
		if s, err := m.summary(ctx, shareClients); err != nil || s.Hosts != (hostCounts{Total: 43, Active30d: 33, Outdated: 23, Security: 11}) || s.SecurityUpdates != 8 {
			t.Errorf("with its clients %v: %+v %v", shareClients, s, err)
		}
	}
	for name, n := range map[string]*workspacesNode{"home": home, "client": client} {
		var rows int
		if err := n.acme.d.RawQueryRow(t.Context(), `SELECT (SELECT COUNT(*) FROM msp_fleet_homes) + (SELECT COUNT(*) FROM msp_fleet_members) + (SELECT COUNT(*) FROM msp_fleet_clients)`).Scan(&rows); err != nil || rows != 0 {
			t.Errorf("%s: %d fleet rows in the workspace, %v", name, rows, err)
		}
	}
	if n := len(testUnit.tasks(client.lic, hostctx.ProcessMode() == hostctx.ModeCloud)); n != 3 {
		t.Errorf("%d fleet jobs", n)
	}
}
