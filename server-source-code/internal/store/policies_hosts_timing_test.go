package store

import (
	"context"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func TestHostIDsForPoliciesStaysFastAtScale(t *testing.T) {
	if testing.Short() {
		t.Skip("seeds 5000 hosts")
	}
	d := pgtest.OpenEmpty(t)
	ctx := context.Background()
	for _, sql := range []string{
		`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key)
		 SELECT 'h' || n, 'h' || n, 'linux', '1', NOW(), 'h' || n, 'h' || n FROM generate_series(1, 5000) n`,
		`INSERT INTO host_groups (id, name, updated_at) SELECT 'g' || n, 'g' || n, NOW() FROM generate_series(1, 50) n`,
		`INSERT INTO host_group_memberships (id, host_id, host_group_id) SELECT 'm' || n, 'h' || n, 'g' || (n % 50 + 1) FROM generate_series(1, 5000) n`,
		`INSERT INTO policies (id, name, priority) VALUES ('p1', 'P1', 10), ('p2', 'P2', 20)`,
		`INSERT INTO policy_assignments (policy_id, target_type, target_id) SELECT 'p1', 'group', 'g' || n FROM generate_series(1, 25) n`,
		`INSERT INTO policy_assignments (policy_id, target_type, target_id) SELECT 'p2', 'host', 'h' || n FROM generate_series(1, 200) n`,
		`ANALYZE`,
	} {
		if _, err := d.Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	s := NewPoliciesStore(d)
	start := time.Now()
	ids, err := s.HostIDsForPolicies(ctx, []string{"p1", "p2"})
	took := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 2600 {
		t.Fatalf("hosts = %d, want 2600 (2500 through groups, 100 more direct)", len(ids))
	}
	if took > 500*time.Millisecond {
		t.Fatalf("HostIDsForPolicies took %v at 5000 hosts; the OR-join plan is back", took)
	}
	t.Logf("HostIDsForPolicies: %d hosts in %v", len(ids), took)
}
