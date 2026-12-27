package store

import (
	"context"
	"fmt"
	"maps"
	"runtime"
	"slices"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/hypervisor"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

const (
	memHosts = `INSERT INTO hosts (id, friendly_name, os_type, os_version, api_id, api_key, updated_at, network_interfaces)
		SELECT 'h' || i, 'h' || i, 'debian', '13', 'h' || i, 'h' || i, NOW(), %s FROM generate_series(1, $1::int) i`
	memNodes = `INSERT INTO hypervisors (host_id, platform, platform_name, version, id_label, node_name, cluster_key, inventory_allowed, reported_at)
		SELECT 'h' || i, 'p', 'P', '1', 'ID', 'n' || i, 'k' || i, true, NOW() FROM generate_series(1, $1::int) i`
	memGuests = `INSERT INTO hypervisor_guests (id, node_host_id, external_id, name, kind, state, macs, first_seen_at, last_seen_at)
		SELECT 'g' || n || '-' || i, 'h' || n, i::text, 'g', 'container', 'running', %s, NOW(), NOW() FROM generate_series(1, $1::int) n, generate_series(1, $2::int) i`
	oneMAC   = `'[{"macAddress": "02:00:00:00:00:01"}]'::jsonb`
	ownMACs  = `(SELECT array_agg('02:' || lpad(to_hex(n), 2, '0') || ':' || lpad(to_hex(i / 256), 2, '0') || ':' || lpad(to_hex(i % 256), 2, '0') || ':00:' || lpad(to_hex(j), 2, '0')) FROM generate_series(1, $3::int) j)`
	hostMACs = `(SELECT jsonb_agg(jsonb_build_object('macAddress', '02:' || lpad(to_hex((i - 1) % 10 + 1), 2, '0') || ':00:01:00:' || lpad(to_hex(j), 2, '0'))) FROM generate_series(1, 32) j)`
)

// loadCost returns what loadMatching allocates in all and what stays while its result is in use, in MiB.
func loadCost(t *testing.T, d *database.DB) (m *matching, allocated, kept float64) {
	t.Helper()
	ctx := context.Background()
	tx, err := d.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	setCustomPlans(ctx, tx)
	var before, after, live runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	if m, err = loadMatching(ctx, d.Queries.WithTx(tx)); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	runtime.GC()
	runtime.ReadMemStats(&live)
	const mib = 1 << 20
	return m, float64(after.TotalAlloc-before.TotalAlloc) / mib, (float64(live.HeapAlloc) - float64(before.HeapAlloc)) / mib
}

func TestMatchingMemoryIsBounded(t *testing.T) {
	for _, tc := range []struct {
		name                       string
		hosts, nodes, guests, macs int
		hostMACs, guestMACs        string
		most                       float64
		edges, unknown             int
	}{
		{"20 hosts and 10 lists share one address", 20, 10, 2000, 0, oneMAC, `ARRAY['02:00:00:00:00:01']`, 70, 0, 20},
		{"30 hosts and 15 lists share one address", 30, 15, 2000, 0, oneMAC, `ARRAY['02:00:00:00:00:01']`, 90, 0, 30},
		{"four times the addresses that a context may have", 20, 10, 1300, 32, hostMACs, ownMACs, 230, 10, 0},
		{"a full context", 40, 10, 2000, 5, hostMACs, ownMACs, 90, 30, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := pgtest.OpenEmpty(t)
			ctx := context.Background()
			exec := func(sql string, args ...any) {
				t.Helper()
				if _, err := d.Exec(ctx, sql, args...); err != nil {
					t.Fatal(err)
				}
			}
			exec(fmt.Sprintf(memHosts, tc.hostMACs), tc.hosts)
			exec(memNodes, tc.nodes)
			if args := []any{tc.nodes, tc.guests}; tc.macs > 0 {
				exec(fmt.Sprintf(memGuests, tc.guestMACs), append(args, tc.macs)...)
			} else {
				exec(fmt.Sprintf(memGuests, tc.guestMACs), args...)
			}
			m, allocated, kept := loadCost(t, d)
			t.Logf("%d guests: %.0f MiB allocated, %.0f MiB kept, %d edges, %d hosts not compared", len(m.guests), allocated, kept, len(m.evidence.Edges), len(m.evidence.Unknown))
			if allocated > tc.most || len(m.evidence.Edges) != tc.edges || len(m.evidence.Unknown) != tc.unknown {
				t.Errorf("want at most %.0f MiB, %d edges and %d hosts not compared", tc.most, tc.edges, tc.unknown)
			}
		})
	}
}

