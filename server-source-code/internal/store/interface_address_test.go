package store

import (
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func TestAnyInterfaceAddress(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	if _, err := d.Exec(t.Context(), `INSERT INTO hosts (id, friendly_name, os_type, os_version, status, api_id, api_key, network_interfaces, created_at, updated_at)
		SELECT id, id, 'debian', '12', 'active', id, id, v::jsonb, NOW(), NOW() FROM (VALUES
			('usual', '[{"name":"lo"},{"name":"eth0","addresses":[{"address":"10.1.2.3/24"},{"family":"inet"}]},{"name":"eth1","addresses":[{"address":"fe80::1"}]}]'),
			('odd', '{"addresses":[{"address":"10.1.2.3"}]}'), ('odder', '[1,{"addresses":"10.1.2.3"},{"addresses":[2]},{"addresses":[{"address":7},{"address":true}]}]'), ('none', NULL)) x(id, v)`); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string][4]bool{"usual": {true, true}, "odd": {}, "odder": {}, "none": {}, "missing": {}} {
		for i, address := range []string{"10.1.2.3/24", "fe80::1", "7", "true"} {
			got, err := NewHostsStore(d).AnyInterfaceAddress(t.Context(), id, func(a string) bool { return a == address })
			if err != nil || got != want[i] {
				t.Errorf("%s, %s: %v %v", id, address, got, err)
			}
		}
	}
}
