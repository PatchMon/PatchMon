package store

import (
	"context"
	"errors"
	"testing"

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
	if l, err := s.Loops(ctx); err != nil || len(l.Rules) != 0 {
		t.Fatalf("no loop before c joins g3: %+v %v", l, err)
	}
	if ruled, err := s.GroupsInAfterRules(ctx, []string{"g3"}); err != nil || !ruled {
		t.Fatalf("g3 is a target of an after rule: %v %v", ruled, err)
	}
	if ruled, _ := s.GroupsInAfterRules(ctx, []string{"other"}); ruled {
		t.Fatal("an unruled group closes nothing")
	}
	if _, err := d.Exec(ctx, `INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ('m', 'c', 'g3')`); err != nil {
		t.Fatal(err)
	}
	l, err := s.Loops(ctx)
	if err != nil || len(l.Rules) != 3 || len(l.Hosts["c"]) != 3 || l.Hosts["c"][0] != "r1" {
		t.Fatalf("the loop through c: %+v %v", l, err)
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
	if _, err := s.Loops(ctx); !errors.Is(err, ErrCoordinationGraphTooLarge) {
		t.Fatalf("Loops above the cap: %v", err)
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
