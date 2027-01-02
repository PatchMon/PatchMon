package migrate_test

import (
	"context"
	"testing"
	"time"

	pmmigrate "github.com/PatchMon/PatchMon/server-source-code/internal/migrate"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/jackc/pgx/v5"
)

const beforeCompliancePolicy, withCompliancePolicy = 134, 137

type complianceRig struct {
	t    *testing.T
	url  string
	conn *pgx.Conn
}

func newComplianceRig(t *testing.T) *complianceRig {
	t.Helper()
	url, conn := scratchDatabase(t)
	migrateTo(t, pmmigrate.Open, url, beforeCompliancePolicy)
	return &complianceRig{t: t, url: url, conn: conn}
}

func (r *complianceRig) exec(sql string, args ...any) {
	r.t.Helper()
	if _, err := r.conn.Exec(context.Background(), sql, args...); err != nil {
		r.t.Fatalf("%s: %v", sql, err)
	}
}

func (r *complianceRig) text(sql string, args ...any) (s string) {
	r.t.Helper()
	if err := r.conn.QueryRow(context.Background(), sql, args...).Scan(&s); err != nil {
		r.t.Fatalf("%s: %v", sql, err)
	}
	return s
}

func (r *complianceRig) host(id string, enabled, onDemand bool) {
	r.t.Helper()
	r.exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key, compliance_enabled, compliance_on_demand_only) VALUES ($1, $1, 'linux', '1', NOW(), $1, $1, $2, $3)`, id, enabled, onDemand)
}

const defaultCompliance = `SELECT COALESCE(settings -> 'integrations' ->> 'compliance_mode', 'unset') || ' ' || COALESCE(settings -> 'integrations' ->> 'compliance_scan_interval_minutes', 'unset') FROM policies WHERE is_default`

const oldCompliance = `SELECT default_compliance_mode || ' ' || compliance_scan_interval FROM settings`

func TestTheDefaultPolicyTakesOverTheComplianceSettings(t *testing.T) {
	for mode, want := range map[string]string{"disabled": "off", "on-demand": "on_demand", "enabled": "scheduled", "": "on_demand", "other": "on_demand"} {
		t.Run("mode "+mode, func(t *testing.T) {
			r := newComplianceRig(t)
			r.exec(`UPDATE settings SET default_compliance_mode = $1, compliance_scan_interval = 360`, mode)
			migrateTo(t, pmmigrate.Open, r.url, withCompliancePolicy)
			old := map[string]string{"off": "disabled", "on_demand": "on-demand", "scheduled": "enabled"}[want]
			if got := r.text(oldCompliance); got != old+" 360" {
				t.Errorf("the old settings say %s, want %s 360", got, old)
			}
			if got := r.text(defaultCompliance); got != want+" 360" {
				t.Errorf("Default has %s, want %s 360", got, want)
			}
			if got := r.text(`SELECT settings -> 'integrations' ->> 'vuln_scanning_enabled' FROM policies WHERE is_default`); got != "false" {
				t.Errorf("CVE scanning became %s", got)
			}
			assertValidSettings(t, r.conn)
		})
	}
	t.Run("a value of its own stays", func(t *testing.T) {
		r := newComplianceRig(t)
		r.exec(`UPDATE settings SET default_compliance_mode = 'enabled', compliance_scan_interval = 360`)
		r.exec(`UPDATE policies SET settings = jsonb_set(settings, '{integrations,compliance_mode}', '"off"') WHERE is_default`)
		r.host("h", true, false)
		migrateTo(t, pmmigrate.Open, r.url, withCompliancePolicy)
		if got := r.text(defaultCompliance); got != "off 360" {
			t.Errorf("Default has %s", got)
		}
		if got := r.text(oldCompliance); got != "disabled 360" {
			t.Errorf("the old settings say %s, not what Default has", got)
		}
		if got := r.text(`SELECT count(*)::text FROM host_policy_overrides`); got != "0" {
			t.Errorf("%s overrides were made although Default already decided", got)
		}
	})
}

func TestNoHostScansDifferentlyAfterTheComplianceMove(t *testing.T) {
	for _, global := range []string{"disabled", "on-demand", "enabled"} {
		t.Run(global, func(t *testing.T) {
			r := newComplianceRig(t)
			r.exec(`UPDATE settings SET default_compliance_mode = $1, compliance_scan_interval = 720`, global)
			r.exec(`INSERT INTO policies (id, name, priority, settings) VALUES ('sets', 'sets', 10, '{"version": 1, "integrations": {"compliance_mode": "scheduled"}}'), ('plain', 'plain', 5, '{"version": 1}')`)
			r.exec(`INSERT INTO host_groups (id, name, updated_at) VALUES ('sets', 'sets', NOW()), ('plain', 'plain', NOW())`)
			r.exec(`INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ('sets', 'group', 'sets'), ('plain', 'group', 'plain')`)
			want := map[string]string{}
			states := map[string][2]bool{"off": {false, true}, "on_demand": {true, true}, "scheduled": {true, false}}
			for mode, columns := range states {
				for _, where := range []string{"alone", "plain", "override", "cleared", "pending"} {
					id := mode + "-" + where
					r.host(id, columns[0], columns[1])
					want[id] = mode
					switch where {
					case "plain":
						r.exec(`INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ($1, $1, 'plain')`, id)
					case "override":
						r.exec(`INSERT INTO host_policy_overrides (host_id, settings, legacy_copy) VALUES ($1, jsonb_build_object('version', 1, 'integrations', jsonb_build_object('compliance_mode', $2::text)), true)`, id, mode)
					case "cleared":
						r.exec(`INSERT INTO host_policy_overrides (host_id, settings) VALUES ($1, '{"version": 1, "integrations": {"docker_enabled": true}, "reboot": {"wait_minutes": 5}}')`, id)
					case "pending":
						r.exec(`INSERT INTO host_pending_config (host_id, compliance_enabled, compliance_on_demand_only, created_at, updated_at) VALUES ($1, true, false, NOW(), NOW())`, id)
						want[id] = "scheduled"
					}
				}
			}
			r.host("by-policy", false, true)
			r.exec(`INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ('by-policy', 'by-policy', 'sets')`)
			want["by-policy"] = "scheduled"
			columns := `SELECT string_agg(id || compliance_enabled || compliance_on_demand_only, ',' ORDER BY id) || (SELECT count(*) FROM host_pending_config) FROM hosts`
			before := r.text(columns)

			for _, step := range []uint{withCompliancePolicy, beforeCompliancePolicy, withCompliancePolicy} {
				migrateTo(t, pmmigrate.Open, r.url, step)
				if got := r.text(columns); got != before {
					t.Fatalf("version %d changed hosts:\n%s\n%s", step, before, got)
				}
				assertValidSettings(t, r.conn)
				if step == beforeCompliancePolicy {
					if got := r.text(`SELECT (SELECT count(*) FROM policies WHERE settings::text LIKE '%scan_interval%') + (SELECT count(*) FROM host_policy_overrides WHERE settings::text LIKE '%scan_interval%') || ''`); got != "0" {
						t.Errorf("down leaves %s documents the previous version cannot save", got)
					}
					continue
				}
				d, err := pgtest.Connect(context.Background(), r.url, 2, 1)
				if err != nil {
					t.Fatal(err)
				}
				resolver := policy.NewResolver(store.NewPoliciesStore(d))
				for id, mode := range want {
					e, err := resolver.ForHost(context.Background(), id)
					if err != nil {
						t.Fatal(err)
					}
					if got := e.Integrations.ComplianceMode; got == nil || *got != mode {
						t.Errorf("version %d, %s: the policy gives %v, the host has %s", step, id, got, mode)
					}
					if m := e.Integrations.ComplianceScanIntervalMinutes; m == nil || *m != 720 {
						t.Errorf("%s: interval %v", id, m)
					}
				}
				d.Close()
			}
			if got := r.text(`SELECT settings::text FROM host_policy_overrides WHERE host_id = 'scheduled-cleared'`); global != "enabled" && got != `{"reboot": {"wait_minutes": 5}, "version": 1, "integrations": {"docker_enabled": true, "compliance_mode": "scheduled"}}` {
				t.Errorf("the override lost something: %s", got)
			}
			if got := r.text(`SELECT count(*)::text FROM hosts WHERE (compliance_enabled AND NOT compliance_on_demand_only) <> (compliance_interval_sent IS NOT DISTINCT FROM 720) OR compliance_interval_sent_at IS NOT NULL`); got != "0" {
				t.Errorf("%s hosts have the wrong interval on record", got)
			}
			follow := map[string]string{"disabled": "off", "on-demand": "on_demand", "enabled": "scheduled"}[global]
			if got := r.text(`SELECT count(*)::text FROM host_policy_overrides WHERE host_id = $1`, follow+"-alone"); got != "0" {
				t.Errorf("a host that already matches Default got an override")
			}
		})
	}
}

func TestMovingComplianceOfManyHostsIsQuick(t *testing.T) {
	r := newComplianceRig(t)
	r.exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key, compliance_enabled, compliance_on_demand_only)
		SELECT 'h' || n, 'h' || n, 'linux', '1', NOW(), 'h' || n, 'h' || n, true, n % 2 = 0 FROM generate_series(1, 50000) n`)
	start := time.Now()
	migrateTo(t, pmmigrate.Open, r.url, withCompliancePolicy)
	if took := time.Since(start); took > 60*time.Second {
		t.Errorf("50000 hosts took %s", took)
	} else {
		t.Logf("50000 hosts in %s", took)
	}
}
