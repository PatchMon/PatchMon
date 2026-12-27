package store

import (
	"context"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func TestTopSecurityPackages(t *testing.T) {
	d, ctx := pgtest.OpenEmpty(t), context.Background()
	for _, sql := range []string{
		`INSERT INTO hosts (id, friendly_name, os_type, os_version, status, api_id, api_key, created_at, updated_at) SELECT h, h, 'debian', '12', 'active', h, h, NOW(), NOW() FROM unnest(ARRAY['a', 'b', 'c']) h`,
		`INSERT INTO packages (id, name, updated_at) SELECT p, p, NOW() FROM unnest(ARRAY['openssl', 'curl', 'vim', 'bash']) p`,
		`INSERT INTO host_packages (id, host_id, package_id, current_version, needs_update, is_security_update) VALUES
			('1', 'a', 'openssl', '1', true, false), ('2', 'b', 'openssl', '1', true, true), ('3', 'c', 'openssl', '1', false, true),
			('4', 'b', 'curl', '1', true, true), ('5', 'a', 'vim', '1', true, false), ('6', 'c', 'bash', '1', true, true)`,
	} {
		if _, err := d.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	for name, c := range map[string]struct {
		hosts []string
		limit int
		want  string
	}{
		"every host":                       {nil, 10, "openssl 2,bash 1,curl 1,"},
		"the first one":                    {nil, 1, "openssl 2,"},
		"a group":                          {[]string{"b"}, 10, "curl 1,openssl 1,"},
		"a group without security updates": {[]string{"a"}, 10, ""},
		"an empty group":                   {[]string{}, 10, ""},
	} {
		rows, err := NewPackagesStore(d).TopSecurity(ctx, c.hosts, c.limit)
		got := ""
		for _, r := range rows {
			got += r.Name + " " + string('0'+r.AffectedHosts) + ","
		}
		if err != nil || got != c.want {
			t.Errorf("%s: %q, want %q (%v)", name, got, c.want, err)
		}
	}
}
