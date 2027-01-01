package notifications

import (
	"errors"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func TestReportOfHostsByUpdates(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	for _, sql := range []string{
		`INSERT INTO hosts (id, friendly_name, hostname, os_type, os_version, status, api_id, api_key, last_update, created_at, updated_at) VALUES
			('a', 'alpha', NULL, 'debian', '12', 'active', 'a', 'a', NOW(), NOW(), NOW()), ('b', '', 'beta.example', 'debian', '12', 'active', 'b', 'b', NOW() - interval '30 days', NOW(), NOW()),
			('c', 'gamma', NULL, 'debian', '12', 'pending', 'c', 'c', NOW(), NOW(), NOW())`,
		`INSERT INTO packages (id, name, updated_at) SELECT i, 'p' || i, NOW() FROM generate_series(1, 5) i`,
		`INSERT INTO host_packages (id, host_id, package_id, current_version, needs_update, is_security_update) SELECT 'b' || i, 'b', i, '1', i <= 4, i <= 2 FROM generate_series(1, 5) i`,
		`INSERT INTO host_packages (id, host_id, package_id, current_version, needs_update, is_security_update) VALUES ('a1', 'a', '1', '1', true, false)`,
		`INSERT INTO host_groups (id, name, updated_at) VALUES ('g', 'g', NOW()), ('empty', 'empty', NOW())`,
		`INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ('m', 'a', 'g')`,
	} {
		if _, err := d.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	for name, c := range map[string]struct{ definition, want string }{
		"every host":     {``, "beta.example,4|2\nalpha,1|0\ngamma,0|0\n"},
		"the first":      {`,"limits":{"top_hosts":1}`, "beta.example,4|2\n"},
		"a group":        {`,"host_group_ids":["g"]`, "alpha,1|0\n"},
		"an empty group": {`,"host_group_ids":["empty"]`, ""},
	} {
		_, html, csv, err := BuildScheduledReport(t.Context(), d, "Hosts", []byte(`{"sections":["hosts_by_updates"]`+c.definition+`}`), ReportBranding{})
		_, rows, _ := strings.Cut(csv, "\n")
		if got := strings.ReplaceAll(rows, "hosts_by_updates,", ""); err != nil || got != c.want {
			t.Errorf("%s: %q, want %q (%v)", name, got, c.want, err)
		}
		if name == "every host" && (!strings.Contains(html, "INACTIVE") || !strings.Contains(html, "PENDING") || !strings.Contains(html, "ACTIVE")) {
			t.Errorf("the status of the hosts is missing: %s", html)
		}
	}
}

func TestAReportWhoseHostGroupsCannotBeReadIsNotBuilt(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	for _, definition := range []string{`{"host_group_ids":"g"}`, `{"host_group_ids":{"id":"g"}}`, `{"host_group_ids":[1]}`, `{"version":"1","host_group_ids":"g"}`, `["g"]`, `"g"`} {
		if _, html, csv, err := BuildScheduledReport(t.Context(), d, "Hosts", []byte(definition), ReportBranding{}); !errors.Is(err, ErrReportScopeUnreadable) || html+csv != "" {
			t.Errorf("%s: %v", definition, err)
		}
	}
	for _, definition := range []string{``, `{}`, `{"host_group_ids":[]}`, `{"version":"1","host_group_ids":["g"]}`} {
		if _, _, _, err := BuildScheduledReport(t.Context(), d, "Hosts", []byte(definition), ReportBranding{}); err != nil {
			t.Errorf("%s: %v", definition, err)
		}
	}
}
