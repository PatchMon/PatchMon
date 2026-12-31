package policy_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestReportingForAgreesWithForHost(t *testing.T) {
	ctx := context.Background()
	d := pgtest.OpenEmpty(t)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := d.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	docs := []string{`{}`, `{"reporting": {}}`, `{"reporting": {"host_down_alerts": false}}`, `{"reporting": {"host_down_alerts": true, "host_down_threshold_seconds": 90}}`, `{"reporting": {"host_down_threshold_seconds": 5}}`}
	exec(`INSERT INTO host_groups (id, name, updated_at) VALUES ('g', 'g', NOW())`)
	var ids []string
	add := func(id string) {
		exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key) VALUES ($1, $1, 'linux', '1', NOW(), $1, $1)`, id)
		ids = append(ids, id)
	}
	for i, doc := range docs {
		exec(`INSERT INTO policies (id, name, priority, settings) VALUES ($1, $1, $2, $3::text::jsonb)`, fmt.Sprintf("p%d", i), 10+i, doc)
		for _, group := range []bool{false, true} {
			for j, own := range docs {
				id := fmt.Sprintf("h%d-%d-%v", i, j, group)
				add(id)
				exec(`INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ($1, 'host', $2)`, fmt.Sprintf("p%d", i), id)
				exec(`INSERT INTO host_policy_overrides (host_id, settings) VALUES ($1, $2::text::jsonb)`, id, own)
				if group {
					exec(`INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ($1, $1, 'g')`, id)
				}
			}
		}
	}
	add("none")
	add("grouped")
	exec(`INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ('grouped', 'grouped', 'g')`)
	exec(`INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ('p0', 'group', 'g'), ('p2', 'group', 'g')`)

	resolver := policy.NewResolver(store.NewPoliciesStore(d))
	for _, def := range docs {
		exec(`UPDATE policies SET settings = $1::text::jsonb WHERE is_default`, def)
		all, err := policy.ReportingFor(ctx, d.Queries, nil)
		if err != nil {
			t.Fatal(err)
		}
		some, err := policy.ReportingFor(ctx, d.Queries, ids)
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range ids {
			e, err := resolver.ForHost(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			want := show(e.Reporting)
			if got := show(all.For(id)); got != want {
				t.Errorf("Default %s, %s: %s, ForHost %s", def, id, got, want)
			}
			if got := show(some.For(id)); got != want {
				t.Errorf("Default %s, %s asked for by ID: %s, ForHost %s", def, id, got, want)
			}
			if src := e.Sources["reporting.host_down_alerts"].Kind; (src == policy.SourceAlertSettings) != (e.Reporting.HostDownAlerts == nil) {
				t.Errorf("%s: source %q for %s", id, src, want)
			}
		}
	}
}

func show(s policy.ReportingSettings) string {
	out := "alerts global"
	if s.HostDownAlerts != nil {
		out = fmt.Sprintf("alerts %v", *s.HostDownAlerts)
	}
	if s.HostDownThresholdSeconds != nil {
		return fmt.Sprintf("%s, %d seconds", out, *s.HostDownThresholdSeconds)
	}
	return out + ", global seconds"
}

func TestReportingSettingsAreChecked(t *testing.T) {
	for doc, ok := range map[string]bool{
		`{"reporting": {"host_down_alerts": false, "host_down_threshold_seconds": 1}}`: true,
		`{"reporting": {"host_down_threshold_seconds": 86400}}`:                        true,
		`{"reporting": {"host_down_threshold_seconds": 0}}`:                            false,
		`{"reporting": {"host_down_threshold_seconds": 86401}}`:                        false,
		`{"reporting": {"severity": "critical"}}`:                                      false,
	} {
		if _, err := policy.ParseForWrite([]byte(doc)); (err == nil) != ok {
			t.Errorf("%s: %v", doc, err)
		}
	}
}
