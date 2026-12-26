package notifications

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/hibiken/asynq"
)

func reportHosts(t *testing.T, n, nameLength int) *database.DB {
	t.Helper()
	d := pgtest.Open(t)
	for _, table := range []string{"alerts", "packages", "hosts"} {
		if _, err := d.Exec(context.Background(), "DELETE FROM "+table); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.Exec(context.Background(), `INSERT INTO hosts (id, friendly_name, os_type, os_version, status, api_id, api_key, created_at, updated_at)
		SELECT gen_random_uuid()::text, 'host-'||i||repeat('x', $2), 'Ubuntu', '24.04', 'active', 'a'||i, 'k'||i, NOW(), NOW() FROM generate_series(1, $1) i`, n, nameLength); err != nil {
		t.Fatal(err)
	}
	return d
}

func definition(sections []string, rows int) []byte {
	b, _ := json.Marshal(map[string]any{"sections": sections, "limits": map[string]any{"top_hosts": rows}})
	return b
}

func TestAReportShowsEachSectionOnce(t *testing.T) {
	d := reportHosts(t, 600, 100)
	build := func(sections []string, rows int) (string, string) {
		t.Helper()
		_, html, csv, err := BuildScheduledReport(context.Background(), d, "r", definition(sections, rows), ReportBranding{})
		if err != nil {
			t.Fatal(err)
		}
		return html, csv
	}
	html, csv := build(slices.Repeat([]string{"hosts_by_updates", "no-such-section"}, 3000), 1_000_000)
	if n := strings.Count(html, "Hosts by Outstanding Updates"); n != 1 || strings.Contains(html, "no-such-section") {
		t.Errorf("the section is there %d times", n)
	}
	if n := strings.Count(csv, "\nhosts_by_updates,"); n != maxReportRows {
		t.Errorf("%d rows, want %d", n, maxReportRows)
	}
	html, _ = build([]string{"open_alerts", "executive_summary"}, 5)
	if strings.Index(html, "Open Alerts") > strings.Index(html, "Executive Summary") {
		t.Error("the sections are not in the order listed")
	}
	if html, _ = build([]string{"no-such-section"}, 5); !strings.Contains(html, "Executive Summary") {
		t.Error("a report without a known section shows nothing")
	}
}

func TestTheLargestReportIsSent(t *testing.T) {
	d := reportHosts(t, 500, 240)
	for _, q := range []string{
		`INSERT INTO alerts (id, type, severity, title, message, is_active, updated_at) SELECT 'al'||i, 'host_down', 'critical', 'Host agent down: host-'||i||repeat('x', 240), 'm', true, NOW() FROM generate_series(1, 500) i`,
		`INSERT INTO packages (id, name, category, latest_version, updated_at) SELECT 'p'||i, 'package-'||i||repeat('x', 90), 'libraries', '1.2.3-4ubuntu5', NOW() FROM generate_series(1, 500) i`,
		`INSERT INTO host_packages (id, host_id, package_id, current_version, available_version, needs_update, is_security_update) SELECT 'hp'||p.id, (SELECT id FROM hosts LIMIT 1), p.id, '1', '2', true, true FROM packages p`,
		`INSERT INTO patch_runs (id, host_id, job_id, patch_type, status, updated_at) SELECT 'r'||row_number() OVER (), id, 'j', 'patch_all', 'completed', NOW() FROM hosts`,
	} {
		if _, err := d.Exec(context.Background(), q); err != nil {
			t.Fatalf("%.60s: %v", q, err)
		}
	}
	_, html, csv, err := BuildScheduledReport(context.Background(), d, "r", definition(reportSections, maxReportRows), ReportBranding{ServerURL: "https://patchmon.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d KB of HTML, %d KB of CSV", len(html)>>10, len(csv)>>10)
	for _, prefix := range []string{"host,", "open_alert,", "hosts_by_updates,", "top_security_package,"} {
		if n := strings.Count(csv, "\n"+prefix); n != maxReportRows {
			t.Errorf("%d rows of %s want %d", n, prefix, maxReportRows)
		}
	}
	if got := len(html) + len(csv); got > maxReportBytes/2 {
		t.Errorf("%d KB is too near the limit", got>>10)
	}
}

func TestAReportStopsAtItsSizeLimit(t *testing.T) {
	d := reportHosts(t, 200, 100_000)
	for _, section := range []string{"hosts_offline", "hosts_by_updates"} {
		_, html, csv, err := BuildScheduledReport(context.Background(), d, "r", definition([]string{section}, maxReportRows), ReportBranding{})
		if !errors.Is(err, ErrReportTooLarge) || !errors.Is(err, asynq.SkipRetry) || html != "" || csv != "" {
			t.Errorf("%s: %d bytes, %v", section, len(html)+len(csv), err)
		}
	}
}

func TestCheckReportDefinition(t *testing.T) {
	for def, want := range map[string]string{
		`{}`: "", `{"sections":[],"limits":{"top_hosts":0}}`: "",
		string(definition(reportSections, maxReportRows)):             "",
		string(definition([]string{"open_alerts", "x"}, 5)):           `definition.sections: "x" is not a section of a report`,
		string(definition([]string{"open_alerts", "open_alerts"}, 5)): `definition.sections: "open_alerts" is listed more than once`,
		string(definition(nil, maxReportRows+1)):                      "definition.limits.top_hosts must be at most 500",
	} {
		got := ""
		if err := CheckReportDefinition([]byte(def)); err != nil {
			got = err.Error()
		}
		if got != want {
			t.Errorf("%s: %q, want %q", def, got, want)
		}
	}
}
