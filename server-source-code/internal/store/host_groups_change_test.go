package store

import (
	"context"
	"reflect"
	"sort"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/google/uuid"
)

// Bulk "Assign to Group" must only touch the groups the user changed.
// A host's other memberships have to survive (issue #1245).
func TestChangeHostGroupsBulk(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	s := NewHostsStore(d)

	group := map[string]string{}
	for _, name := range []string{"prod", "web", "linux"} {
		id := uuid.NewString()
		group[name] = id
		if _, err := d.Exec(ctx, `INSERT INTO host_groups (id, name, updated_at) VALUES ($1, $2, NOW())`, id, name+"-"+id); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = d.Exec(ctx, `DELETE FROM host_groups WHERE id = $1`, id) })
	}
	ids := func(names []string) []string {
		out := []string{}
		for _, n := range names {
			id, ok := group[n]
			if !ok {
				id = uuid.NewString() // a group deleted since the page loaded
			}
			out = append(out, id)
		}
		return out
	}

	tests := []struct {
		name                 string
		current, add, remove []string
		want                 []string
	}{
		{"add keeps existing", []string{"prod"}, []string{"linux"}, nil, []string{"linux", "prod"}},
		{"add already present", []string{"prod", "linux"}, []string{"linux"}, nil, []string{"linux", "prod"}},
		{"remove one", []string{"prod", "web"}, nil, []string{"web"}, []string{"prod"}},
		{"remove not held", []string{"prod"}, nil, []string{"web"}, []string{"prod"}},
		{"add and remove", []string{"prod", "web"}, []string{"linux"}, []string{"prod"}, []string{"linux", "web"}},
		{"in both lists is removed", []string{"prod"}, []string{"web"}, []string{"web"}, []string{"prod"}},
		{"duplicate add", nil, []string{"linux", "linux"}, nil, []string{"linux"}},
		{"nothing changes", []string{"prod"}, nil, nil, []string{"prod"}},
		{"remove all", []string{"prod"}, nil, []string{"prod"}, []string{}},
		{"deleted group is skipped", []string{"prod"}, []string{"gone", "web"}, nil, []string{"prod", "web"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			hostID := uuid.NewString()
			if _, err := d.Exec(ctx, `INSERT INTO hosts (id, friendly_name, machine_id, api_id, api_key, os_type, os_version, updated_at)
				VALUES ($1, $1, $1, $1, $1, 'linux', '1', NOW())`, hostID); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _, _ = d.Exec(ctx, `DELETE FROM hosts WHERE id = $1`, hostID) })
			if err := s.SetHostGroups(ctx, hostID, ids(tc.current)); err != nil {
				t.Fatal(err)
			}
			// The missing host must not fail the change for the one that exists.
			if err := s.ChangeHostGroupsBulk(ctx, []string{hostID, uuid.NewString()}, ids(tc.add), ids(tc.remove)); err != nil {
				t.Fatal(err)
			}
			byHost, err := s.GetHostGroupsForHosts(ctx, []string{hostID})
			if err != nil {
				t.Fatal(err)
			}
			got := []string{}
			for _, g := range byHost[hostID] {
				for name, id := range group {
					if id == g.ID {
						got = append(got, name)
					}
				}
			}
			sort.Strings(got)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("groups = %v, want %v", got, tc.want)
			}
		})
	}
}
