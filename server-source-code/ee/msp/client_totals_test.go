package msp

import (
	"context"
	"testing"
)

func TestTheListOfClientsHasTheirTotals(t *testing.T) {
	x := newMSPRig(t)
	alpha, beta := x.group("alpha"), x.group("beta")
	x.client("Acme", alpha)
	x.client("Beta", beta)
	x.client("Empty")
	h := x.hosts(4)
	for host, groups := range map[string][]string{h[0]: {alpha}, h[1]: {alpha}, h[2]: {beta}, h[3]: {alpha, beta}} {
		for _, g := range groups {
			x.exec(`INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES (gen_random_uuid()::text, $1, $2)`, host, g)
		}
	}
	x.exec(`UPDATE hosts SET status = 'active', last_update = NOW()`)
	x.exec(`UPDATE hosts SET last_update = NOW() - interval '40 days' WHERE id = $1`, h[1])
	x.exec(`INSERT INTO packages (id, name, updated_at) VALUES ('p1', 'one', NOW()), ('p2', 'two', NOW())`)
	for _, p := range []struct {
		host, pkg       string
		needs, security bool
	}{{h[0], "p1", true, true}, {h[0], "p2", true, false}, {h[1], "p1", true, false}, {h[2], "p1", false, false}, {h[3], "p1", true, true}} {
		x.exec(`INSERT INTO host_packages (id, host_id, package_id, current_version, needs_update, is_security_update) VALUES (gen_random_uuid()::text, $1, $2, '1', $3, $4)`, p.host, p.pkg, p.needs, p.security)
	}

	got, err := x.clients.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][5]int{"Acme": {2, 1, 2, 1, 1}, "Beta": {1, 1, 0, 0, 1}, "Empty": {}}
	if len(got) != len(want) {
		t.Fatalf("%d clients, want %d", len(got), len(want))
	}
	for _, c := range got {
		if n := [5]int{c.HostCount, int(c.Active30d), int(c.Outdated), int(c.Security), c.ConflictCount}; n != want[c.Name] {
			t.Errorf("%s: hosts, 30 days, outdated, security, conflicts %v, want %v", c.Name, n, want[c.Name])
		}
	}
}
