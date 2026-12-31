package alerts

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

type hostDownRig struct {
	t   *testing.T
	d   *database.DB
	reg *agentregistry.Registry
}

func newHostDownRig(t *testing.T) *hostDownRig {
	return &hostDownRig{t: t, d: pgtest.OpenEmpty(t), reg: agentregistry.New()}
}

func (r *hostDownRig) exec(sql string, args ...any) {
	r.t.Helper()
	if _, err := r.d.Exec(context.Background(), sql, args...); err != nil {
		r.t.Fatalf("%s: %v", sql, err)
	}
}

func (r *hostDownRig) host(id string, enabled any, reported time.Time) {
	r.t.Helper()
	r.exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, status, last_update, updated_at, api_id, api_key, host_down_alerts_enabled)
		VALUES ($1, $1, 'linux', '1', 'active', $2, NOW(), $1, $1, $3)`, id, reported, enabled)
}

func (r *hostDownRig) copyToPolicies() {
	r.t.Helper()
	up, err := os.ReadFile("../migrate/migrations/000134_v2-2-2_policy_reporting.up.sql")
	if err != nil {
		r.t.Fatal(err)
	}
	r.exec(string(up))
}

func (r *hostDownRig) sweep() int {
	r.t.Helper()
	n, err := ProcessHostStatusMonitor(context.Background(), r.d, "", r.reg, notifications.NewEmitter(nil, nil, nil), slog.New(slog.DiscardHandler))
	if err != nil {
		r.t.Fatal(err)
	}
	return n
}

func (r *hostDownRig) disconnectAlerts(apiID string) bool {
	r.t.Helper()
	var out bytes.Buffer
	OnDisconnect(context.Background(), r.d, apiID, "", time.Now(), notifications.NewEmitter(nil, nil, nil), slog.New(slog.NewTextHandler(&out, nil)))
	return strings.Contains(out.String(), "emitted alert event on disconnect")
}

func TestHostDownAlertsAreTheSameAfterTheMoveToPolicies(t *testing.T) {
	r := newHostDownRig(t)
	silent := time.Now().UTC().Add(-48 * time.Hour)
	r.exec(`INSERT INTO policies (id, name, settings) VALUES ('p', 'p', '{"version": 1, "schedule": {"trigger": "manual"}}')`)
	r.exec(`INSERT INTO host_groups (id, name, updated_at) VALUES ('g', 'g', NOW())`)
	r.exec(`INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ('p', 'group', 'g')`)
	for _, master := range []bool{true, false} {
		for _, global := range []bool{true, false} {
			for _, host := range []any{nil, true, false} {
				for _, layer := range []string{"none", "policy", "override"} {
					t.Run(fmt.Sprintf("master %v, global %v, host %v, %s", master, global, host, layer), func(t *testing.T) {
						r.t = t
						r.exec(`DELETE FROM hosts`)
						r.exec(`UPDATE settings SET alerts_enabled = $1`, master)
						r.exec(`UPDATE alert_config SET is_enabled = $1 WHERE alert_type = 'host_down'`, global)
						r.host("h", host, silent)
						switch layer {
						case "policy":
							r.exec(`INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ('m', 'h', 'g')`)
						case "override":
							r.exec(`INSERT INTO host_policy_overrides (host_id, settings) VALUES ('h', '{"version": 1, "reboot": {"reboot_policy": "never"}}')`)
						}
						r.copyToPolicies()
						want := master && global && host != false
						if got := r.sweep() == 1; got != want {
							t.Errorf("periodic check alerts: %v, before: %v", got, want)
						}
						if got := r.disconnectAlerts("h"); got != want {
							t.Errorf("disconnect alerts: %v, before: %v", got, want)
						}
					})
				}
			}
		}
	}
}

func TestHostDownAlertsFollowThePolicy(t *testing.T) {
	r := newHostDownRig(t)
	silent := time.Now().UTC().Add(-48 * time.Hour)
	r.host("h", nil, silent)
	r.host("other", false, silent)
	r.copyToPolicies()
	r.exec(`INSERT INTO policies (id, name, priority, settings) VALUES ('p', 'p', 10, '{}'), ('low', 'low', 20, '{"reporting": {"host_down_alerts": false}}')`)
	r.exec(`INSERT INTO host_groups (id, name, updated_at) VALUES ('g', 'g', NOW())`)
	r.exec(`INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ('m', 'h', 'g')`)
	r.exec(`INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ('p', 'group', 'g'), ('low', 'group', 'g')`)
	for _, tc := range []struct {
		name, def, assigned, override string
		global, want                  bool
	}{
		{"nothing set", `{}`, `{}`, `{}`, true, true},
		{"the Default policy turns them off", `{"host_down_alerts": false}`, `{}`, `{}`, true, false},
		{"the assigned policy wins over Default", `{"host_down_alerts": false}`, `{"host_down_alerts": true}`, `{}`, true, true},
		{"the assigned policy turns them off", `{}`, `{"host_down_alerts": false}`, `{}`, true, false},
		{"the override wins over the policy", `{}`, `{"host_down_alerts": false}`, `{"host_down_alerts": true}`, true, true},
		{"the override turns them off", `{}`, `{"host_down_alerts": true}`, `{"host_down_alerts": false}`, true, false},
		{"the global alert type is off", `{"host_down_alerts": true}`, `{"host_down_alerts": true}`, `{"host_down_alerts": true}`, false, false},
		{"an unreadable section counts as unset", `{}`, `{"host_down_alerts": "no"}`, `{}`, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r.t = t
			r.exec(`UPDATE alert_config SET is_enabled = $1 WHERE alert_type = 'host_down'`, tc.global)
			r.exec(`UPDATE policies SET settings = jsonb_build_object('version', 1, 'reporting', $1::text::jsonb) WHERE is_default`, tc.def)
			r.exec(`UPDATE policies SET settings = jsonb_build_object('version', 1, 'reporting', $1::text::jsonb) WHERE id = 'p'`, tc.assigned)
			r.exec(`INSERT INTO host_policy_overrides (host_id, settings) VALUES ('h', jsonb_build_object('version', 1, 'reporting', $1::text::jsonb))
				ON CONFLICT (host_id) DO UPDATE SET settings = EXCLUDED.settings`, tc.override)
			if got := r.sweep() == 1; got != tc.want {
				t.Errorf("periodic check alerts: %v, want %v", got, tc.want)
			}
			if got := r.disconnectAlerts("h"); got != tc.want {
				t.Errorf("disconnect alerts: %v, want %v", got, tc.want)
			}
		})
	}
}

func TestHostDownThresholdFollowsThePolicy(t *testing.T) {
	r := newHostDownRig(t)
	for _, id := range []string{"global", "short", "long"} {
		r.host(id, nil, time.Now().UTC())
		r.reg.Register(id, false, "")
		r.reg.Unregister(id)
	}
	r.exec(`INSERT INTO host_policy_overrides (host_id, settings) VALUES ('short', '{"reporting": {"host_down_threshold_seconds": 1}}'), ('long', '{"reporting": {"host_down_threshold_seconds": 3600}}')`)
	time.Sleep(1100 * time.Millisecond)
	if got := r.sweep(); got != 1 {
		t.Errorf("with the global 30 seconds %d hosts are down, want only the one with a threshold of 1 second", got)
	}
	r.exec(`UPDATE alert_config SET metadata = '{"threshold": 1}' WHERE alert_type = 'host_down'`)
	if got := r.sweep(); got != 2 {
		t.Errorf("with a global threshold of 1 second %d hosts are down, want every host but the one with an hour", got)
	}
}

func TestAPolicyReachesHostsWithTheOldDefault(t *testing.T) {
	r := newHostDownRig(t)
	r.exec(`INSERT INTO policies (id, name, settings) VALUES ('p', 'p', '{"version": 1}')`)
	for _, id := range []string{"a", "b", "c"} {
		r.host(id, true, time.Now().UTC().Add(-48*time.Hour))
	}
	r.exec(`INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ('p', 'host', 'a'), ('p', 'host', 'b')`)
	if got := r.sweep(); got != 3 {
		t.Fatalf("before the move %d of 3 hosts alert", got)
	}
	r.copyToPolicies()
	if got := r.sweep(); got != 3 {
		t.Errorf("after the move %d of 3 hosts alert", got)
	}
	r.exec(`UPDATE policies SET settings = '{"version": 1, "reporting": {"host_down_alerts": false}}' WHERE id = 'p'`)
	if got := r.sweep(); got != 1 || r.disconnectAlerts("a") || !r.disconnectAlerts("c") {
		t.Errorf("with the policy Off for two hosts, %d alert; on a disconnect a %v, c %v", got, r.disconnectAlerts("a"), r.disconnectAlerts("c"))
	}
	r.exec(`UPDATE policies SET settings = '{"version": 1, "reporting": {"host_down_alerts": false}}' WHERE is_default`)
	if got := r.sweep(); got != 0 {
		t.Errorf("with the Default policy Off as well, %d alert", got)
	}
}

func TestUnreadableAlertSettingsAreAnErrorAndAMissingRowIsOff(t *testing.T) {
	for _, table := range []string{"settings", "alert_config"} {
		for name, tc := range map[string]struct {
			sql    string
			failed bool
		}{
			"unreadable": {"ALTER TABLE " + table + " RENAME TO gone", true},
			"no row":     {"DELETE FROM " + table, false},
		} {
			t.Run(table+" "+name, func(t *testing.T) {
				r := newHostDownRig(t)
				r.host("h", nil, time.Now().UTC().Add(-48*time.Hour))
				if n := r.sweep(); n != 1 {
					t.Fatalf("before the change %d alerts", n)
				}
				r.exec(tc.sql)
				var logs bytes.Buffer
				log, emit := slog.New(slog.NewTextHandler(&logs, nil)), notifications.NewEmitter(nil, nil, nil)
				n, err := ProcessHostStatusMonitor(context.Background(), r.d, "", r.reg, emit, log)
				if n != 0 || (err != nil) != tc.failed {
					t.Errorf("periodic check: %d alerts, error %v", n, err)
				}
				OnDisconnect(context.Background(), r.d, "h", "", time.Now(), emit, log)
				if s := logs.String(); strings.Contains(s, "level=WARN") != tc.failed || strings.Contains(s, "emitted alert event") {
					t.Errorf("disconnect log: %q", s)
				}
			})
		}
	}
}
