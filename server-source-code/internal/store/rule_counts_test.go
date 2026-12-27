package store

import (
	"fmt"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func TestRulesCountTheirHosts(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	for _, sql := range []string{
		`INSERT INTO hosts (id, friendly_name, os_type, os_version, status, api_id, api_key, created_at, updated_at) SELECT 'h' || i, 'h', 'debian', '12', 'active', i, i, NOW(), NOW() FROM generate_series(1, 4) i`,
		`INSERT INTO compliance_profiles (id, name, type, updated_at) VALUES ('p', 'CIS', 'openscap', NOW()), ('q', 'Bench', 'docker-bench', NOW())`,
		`INSERT INTO compliance_rules (id, profile_id, rule_ref, title, severity) VALUES ('a', 'p', 'a', 'Alpha', 'high'), ('b', 'p', 'b', 'Beta', 'low'), ('c', 'q', 'c', 'Gamma', NULL)`,
		`INSERT INTO compliance_scans (id, host_id, profile_id, started_at, completed_at, status, updated_at) SELECT 's' || i, 'h' || i, 'p', NOW(), NOW(), 'completed', NOW() FROM generate_series(1, 4) i`,
		`INSERT INTO compliance_scans (id, host_id, profile_id, started_at, completed_at, status, updated_at) VALUES ('old', 'h1', 'p', NOW(), NOW() - interval '1 day', 'failed', NOW()), ('dock', 'h1', 'q', NOW(), NOW(), 'completed', NOW())`,
		`INSERT INTO compliance_results (id, scan_id, rule_id, status) VALUES ('1', 's1', 'a', 'fail'), ('2', 's2', 'a', 'failed'), ('3', 's3', 'a', 'pass'), ('4', 's4', 'a', 'notapplicable'),
			('5', 's1', 'b', 'passed'), ('6', 's2', 'b', 'warn'), ('7', 'old', 'b', 'fail'), ('8', 'dock', 'c', 'warning')`,
	} {
		if _, err := d.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	list := func(severity, status, host *string) string {
		rules, total, err := NewComplianceStore(d).ListRules(t.Context(), severity, status, nil, nil, host, 50, 0, "title", "asc")
		if err != nil {
			t.Fatal(err)
		}
		out := fmt.Sprint(total)
		for _, r := range rules {
			out += fmt.Sprintf(" %s/%s/%s %d/%d/%d/%d", r.Title, *r.ProfileType, *r.ProfileName, r.HostsPassed, r.HostsFailed, r.HostsWarned, r.TotalHosts)
		}
		return out
	}
	high, fail, first := "high", "fail", "h1"
	for want, got := range map[string]string{
		"3 Alpha/openscap/CIS 1/2/0/4 Beta/openscap/CIS 1/0/1/2 Gamma/docker-bench/Bench 0/0/1/1": list(nil, nil, nil),
		"1 Alpha/openscap/CIS 1/2/0/4":  list(&high, nil, nil),
		"1 Alpha/openscap/CIS 1/2/0/4 ": list(nil, &fail, nil) + " ",
		"3 Alpha/openscap/CIS 0/1/0/1 Beta/openscap/CIS 1/0/0/1 Gamma/docker-bench/Bench 0/0/1/1": list(nil, nil, &first),
	} {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}
