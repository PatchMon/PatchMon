package store

import (
	"context"
	"sort"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func seedColumnFilterHosts(t *testing.T) (*DashboardStore, func(HostColumnFilters, string) []string) {
	t.Helper()
	d := pgtest.Open(t)
	ctx := context.Background()
	exec := func(sql string, args ...interface{}) {
		t.Helper()
		if _, err := d.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	cleanup := func() {
		_, _ = d.Exec(ctx, `DELETE FROM hosts WHERE id LIKE 'colf-%'`)
		_, _ = d.Exec(ctx, `DELETE FROM host_groups WHERE id LIKE 'colf-%'`)
	}
	cleanup()
	t.Cleanup(cleanup)
	exec(`INSERT INTO host_groups (id, name, updated_at) VALUES ('colf-g1', 'colf web', NOW()), ('colf-g2', 'colf db', NOW())`)
	exec(`INSERT INTO hosts (id, friendly_name, hostname, ip, os_type, os_version, agent_version, config_version,
			auto_update, needs_reboot, docker_enabled, compliance_enabled, notes, api_id, api_key, updated_at)
		VALUES
		('colf-1', 'colf-alpha', 'alpha.local', '10.0.0.1', 'Ubuntu', '24.04', '2.1.0', '3', true,  true,  true,  false, 'prod box', 'colf-a1', 'colf-k1', NOW()),
		('colf-2', 'colf-bravo', 'b%x.local',   '10.0.0.2', 'ubuntu', '22.04', '2.1.0', NULL, false, false, false, true,  NULL,       'colf-a2', 'colf-k2', NOW()),
		('colf-3', 'colf-charlie', 'bxx.local', '10.0.0.3', 'Debian', '12',    NULL,    '3', true,  NULL,  false, false, '',         'colf-a3', 'colf-k3', NOW()),
		('colf-4', 'colf-delta', NULL,          NULL,       'Debian', '13',    '2.0.9', '2', false, false, true,  true,  'prod db',  'colf-a4', 'colf-k4', NOW())`)
	exec(`INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES
		('colf-m1', 'colf-1', 'colf-g1'), ('colf-m2', 'colf-2', 'colf-g1'), ('colf-m3', 'colf-2', 'colf-g2')`)

	s := NewDashboardStore(d)
	list := func(cf HostColumnFilters, sortKey string) []string {
		t.Helper()
		res, err := s.GetHostsWithCounts(ctx, HostsListParams{Search: "colf-", Columns: cf, Sort: sortKey, Order: "asc", Limit: 50})
		if err != nil {
			t.Fatal(err)
		}
		if res.Total != len(res.Items) {
			t.Fatalf("total %d disagrees with %d items", res.Total, len(res.Items))
		}
		ids := make([]string, 0, len(res.Items))
		for _, it := range res.Items {
			ids = append(ids, it["id"].(string))
		}
		sort.Strings(ids)
		return ids
	}
	return s, list
}

func TestHostsListColumnFilters(t *testing.T) {
	_, list := seedColumnFilterHosts(t)
	str := func(s string) *string { return &s }

	cases := []struct {
		name string
		cf   HostColumnFilters
		want []string
	}{
		{"none", HostColumnFilters{}, []string{"colf-1", "colf-2", "colf-3", "colf-4"}},
		{"os is case-insensitive", HostColumnFilters{OS: []string{"ubuntu"}}, []string{"colf-1", "colf-2"}},
		{"values within a column are ORed", HostColumnFilters{OSVersion: []string{"24.04", "12"}}, []string{"colf-1", "colf-3"}},
		{"columns are ANDed", HostColumnFilters{OS: []string{"debian"}, AutoUpdate: []bool{true}}, []string{"colf-3"}},
		{"blank matches NULL", HostColumnFilters{AgentVersion: []string{""}}, []string{"colf-3"}},
		{"blank or value", HostColumnFilters{ConfigVersion: []string{"", "2"}}, []string{"colf-2", "colf-4"}},
		{"group member", HostColumnFilters{Group: []string{"colf-g2"}}, []string{"colf-2"}},
		{"no group", HostColumnFilters{Group: []string{"~none"}}, []string{"colf-3", "colf-4"}},
		{"group or no group", HostColumnFilters{Group: []string{"colf-g2", "~none"}}, []string{"colf-2", "colf-3", "colf-4"}},
		{"reboot false includes NULL", HostColumnFilters{NeedsReboot: []bool{false}}, []string{"colf-2", "colf-3", "colf-4"}},
		{"integrations docker", HostColumnFilters{Integrations: []string{"docker"}}, []string{"colf-1", "colf-4"}},
		{"integrations none", HostColumnFilters{Integrations: []string{"none"}}, []string{"colf-3"}},
		{"name contains", HostColumnFilters{Name: str("char")}, []string{"colf-3"}},
		{"escaped percent is literal", HostColumnFilters{Hostname: str(`b\%x`)}, []string{"colf-2"}},
		{"blank hostname", HostColumnFilters{Hostname: str("")}, []string{"colf-4"}},
		{"blank notes covers NULL and empty", HostColumnFilters{Notes: str("")}, []string{"colf-2", "colf-3"}},
		{"ip contains", HostColumnFilters{IP: str("0.0.4")}, nil},
	}
	for _, tc := range cases {
		for _, sortKey := range []string{"hostname", "updates"} {
			got := list(tc.cf, sortKey)
			if len(got) != len(tc.want) {
				t.Fatalf("%s (sort %s): got %v want %v", tc.name, sortKey, got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("%s (sort %s): got %v want %v", tc.name, sortKey, got, tc.want)
				}
			}
		}
	}
}

func TestHostColumnFacet(t *testing.T) {
	s, _ := seedColumnFilterHosts(t)
	ctx := context.Background()
	facet := func(column string, cf HostColumnFilters, search string) map[string]int {
		t.Helper()
		res, err := s.GetHostColumnFacet(ctx, column, search, 50, HostsListParams{Search: "colf-", Columns: cf})
		if err != nil {
			t.Fatal(err)
		}
		if res.Distinct != len(res.Values) || res.Truncated {
			t.Fatalf("%s: distinct %d, %d values, truncated %v", column, res.Distinct, len(res.Values), res.Truncated)
		}
		out := map[string]int{}
		for _, v := range res.Values {
			out[v.Value] = v.Count
		}
		return out
	}
	assert := func(name string, got, want map[string]int) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("%s: got %v want %v", name, got, want)
		}
		for k, v := range want {
			if got[k] != v {
				t.Fatalf("%s: got %v want %v", name, got, want)
			}
		}
	}

	assert("os ignores its own filter", facet("os", HostColumnFilters{OS: []string{"ubuntu"}}, ""), map[string]int{"ubuntu": 2, "debian": 2})
	assert("os honours other columns", facet("os", HostColumnFilters{AutoUpdate: []bool{true}}, ""), map[string]int{"ubuntu": 1, "debian": 1})
	assert("agent blanks", facet("agent_version", HostColumnFilters{}, ""), map[string]int{"2.1.0": 2, "2.0.9": 1, "": 1})
	assert("group counts memberships", facet("group", HostColumnFilters{}, ""), map[string]int{"colf-g1": 2, "colf-g2": 1, "~none": 2})
	assert("integrations", facet("integrations", HostColumnFilters{}, ""), map[string]int{"docker": 2, "compliance": 2, "none": 1})
	assert("reboot treats NULL as false", facet("needs_reboot", HostColumnFilters{}, ""), map[string]int{"true": 1, "false": 3})
	assert("search narrows values", facet("os_version", HostColumnFilters{}, "04"), map[string]int{"24.04": 1, "22.04": 1})
	assert("group search matches names", facet("group", HostColumnFilters{}, "db"), map[string]int{"colf-g2": 1})
	assert("group search matches no group", facet("group", HostColumnFilters{}, "no gr"), map[string]int{"~none": 2})

	if _, err := s.GetHostColumnFacet(ctx, "hostname", "", 50, HostsListParams{}); err == nil {
		t.Fatal("unsupported column must be rejected")
	}
}
