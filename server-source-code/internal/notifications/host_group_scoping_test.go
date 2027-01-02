package notifications

import (
	"encoding/csv"
	"slices"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func TestOpenAlertsOfAReport(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	for _, sql := range []string{
		`INSERT INTO hosts (id, friendly_name, os_type, os_version, status, api_id, api_key, created_at, updated_at) SELECT h, h, 'debian', '12', 'active', h, h, NOW(), NOW() FROM unnest(ARRAY['h1', 'h9']) h`,
		`INSERT INTO host_groups (id, name, created_at, updated_at) VALUES ('g', 'g', NOW(), NOW()), ('empty', 'e', NOW(), NOW())`,
		`INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ('m', 'h1', 'g')`,
		`INSERT INTO alerts (id, type, severity, title, message, metadata, is_active, resolved_at, created_at, updated_at) VALUES
			('in-group', 'host_down', 'Critical', 'in-group', '', '{"host_id": "h1"}', true, NULL, NOW(), NOW()),
			('other-group', 'host_down', 'error', 'other-group', '', '{"host_id": "h9"}', true, NULL, NOW() - interval '1 minute', NOW()),
			('server-release', 'server_update', 'informational', 'server-release', '', NULL, true, NULL, NOW() - interval '2 minutes', NOW()),
			('agent-release', 'agent_update', 'warning', 'agent-release', '', '{"host_id": ""}', true, NULL, NOW() - interval '3 minutes', NOW()),
			('login', 'user_login_failed', 'warning', 'login', '', '{"username": "someone", "host_id": 5}', true, NULL, NOW() - interval '4 minutes', NOW()),
			('odd', 'host_down', 'odd', 'odd', '', '["host_id"]', true, NULL, NOW() - interval '5 minutes', NOW()),
			('resolved', 'host_down', 'critical', 'resolved', '', '{"host_id": "h1"}', true, NOW(), NOW() - interval '6 minutes', NOW()),
			('inactive', 'host_down', 'critical', 'inactive', '', '{"host_id": "h1"}', false, NULL, NOW(), NOW())`,
	} {
		if _, err := d.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	for name, c := range map[string]struct {
		definition string
		counts     string
		alerts     []string
	}{
		"every host":  {`{"sections": ["open_alerts"]}`, "5 1 1 2 1", []string{"in-group", "other-group", "server-release", "agent-release", "login", "odd", "resolved"}},
		"a group":     {`{"sections": ["open_alerts"], "host_group_ids": ["g"]}`, "3 1 0 1 1", []string{"in-group", "server-release", "agent-release", "resolved"}},
		"empty group": {`{"sections": ["open_alerts"], "host_group_ids": ["empty"]}`, "2 0 0 1 1", []string{"server-release", "agent-release"}},
		"two rows":    {`{"sections": ["open_alerts"], "limits": {"top_hosts": 2}}`, "5 1 1 2 1", []string{"in-group", "other-group"}},
	} {
		_, _, out, err := BuildScheduledReport(t.Context(), d, "r", []byte(c.definition), ReportBranding{})
		if err != nil {
			t.Fatal(err)
		}
		rows, err := csv.NewReader(strings.NewReader(out)).ReadAll()
		if err != nil {
			t.Fatal(err)
		}
		var counts, alerts []string
		for _, r := range rows {
			switch r[0] {
			case "open_alerts":
				counts = append(counts, r[2])
			case "open_alert":
				alerts = append(alerts, r[1])
			}
		}
		if strings.Join(counts, " ") != c.counts || !slices.Equal(alerts, c.alerts) {
			t.Errorf("%s: counts %v, want %s; alerts %v, want %v", name, counts, c.counts, alerts, c.alerts)
		}
	}
}