func TestMatchingSkipsWhatTooManyShare(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := d.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	compared := func(when string, host string, edges int, want string) {
		t.Helper()
		m, _, _ := loadCost(t, d)
		n := 0
		for _, e := range m.evidence.Edges {
			if e.HostID == host {
				n++
			}
		}
		got := "all compared"
		if crowd, unknown := m.evidence.Unknown[host]; unknown {
			got = fmt.Sprintf("crowd by UUID %v, by MAC %v", crowd.ByUUID, crowd.ByMAC)
		}
		if n != edges || got != want {
			t.Errorf("%s: %d edges, %s", when, n, got)
		}
	}
	const all, byHosts, byMAC, byUUID = "all compared", "crowd by UUID false, by MAC false", "crowd by UUID false, by MAC true", "crowd by UUID true, by MAC false"
	exec(fmt.Sprintf(memHosts, oneMAC), 33)
	exec(memNodes, 1)
	exec(`INSERT INTO hypervisor_guests (id, node_host_id, external_id, name, kind, state, macs, first_seen_at, last_seen_at) SELECT 'g' || i, 'h1', i::text, 'g', 'container', 'running', ARRAY['02:00:00:00:00:01'], NOW(), NOW() FROM generate_series(1, 32) i`)
	compared("33 hosts with one address", "h9", 0, byHosts)
	exec(`UPDATE hosts SET network_interfaces = '[]' WHERE id = 'h33'`)
	compared("32 hosts and 32 guests", "h9", 32, all)
	exec(`INSERT INTO hypervisor_guests (id, node_host_id, external_id, name, kind, state, macs, first_seen_at, last_seen_at) VALUES ('g33', 'h1', '33', 'g', 'container', 'running', ARRAY['02:00:00:00:00:01'], NOW(), NOW())`)
	compared("33 guests with one address", "h9", 0, byMAC)

	exec(`UPDATE hypervisor_guests SET macs = ARRAY['02:00:00:00:01:' || lpad(to_hex(external_id::int), 2, '0')]`)
	exec(`UPDATE hosts SET network_interfaces = (SELECT jsonb_agg(jsonb_build_object('macAddress', '02:00:00:00:01:' || lpad(to_hex(j), 2, '0'))) FROM generate_series(1, 33) j) WHERE id = 'h9'`)
	compared("one host with 33 addresses that guests have", "h9", 0, byMAC)
	exec(`UPDATE hosts SET network_interfaces = network_interfaces - 0 WHERE id = 'h9'`)
	compared("one host with 32 of them", "h9", 32, all)

	exec(`UPDATE hypervisor_guests SET macs = '{}', kind = 'vm', hardware_uuid = 'one-uuid'`)
	exec(`UPDATE hosts SET network_interfaces = '[]', machine_id = CASE WHEN id = 'h9' THEN 'ONE-UUID' END`)
	compared("33 guests with one UUID", "h9", 0, byUUID)
	exec(`UPDATE hypervisor_guests SET hardware_uuid = 'other' WHERE id = 'g33'`)
	compared("32 guests with one UUID", "h9", 32, all)
	exec(`UPDATE hosts SET machine_id = 'one-uuid'`)
	compared("33 hosts with one UUID", "h9", 0, byHosts)
}

func TestContextGuestLimits(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	ctx := context.Background()
	q := d.Queries
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := d.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	list := func(guests, macs int) []hypervisor.ReportedGuest {
		out := make([]hypervisor.ReportedGuest, guests)
		for i := range out {
			out[i].ExternalID, out[i].MACs = fmt.Sprint(i+1), make([]string, macs)
		}
		return out
	}
	leaves := func(when string, guests []hypervisor.ReportedGuest, want ...string) {
		t.Helper()
		n, err := q.CountContextGuests(ctx, "h11")
		if err != nil {
			t.Fatal(err)
		}
		known, err := q.ListNodeGuestIdentities(ctx, "h11")
		if err != nil {
			t.Fatal(err)
		}
		taken, waiting := fitting(n, known, guests)
		if got := slices.Sorted(maps.Keys(waiting)); !slices.Equal(got, want) || len(taken)+len(waiting) != len(guests) {
			t.Errorf("%s: %d taken, waiting %v, want %v", when, len(taken), got, want)
		}
	}
	exec(fmt.Sprintf(memHosts, `'[]'::jsonb`), 12)
	exec(memNodes, 11)
	exec(fmt.Sprintf(memGuests, `'{}'::text[]`), 10, 1999)
	leaves("the last ten guests", list(10, 1))
	leaves("one more", list(11, 1), "11")
	exec(`INSERT INTO hypervisor_guests (id, node_host_id, external_id, name, kind, state, first_seen_at, last_seen_at) SELECT 'x' || i, 'h11', i::text, 'g', 'vm', 'running', NOW(), NOW() FROM generate_series(1, 40) i`)
	leaves("a node that is over already sends as many", list(40, 0))
	leaves("and one more", list(41, 0), "41")
	leaves("a new one takes the place of one that left", list(41, 0)[1:])
	exec(`UPDATE hypervisor_guests SET macs = ARRAY['a', 'b', 'c', 'd', 'e'] WHERE node_host_id <> 'h11'`)
	leaves("addresses that still fit", list(40, 1))
	many := list(40, 1)
	many[2].MACs = make([]string, 51)
	leaves("a guest that has too many addresses now", many, "3")
	exec(`UPDATE hypervisor_guests SET macs = ARRAY['a', 'b'] WHERE id = 'x40'`)
	many[2].MACs = make([]string, 47)
	leaves("what a guest had stays its own", many, "3")
	exec(`UPDATE hypervisor_guests SET macs = '{}'`)
	leaves("a node's whole share", list(40, 250))
	many = list(40, 250)
	many[39].MACs = make([]string, 251)
	leaves("more than a node's share", many, "40")
}
