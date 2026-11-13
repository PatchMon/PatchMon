package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func loopsDB(t *testing.T, sql ...string) (*database.DB, *CoordinationStore) {
	t.Helper()
	d := pgtest.OpenEmpty(t)
	for _, q := range sql {
		if _, err := d.Exec(context.Background(), q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	return d, NewCoordinationStore(d)
}

const loopHosts = `INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key) SELECT h, h, 'linux', '1', NOW(), h, h FROM unnest(ARRAY['a','b','c']) h`

func after(name string, member, pred CoordinationTarget) CoordinationRuleInput {
	member.Role, pred.Role = "member", "predecessor"
	return CoordinationRuleInput{Name: name, Kind: "after", Enabled: true, Targets: []CoordinationTarget{member, pred}}
}

func warnings(t *testing.T, d *database.DB) map[string]*bool {
	t.Helper()
	rows, err := d.Raw(context.Background(), `SELECT name, cycle_warning FROM coordination_rules`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]*bool{}
	for rows.Next() {
		var name string
		var w *bool
		if err := rows.Scan(&name, &w); err != nil {
			t.Fatal(err)
		}
		out[name] = w
	}
	return out
}

func TestALoopClosedByGroupMembershipIsReported(t *testing.T) {
	d, s := loopsDB(t, loopHosts, `INSERT INTO host_groups (id, name, updated_at) VALUES ('g3', 'g3', NOW())`)
	ctx := context.Background()
	for _, in := range []CoordinationRuleInput{
		after("r1", CoordinationTarget{Type: "host", ID: "a"}, CoordinationTarget{Type: "host", ID: "b"}),
		after("r2", CoordinationTarget{Type: "host", ID: "b"}, CoordinationTarget{Type: "host", ID: "c"}),
		after("r3", CoordinationTarget{Type: "group", ID: "g3"}, CoordinationTarget{Type: "host", ID: "a"}),
	} {
		if _, err := s.Create(ctx, in); err != nil {
			t.Fatalf("%s: %v", in.Name, err)
		}
	}
	lim := int32(1)
	if _, err := s.Create(ctx, CoordinationRuleInput{Name: "mc", Kind: "max_concurrent", LimitCount: &lim, Enabled: true, Targets: []CoordinationTarget{{Type: "host", ID: "a", Role: "member"}}}); err != nil {
		t.Fatal(err)
	}
	if c, err := s.RecomputeLoopWarnings(ctx); err != nil || len(c.Rules) != 0 {
		t.Fatalf("no loop before c joins g3: %+v %v", c, err)
	}
	if w := warnings(t, d); w["r1"] == nil || *w["r1"] || w["mc"] != nil {
		t.Fatalf("after rules are checked, others are not: %v", w)
	}
	if ruled, err := s.GroupsInAfterRules(ctx, []string{"g3"}); err != nil || !ruled {
		t.Fatalf("g3 is a target of an after rule: %v %v", ruled, err)
	}
	if _, err := d.Exec(ctx, `INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ('m', 'c', 'g3')`); err != nil {
		t.Fatal(err)
	}
	c, err := s.RecomputeLoopWarnings(ctx)
	if err != nil || len(c.Rules) != 3 || c.Rules[0] != "r1" || len(c.Hosts) != 3 {
		t.Fatalf("the loop through c: %+v %v", c, err)
	}
	if w := warnings(t, d); !*w["r1"] || !*w["r2"] || !*w["r3"] {
		t.Fatalf("every rule of the loop is warned: %v", w)
	}
	if c, err := s.RecomputeLoopWarnings(ctx); err != nil || len(c.Rules) != 0 {
		t.Fatalf("a loop already warned about is not reported again: %+v %v", c, err)
	}
}

func TestLeavingAGroupCanCloseALoop(t *testing.T) {
	d, s := loopsDB(t, `INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key) SELECT h, h, 'linux', '1', NOW(), h, h FROM unnest(ARRAY['a','x']) h`,
		`INSERT INTO host_groups (id, name, updated_at) VALUES ('gx', 'gx', NOW())`,
		`INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ('m', 'x', 'gx')`)
	ctx := context.Background()
	if _, err := s.Create(ctx, CoordinationRuleInput{Name: "p1", Kind: "after", Enabled: true, Targets: []CoordinationTarget{
		{Type: "host", ID: "a", Role: "member"}, {Type: "group", ID: "gx", Role: "member"}, {Type: "host", ID: "x", Role: "predecessor"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, after("p2", CoordinationTarget{Type: "host", ID: "x"}, CoordinationTarget{Type: "host", ID: "a"})); err != nil {
		t.Fatalf("x is a member of p1, so p1 does not wait on it yet: %v", err)
	}
	if _, err := d.Exec(ctx, `DELETE FROM host_group_memberships WHERE host_id = 'x'`); err != nil {
		t.Fatal(err)
	}
	if ruled, _ := s.GroupsInAfterRules(ctx, []string{"gx"}); !ruled {
		t.Fatal("the group x left is an after rule target, so the change is checked")
	}
	if c, err := s.RecomputeLoopWarnings(ctx); err != nil || len(c.Rules) != 2 {
		t.Fatalf("leaving gx made a wait on x: %+v %v", c, err)
	}
}

func TestARuleWriteWaitsForAGraphSlotThenGivesUp(t *testing.T) {
	_, s := loopsDB(t, loopHosts)
	saved := CycleCheckWait
	CycleCheckWait = 200 * time.Millisecond
	t.Cleanup(func() { CycleCheckWait = saved })
	graphSlots <- struct{}{}
	graphSlots <- struct{}{}
	_, err := s.Create(context.Background(), after("r", CoordinationTarget{Type: "host", ID: "a"}, CoordinationTarget{Type: "host", ID: "b"}))
	<-graphSlots
	<-graphSlots
	if !errors.Is(err, ErrCoordinationCheckBusy) {
		t.Fatalf("with both slots taken: %v", err)
	}
	if _, err := s.Create(context.Background(), after("r", CoordinationTarget{Type: "host", ID: "a"}, CoordinationTarget{Type: "host", ID: "b"})); err != nil {
		t.Fatalf("with a slot free: %v", err)
	}
}

func TestTheLoopCheckRefusesAGraphTooLargeToCheck(t *testing.T) {
	_, s := loopsDB(t,
		`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key) SELECT 'h' || g, 'h' || g, 'linux', '1', NOW(), 'h' || g, 'h' || g FROM generate_series(1, 2000) g`,
		`INSERT INTO host_groups (id, name, updated_at) VALUES ('gm', 'gm', NOW()), ('gp', 'gp', NOW())`,
		`INSERT INTO host_group_memberships (id, host_id, host_group_id) SELECT 'gm' || g, 'h' || g, 'gm' FROM generate_series(1, 2000) g`,
		`INSERT INTO host_group_memberships (id, host_id, host_group_id) SELECT 'gp' || g, 'h' || g, 'gp' FROM generate_series(1, 2000) g`,
		`INSERT INTO coordination_rules (id, name, kind) SELECT 'r' || g, 'r' || g, 'after' FROM generate_series(1, 51) g`,
		`INSERT INTO coordination_rule_targets (rule_id, target_type, target_id, role) SELECT 'r' || g, 'group', 'gm', 'member' FROM generate_series(1, 51) g`,
		`INSERT INTO coordination_rule_targets (rule_id, target_type, target_id, role) SELECT 'r' || g, 'group', 'gp', 'predecessor' FROM generate_series(1, 51) g`)
	ctx := context.Background()
	if _, err := s.Create(ctx, after("one more", CoordinationTarget{Type: "host", ID: "h1"}, CoordinationTarget{Type: "host", ID: "h2"})); !errors.Is(err, ErrCoordinationGraphTooLarge) {
		t.Fatalf("an after rule that cannot be checked is refused: %v", err)
	}
	lim := int32(1)
	if _, err := s.Create(ctx, CoordinationRuleInput{Name: "limit", Kind: "max_concurrent", LimitCount: &lim, Enabled: true,
		Targets: []CoordinationTarget{{Type: "host", ID: "h1", Role: "member"}}}); err != nil {
		t.Fatalf("a max_concurrent rule never loads the after graph: %v", err)
	}
	off := after("disabled", CoordinationTarget{Type: "host", ID: "h1"}, CoordinationTarget{Type: "host", ID: "h2"})
	off.Enabled = false
	if _, err := s.Create(ctx, off); err != nil {
		t.Fatalf("a disabled after rule is not checked: %v", err)
	}
	if c, err := s.RecomputeLoopWarnings(ctx); err != nil || len(c.Rules) != 0 {
		t.Fatalf("a graph too large to check is not an error for the recompute: %+v %v", c, err)
	}
	if n, err := countWarned(ctx, s); err != nil || n != 0 {
		t.Fatalf("every warning is left unknown above the cap: %d %v", n, err)
	}
}

func TestAContextHasAtMostMaxCoordinationRules(t *testing.T) {
	_, s := loopsDB(t, loopHosts,
		`INSERT INTO coordination_rules (id, name, kind) SELECT 'r' || g, 'r' || g, 'mutually_exclusive' FROM generate_series(1, 499) g`)
	ctx := context.Background()
	in := CoordinationRuleInput{Name: "last", Kind: "mutually_exclusive", Enabled: true, Targets: []CoordinationTarget{{Type: "host", ID: "a", Role: "member"}}}
	if _, err := s.Create(ctx, in); err != nil {
		t.Fatalf("rule 500: %v", err)
	}
	if _, err := s.Create(ctx, in); !errors.Is(err, ErrCoordinationRuleLimit) {
		t.Fatalf("rule 501: %v", err)
	}
}

func countWarned(ctx context.Context, s *CoordinationStore) (int, error) {
	var n int
	err := s.db.DB(ctx).RawQueryRow(ctx, `SELECT count(*) FROM coordination_rules WHERE cycle_warning IS NOT NULL`).Scan(&n)
	return n, err
}
