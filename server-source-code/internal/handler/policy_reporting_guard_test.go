package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const quietSettings = `{"version":1,"reporting":{"host_down_alerts":false}}`

func (f *policiesFixture) as(role string) {
	f.ctx = context.WithValue(f.ctx, middleware.UserRoleKey, role)
}

func (f *policiesFixture) roles() {
	f.t.Helper()
	f.exec(`INSERT INTO role_permissions (id, role, can_manage_policies, can_manage_patching, can_view_hosts, can_manage_hosts, can_manage_settings, updated_at)
		VALUES ('r1', 'policies-only', true, true, true, false, false, NOW()), ('r2', 'settings-only', false, false, true, false, true, NOW())`)
}

func wantReportingRefusal(t *testing.T, what string, code int, body string) {
	t.Helper()
	var b struct{ Code string }
	_ = json.Unmarshal([]byte(body), &b)
	if code != http.StatusForbidden || b.Code != "reporting_permission_required" {
		t.Errorf("%s: %d %s", what, code, body)
	}
}

func TestReportingOnAnEmptyGroupNeedsManageHosts(t *testing.T) {
	f := newPoliciesFixture(t)
	f.roles()
	f.group("empty")
	f.group("quiet")
	f.group("two")
	quiet := f.create(`{"name":"Quiet","settings":` + quietSettings + `}`)
	plain := f.create(`{"name":"Plain","priority":1,"settings":{"version":1}}`)
	other := f.create(`{"name":"Other","settings":{"version":1,"reporting":{"host_down_alerts":true}}}`)
	f.assign(quiet.ID, "group", "quiet")
	f.assign(quiet.ID, "group", "two")
	f.assign(other.ID, "group", "two")
	var assignment string
	if err := f.d.RawQueryRow(f.ctx, `SELECT id FROM policy_assignments WHERE target_id = 'quiet'`).Scan(&assignment); err != nil {
		t.Fatal(err)
	}
	state := func() (s string) {
		t.Helper()
		if err := f.d.RawQueryRow(f.ctx, `SELECT (SELECT string_agg(policy_id || target_id, ',' ORDER BY policy_id, target_id) FROM policy_assignments) || (SELECT string_agg(id || priority || settings::text, ',' ORDER BY id) FROM policies)`).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	before := state()
	f.as("policies-only")

	t.Run("assign", func(t *testing.T) {
		rec := f.assign(quiet.ID, "group", "empty")
		wantReportingRefusal(t, "assign", rec.Code, rec.Body.String())
		if !strings.Contains(rec.Body.String(), `"group_name":"empty-name"`) {
			t.Errorf("the group is not named: %s", rec.Body.String())
		}
	})
	t.Run("assign a policy without the section above it", func(t *testing.T) {
		rec := f.assign(plain.ID, "group", "quiet")
		wantReportingRefusal(t, "assign", rec.Code, rec.Body.String())
	})
	t.Run("unassign", func(t *testing.T) {
		rec := f.do(f.h.RemoveAssignment, http.MethodDelete, "/", "", "policyId", quiet.ID, "assignmentId", assignment)
		wantReportingRefusal(t, "unassign", rec.Code, rec.Body.String())
	})
	t.Run("change the section", func(t *testing.T) {
		rec := f.do(f.h.Update, http.MethodPut, "/", `{"name":"Quiet","settings":{"version":1,"reporting":{"host_down_alerts":true}}}`, "policyId", quiet.ID)
		wantReportingRefusal(t, "change", rec.Code, rec.Body.String())
	})
	t.Run("add the section", func(t *testing.T) {
		rec := f.do(f.h.Update, http.MethodPut, "/", `{"name":"Plain","settings":`+quietSettings+`}`, "policyId", plain.ID)
		wantReportingRefusal(t, "add", rec.Code, rec.Body.String())
	})
	t.Run("remove the section", func(t *testing.T) {
		rec := f.do(f.h.Update, http.MethodPut, "/", `{"name":"Quiet","settings":{"version":1}}`, "policyId", quiet.ID)
		wantReportingRefusal(t, "remove", rec.Code, rec.Body.String())
	})
	t.Run("change the priority", func(t *testing.T) {
		rec := f.do(f.h.Update, http.MethodPut, "/", `{"name":"Other","priority":2,"settings":{"version":1,"reporting":{"host_down_alerts":true}}}`, "policyId", other.ID)
		wantReportingRefusal(t, "priority", rec.Code, rec.Body.String())
	})
	t.Run("reorder", func(t *testing.T) {
		rec := f.do(f.h.Reorder, http.MethodPost, "/", `{"policy_ids":["`+plain.ID+`","`+other.ID+`","`+quiet.ID+`"]}`)
		wantReportingRefusal(t, "reorder", rec.Code, rec.Body.String())
	})
	t.Run("delete", func(t *testing.T) {
		rec := f.do(f.h.Delete, http.MethodDelete, "/", "", "policyId", quiet.ID)
		wantReportingRefusal(t, "delete", rec.Code, rec.Body.String())
	})
	if got := state(); got != before {
		t.Errorf("a refused write changed something:\n%s\n%s", before, got)
	}
	t.Run("allowed", func(t *testing.T) {
		if rec := f.assign(plain.ID, "group", "empty"); rec.Code != http.StatusCreated {
			t.Errorf("a policy without the section: %d %s", rec.Code, rec.Body.String())
		}
		if rec := f.do(f.h.Update, http.MethodPut, "/", `{"name":"Renamed","settings":`+quietSettings+`}`, "policyId", quiet.ID); rec.Code != http.StatusOK {
			t.Errorf("rename: %d %s", rec.Code, rec.Body.String())
		}
		f.as("superadmin")
		if rec := f.assign(quiet.ID, "group", "empty"); rec.Code != http.StatusCreated {
			t.Errorf("with can_manage_hosts: %d %s", rec.Code, rec.Body.String())
		}
	})
}

func TestTokensForAGroupWithItsOwnReportingNeedManageHosts(t *testing.T) {
	f := newPoliciesFixture(t)
	f.roles()
	f.group("quiet")
	f.group("plain")
	quiet := f.create(`{"name":"Quiet","settings":` + quietSettings + `}`)
	hosts := store.NewHostsStore(f.d)
	h := NewAutoEnrollmentHandler(store.NewAutoEnrollmentStore(f.d), store.NewHostGroupsStore(f.d), hosts, store.NewSettingsStore(f.d), &fakePresence{seen: map[string]bool{}}, slog.New(slog.DiscardHandler), &config.Config{}).
		WithPolicyGuard(NewPolicyGuard(store.NewPermissionsStore(f.d)).WithAudit(store.NewAuditLogsStore(f.d)))
	e := &enrolFixture{t: t, d: f.d, hosts: hosts, h: h}
	id, key, secret := e.token(100, 0)
	f.exec(`UPDATE auto_enrollment_tokens SET default_host_group_id = 'quiet' WHERE id = $1`, id)
	f.assign(quiet.ID, "group", "quiet")

	if code, out := e.enrol(key, secret, map[string]interface{}{"friendly_name": "joins", "machine_id": "m-joins"}); code != http.StatusCreated {
		t.Errorf("a token that already points at the group must keep enrolling: %d %v", code, out)
	}
	f.as("settings-only")
	create := func(group string) (int, string) {
		rec := f.do(h.Create, http.MethodPost, "/", `{"token_name":"t-`+group+`","default_host_group_id":"`+group+`"}`)
		return rec.Code, rec.Body.String()
	}
	code, body := create("quiet")
	wantReportingRefusal(t, "create", code, body)
	f.exec(`UPDATE auto_enrollment_tokens SET default_host_group_id = 'plain' WHERE id = $1`, id)
	rec := f.do(h.Update, http.MethodPatch, "/", `{"default_host_group_id":"quiet"}`, "tokenId", id)
	wantReportingRefusal(t, "change", rec.Code, rec.Body.String())
	if code, body := create("plain"); code != http.StatusCreated {
		t.Errorf("a group without such a policy: %d %s", code, body)
	}
	f.as("superadmin")
	if code, body := create("quiet"); code != http.StatusCreated {
		t.Errorf("with can_manage_hosts: %d %s", code, body)
	}
}

func (f *policiesFixture) audited(event, key, want string) int {
	f.t.Helper()
	return f.count(`SELECT count(*) FROM audit_logs WHERE event = $1 AND details::jsonb -> $2 = $3::text::jsonb`, event, key, want)
}

func TestTheAuditHoldsTheSettingsOfCreatedAndDeletedPolicies(t *testing.T) {
	f := newPoliciesFixture(t)
	f.host("h1")
	p := f.create(`{"name":"Quiet","settings":` + quietSettings + `}`)
	if n := f.audited(auditEventPolicyCreated, "settings", quietSettings); n != 1 {
		t.Errorf("create: %d rows hold the settings", n)
	}
	if rec := f.do(f.h.Delete, http.MethodDelete, "/", "", "policyId", p.ID); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body.String())
	}
	if n := f.audited(auditEventPolicyDeleted, "settings_before", quietSettings); n != 1 {
		t.Errorf("delete: %d rows hold the settings", n)
	}
	f.exec(`INSERT INTO host_policy_overrides (host_id, settings) VALUES ('h1', $1::text::jsonb)`, quietSettings)
	if rec := f.do(f.h.DeleteOverride, http.MethodDelete, "/", "", "hostId", "h1"); rec.Code != http.StatusNoContent {
		t.Fatalf("delete the override: %d %s", rec.Code, rec.Body.String())
	}
	if n := f.audited(auditEventHostOverrideCleared, "settings_before", quietSettings); n != 1 {
		t.Errorf("override delete: %d rows hold the settings", n)
	}
}

func TestGroupChangesThatAlterAHostsSettingsAreAudited(t *testing.T) {
	f := newPoliciesFixture(t)
	f.host("h1")
	f.host("h2")
	f.group("quiet")
	f.group("plain")
	p := f.create(`{"name":"Quiet","settings":{"version":1,"reporting":{"host_down_alerts":false},"integrations":{"vuln_scanning_enabled":true}}}`)
	f.assign(p.ID, "group", "quiet")
	guard := NewPolicyGuard(store.NewPermissionsStore(f.d)).WithAudit(store.NewAuditLogsStore(f.d))
	hh := NewHostsHandler(store.NewHostsStore(f.d), store.NewHostGroupsStore(f.d), store.NewSettingsStore(f.d), nil, nil, nil, nil, f.d, nil).WithPolicyGuard(guard)
	gh := NewHostGroupsHandler(store.NewHostGroupsStore(f.d), store.NewHostsStore(f.d)).WithPolicyGuard(guard)
	const none = `{"docker_enabled":null,"compliance_mode":"on_demand","compliance_scan_interval_minutes":1440,"openscap_enabled":null,"docker_bench_enabled":null,"vuln_scanning_enabled":`
	const global, off = `{"integrations":` + none + `false},"reporting":{"host_down_alerts":null,"host_down_threshold_seconds":null}}`,
		`{"integrations":` + none + `true},"reporting":{"host_down_alerts":false,"host_down_threshold_seconds":null}}`
	step := func(what string, fn http.HandlerFunc, method, body, want string, params ...string) {
		t.Helper()
		f.exec(`DELETE FROM audit_logs`)
		if rec := f.do(fn, method, "/hosts/groups", body, params...); rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", what, rec.Code, rec.Body.String())
		}
		rows := f.count(`SELECT count(*) FROM audit_logs WHERE event = $1`, auditEventGroupSettingsChanged)
		if want == "" && rows != 0 || want != "" && (rows != 1 || f.audited(auditEventGroupSettingsChanged, "changes", want) != 1) {
			t.Errorf("%s: %d rows, want %q", what, rows, want)
		}
	}
	change := func(host, before, after string) string {
		return `{"host_id":"` + host + `","before":` + before + `,"after":` + after + `}`
	}
	step("another group", hh.BulkUpdateGroups, http.MethodPut, `{"hostIds":["h1"],"groupIds":["plain"]}`, "")
	step("join, bulk add", hh.BulkAddGroups, http.MethodPost, `{"hostIds":["h1","h2"],"groupIds":["quiet"]}`, "["+change("h1", global, off)+","+change("h2", global, off)+"]")
	step("leave, bulk set", hh.BulkUpdateGroups, http.MethodPut, `{"hostIds":["h1"],"groupIds":[]}`, "["+change("h1", off, global)+"]")
	step("join, one host", hh.UpdateGroups, http.MethodPut, `{"groupIds":["quiet"]}`, "["+change("h1", global, off)+"]", "hostId", "h1")
	step("delete the group", gh.Delete, http.MethodDelete, "", "["+change("h1", off, global)+","+change("h2", off, global)+"]", "id", "quiet")
}

// whileWaiting runs write until it waits for the policy lock, changes the database as another user would, and lets it go on.
func (f *policiesFixture) whileWaiting(change string, write func()) {
	f.t.Helper()
	tx, err := f.d.Begin(f.ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(f.ctx, `SELECT pg_advisory_xact_lock(hashtext('policies_write'))`); err != nil {
		f.t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { defer close(done); write() }()
	for end := time.Now().Add(20 * time.Second); f.count(`SELECT count(*) FROM pg_locks WHERE locktype = 'advisory' AND NOT granted AND database = (SELECT oid FROM pg_database WHERE datname = current_database())`) == 0; {
		if time.Now().After(end) {
			f.t.Fatal("the write never waited for the lock")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := tx.Exec(f.ctx, change); err != nil {
		f.t.Fatal(err)
	}
	if err := tx.Commit(f.ctx); err != nil {
		f.t.Fatal(err)
	}
	<-done
}

func TestAStaleWriteIsCheckedAgainstWhatIsStoredNow(t *testing.T) {
	f := newPoliciesFixture(t)
	f.roles()
	f.host("h1")
	p := f.create(`{"name":"P","settings":{"version":1}}`)
	var code int
	var body string
	save := func(fn http.HandlerFunc, doc string, params ...string) func() {
		return func() {
			rec := f.do(fn, http.MethodPut, "/", doc, params...)
			code, body = rec.Code, rec.Body.String()
		}
	}
	stored := func(sql string) (s string) {
		t.Helper()
		if err := f.d.RawQueryRow(f.ctx, sql).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	f.as("policies-only")
	f.whileWaiting(`UPDATE policies SET settings = '`+quietSettings+`' WHERE id = '`+p.ID+`'`, save(f.h.Update, `{"name":"P","settings":{"version":1}}`, "policyId", p.ID))
	wantReportingRefusal(t, "policy", code, body)
	if s := stored(`SELECT settings::text FROM policies WHERE id = '` + p.ID + `'`); !strings.Contains(s, "reporting") {
		t.Errorf("the section was lost: %s", s)
	}
	f.whileWaiting(`INSERT INTO host_policy_overrides (host_id, settings) VALUES ('h1', '`+quietSettings+`')`, save(f.h.PutOverride, `{"settings":{"version":1}}`, "hostId", "h1"))
	wantReportingRefusal(t, "override", code, body)
	if s := stored(`SELECT settings::text FROM host_policy_overrides`); !strings.Contains(s, "reporting") {
		t.Errorf("the override's section was lost: %s", s)
	}

	f.as("superadmin")
	const loud = `{"version":1,"reporting":{"host_down_alerts":true}}`
	f.whileWaiting(`UPDATE policies SET settings = '`+loud+`' WHERE id = '`+p.ID+`'`, save(f.h.Update, `{"name":"P","settings":{"version":1}}`, "policyId", p.ID))
	if n := f.audited(auditEventPolicyUpdated, "settings_before", loud); code != http.StatusOK || n != 1 {
		t.Errorf("policy: %d %s, %d audit rows hold what was stored", code, body, n)
	}
	f.whileWaiting(`UPDATE host_policy_overrides SET settings = '`+loud+`'`, save(f.h.PutOverride, `{"settings":{"version":1}}`, "hostId", "h1"))
	if n := f.audited(auditEventHostOverrideSet, "settings_before", loud); code != http.StatusOK || n != 1 {
		t.Errorf("override: %d %s, %d audit rows hold what was stored", code, body, n)
	}
}

func TestTheHostDownSwitchIsReadWithoutTheRestOfTheAlertSettings(t *testing.T) {
	f := newPoliciesFixture(t)
	h := NewAlertConfigHandler(store.NewAlertConfigStore(f.d))
	want := func(body string) {
		t.Helper()
		if rec := f.do(h.HostDownEnabled, http.MethodGet, "/", ""); rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != body {
			t.Errorf("%d %s, want %s", rec.Code, rec.Body.String(), body)
		}
	}
	want(`{"enabled":true}`)
	f.exec(`UPDATE alert_config SET is_enabled = false WHERE alert_type = 'host_down'`)
	want(`{"enabled":false}`)
	f.exec(`DELETE FROM alert_config WHERE alert_type = 'host_down'`)
	want(`{"enabled":false}`)
}

func TestATokenMovesOnlyBetweenGroupsThatGiveTheSame(t *testing.T) {
	f := newPoliciesFixture(t)
	f.roles()
	for _, g := range []string{"quiet", "quiet2", "scans", "plain"} {
		f.group(g)
	}
	quiet := f.create(`{"name":"Quiet","settings":` + quietSettings + `}`)
	scans := f.create(`{"name":"Scans","settings":{"version":1,"integrations":{"compliance_mode":"off"}}}`)
	f.assign(quiet.ID, "group", "quiet")
	f.assign(quiet.ID, "group", "quiet2")
	f.assign(scans.ID, "group", "scans")
	hosts := store.NewHostsStore(f.d)
	h := NewAutoEnrollmentHandler(store.NewAutoEnrollmentStore(f.d), store.NewHostGroupsStore(f.d), hosts, store.NewSettingsStore(f.d), &fakePresence{seen: map[string]bool{}}, slog.New(slog.DiscardHandler), &config.Config{}).
		WithPolicyGuard(NewPolicyGuard(store.NewPermissionsStore(f.d)).WithAudit(store.NewAuditLogsStore(f.d)))
	e := &enrolFixture{t: t, d: f.d, hosts: hosts, h: h}
	id, _, _ := e.token(100, 0)
	const reporting, integrations = "reporting_permission_required", "integrations_permission_required"
	for _, tc := range []struct{ name, group, active, body, refused string }{
		{"away from a group with reporting, to none", "quiet", "true", `{"default_host_group_id":""}`, reporting},
		{"away from it, to another group", "quiet", "true", `{"default_host_group_id":"plain"}`, reporting},
		{"away from a group with integrations", "scans", "true", `{"default_host_group_id":""}`, integrations},
		{"from one to the other", "quiet", "true", `{"default_host_group_id":"scans"}`, integrations},
		{"to a group with reporting", "plain", "true", `{"default_host_group_id":"quiet"}`, reporting},
		{"between groups that give the same", "quiet", "true", `{"default_host_group_id":"quiet2"}`, ""},
		{"between groups that give nothing", "plain", "true", `{"default_host_group_id":""}`, ""},
		{"the same group sent again", "quiet", "true", `{"default_host_group_id":"quiet","token_name":"n"}`, ""},
		{"another field", "quiet", "true", `{"max_hosts_per_day":5}`, ""},
		{"switched on", "quiet", "false", `{"is_active":true}`, reporting},
		{"switched on and moved away", "quiet", "false", `{"is_active":true,"default_host_group_id":""}`, reporting},
		{"switched on and moved to a group that gives the same", "quiet", "false", `{"is_active":true,"default_host_group_id":"quiet2"}`, reporting},
		{"switched on in a group that gives nothing", "plain", "false", `{"is_active":true}`, ""},
		{"switched off and moved away", "quiet", "true", `{"is_active":false,"default_host_group_id":""}`, reporting},
		{"an expired token gets more time", "quiet", "expired", `{"expires_at":"2099-01-01T00:00:00Z"}`, reporting},
		{"an expired token loses its end", "scans", "expired", `{"expires_at":"2099-01-01T00:00:00Z","token_name":"n"}`, integrations},
		{"an expired token moves away", "quiet", "expired", `{"default_host_group_id":""}`, reporting},
		{"an expired token elsewhere gets more time", "plain", "expired", `{"expires_at":"2099-01-01T00:00:00Z"}`, ""},
		{"an expired token is renamed", "quiet", "expired", `{"token_name":"n"}`, ""},
		{"a valid token gets more time", "quiet", "true", `{"expires_at":"2099-01-01T00:00:00Z"}`, ""},
		{"switched off", "quiet", "true", `{"is_active":false}`, ""},
		{"moved while off", "quiet", "false", `{"default_host_group_id":"scans"}`, integrations},
		{"moved to none while off", "quiet", "false", `{"default_host_group_id":""}`, reporting},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f.exec(`UPDATE auto_enrollment_tokens SET default_host_group_id = $2, is_active = $3::text <> 'false',
				expires_at = CASE WHEN $3::text = 'expired' THEN (NOW() AT TIME ZONE 'UTC') - interval '1 hour' END WHERE id = $1`, id, tc.group, tc.active)
			const row = `SELECT COALESCE(default_host_group_id, '') || is_active FROM auto_enrollment_tokens WHERE id = $1`
			before := f.text(row, id)
			f.as("settings-only")
			rec := f.do(h.Update, http.MethodPatch, "/", tc.body, "tokenId", id)
			if tc.refused == "" {
				if rec.Code != http.StatusOK {
					t.Errorf("%d %s", rec.Code, rec.Body.String())
				}
				return
			}
			if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), tc.refused) || f.text(row, id) != before {
				t.Errorf("%d %s, token %s, before %s", rec.Code, rec.Body.String(), f.text(row, id), before)
			}
			f.as("superadmin")
			if rec := f.do(h.Update, http.MethodPatch, "/", tc.body, "tokenId", id); rec.Code != http.StatusOK {
				t.Errorf("with can_manage_hosts: %d %s", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestATokenIsCheckedAgainstThePoliciesOfTheMomentItIsSaved(t *testing.T) {
	f := newPoliciesFixture(t)
	f.roles()
	f.group("g")
	p := f.create(`{"name":"P","settings":{"version":1}}`)
	f.assign(p.ID, "group", "g")
	h := NewAutoEnrollmentHandler(store.NewAutoEnrollmentStore(f.d), store.NewHostGroupsStore(f.d), store.NewHostsStore(f.d), store.NewSettingsStore(f.d), &fakePresence{seen: map[string]bool{}}, slog.New(slog.DiscardHandler), &config.Config{}).
		WithPolicyGuard(NewPolicyGuard(store.NewPermissionsStore(f.d)))
	f.as("settings-only")
	var code int
	var body string
	f.whileWaiting(`UPDATE policies SET settings = '`+quietSettings+`' WHERE id = '`+p.ID+`'`, func() {
		rec := f.do(h.Create, http.MethodPost, "/", `{"token_name":"t","default_host_group_id":"g"}`)
		code, body = rec.Code, rec.Body.String()
	})
	wantReportingRefusal(t, "create", code, body)
	if n := f.count(`SELECT count(*) FROM auto_enrollment_tokens`); n != 0 {
		t.Errorf("%d tokens were saved", n)
	}
}

func TestATokenCannotLeaveAStricterPolicyBehind(t *testing.T) {
	f := newPoliciesFixture(t)
	f.roles()
	f.exec(`INSERT INTO role_permissions (id, role, can_manage_settings, can_manage_hosts, can_manage_patching, updated_at) VALUES ('r3', 'may-patch', true, true, true, NOW())`)
	hosts := store.NewHostsStore(f.d)
	h := NewAutoEnrollmentHandler(store.NewAutoEnrollmentStore(f.d), store.NewHostGroupsStore(f.d), hosts, store.NewSettingsStore(f.d), &fakePresence{seen: map[string]bool{}}, slog.New(slog.DiscardHandler), &config.Config{}).
		WithPolicyGuard(NewPolicyGuard(store.NewPermissionsStore(f.d)).WithAudit(store.NewAuditLogsStore(f.d)))
	e := &enrolFixture{t: t, d: f.d, hosts: hosts, h: h}
	id, _, _ := e.token(100, 0)
	f.group("strict")
	f.group("plain")
	f.exec(`INSERT INTO policies (id, name, priority, settings) VALUES ('strict', 'strict', 10, '{}')`)
	f.exec(`INSERT INTO policy_assignments (id, policy_id, target_type, target_id) VALUES ('strict', 'strict', 'group', 'strict')`)
	groups := NewHostGroupsHandler(store.NewHostGroupsStore(f.d), hosts).WithPolicyGuard(NewPolicyGuard(store.NewPermissionsStore(f.d)).WithAudit(store.NewAuditLogsStore(f.d)))
	const (
		automatic = `{"version":1,"schedule":{"trigger":"on_available"}}`
		rebooting = `{"version":1,"schedule":{"trigger":"on_available"},"reboot":{"reboot_policy":"always"}}`
		manual    = `{"version":1,"schedule":{"trigger":"manual"}}`
		noReboot  = `{"version":1,"reboot":{"reboot_policy":"never"}}`
		patching  = "patching_permission_required"
		reboot    = "reboot_permission_required"
	)
	for _, tc := range []struct{ name, def, group, to, role, refused string }{
		{"manual to none, Default patches by itself", automatic, manual, "", "settings-only", patching},
		{"manual to a plain group, Default patches by itself", automatic, manual, "plain", "settings-only", patching},
		{"manual to none, and Default reboots", rebooting, manual, "", "may-patch", reboot},
		{"no reboots to none, Default reboots", rebooting, noReboot, "", "may-patch", reboot},
		{"no reboots to a plain group, Default reboots", rebooting, noReboot, "plain", "may-patch", reboot},
		{"four-eyes to none", manual, strictSettings, "", "may-patch", approvalRulesPermissionCode},
		{"four-eyes to a plain group", manual, strictSettings, "plain", "may-patch", approvalRulesPermissionCode},
		{"automatic to none, Default patches in another way", rebooting, `{"version":1,"schedule":{"trigger":"on_available"},"reboot":{"reboot_policy":"never"}}`, "", "settings-only", patching},
		{"automatic to none, Default the same", automatic, automatic, "", "settings-only", ""},
		{"automatic to none, Default manual", manual, automatic, "", "settings-only", ""},
		{"rebooting to none, Default the same", rebooting, rebooting, "", "settings-only", ""},
		{"four-eyes to none, Default has it too", strictSettings, strictSettings, "", "settings-only", ""},
		{"manual to none with the permission", automatic, manual, "", "may-patch", ""},
	} {
		for _, active := range []bool{true, false} {
			if tc.to == "" {
				for way, change := range map[string]func() (int, string){
					"deleting the group": func() (int, string) {
						rec := f.do(groups.Delete, http.MethodDelete, "/", "", "id", "strict")
						return rec.Code, rec.Body.String()
					},
					"taking the policy off": func() (int, string) {
						rec := f.do(f.h.RemoveAssignment, http.MethodDelete, "/", "", "policyId", "strict", "assignmentId", "strict")
						return rec.Code, rec.Body.String()
					},
				} {
					t.Run(fmt.Sprintf("%s by %s, active %v", tc.name, way, active), func(t *testing.T) {
						f.exec(`UPDATE policies SET settings = $1::text::jsonb WHERE is_default`, tc.def)
						f.exec(`UPDATE policies SET settings = $1::text::jsonb WHERE id = 'strict'`, tc.group)
						f.exec(`INSERT INTO host_groups (id, name, updated_at) VALUES ('strict', 'strict', NOW()) ON CONFLICT DO NOTHING`)
						f.exec(`INSERT INTO policy_assignments (id, policy_id, target_type, target_id) VALUES ('strict', 'strict', 'group', 'strict') ON CONFLICT DO NOTHING`)
						f.exec(`UPDATE auto_enrollment_tokens SET default_host_group_id = 'strict', is_active = $2 WHERE id = $1`, id, active)
						kept := func() bool { return f.count(`SELECT count(*) FROM policy_assignments WHERE target_id = 'strict'`) == 1 }
						f.as(tc.role)
						code, body := change()
						if tc.refused == "" {
							if code != http.StatusOK && code != http.StatusNoContent || kept() {
								t.Errorf("%d %s", code, body)
							}
							return
						}
						if code != http.StatusForbidden || !strings.Contains(body, tc.refused) || !strings.Contains(body, `"group_name":"strict`) || strings.Contains(body, `"group_deleted":true`) != (way == "deleting the group") || !kept() {
							t.Errorf("%d %s, want %s", code, body, tc.refused)
						}
						f.as("superadmin")
						if code, body := change(); code != http.StatusOK && code != http.StatusNoContent || kept() {
							t.Errorf("with every permission: %d %s", code, body)
						}
					})
				}
				f.exec(`INSERT INTO host_groups (id, name, updated_at) VALUES ('strict', 'strict', NOW()) ON CONFLICT DO NOTHING`)
				f.exec(`INSERT INTO policy_assignments (id, policy_id, target_type, target_id) VALUES ('strict', 'strict', 'group', 'strict') ON CONFLICT DO NOTHING`)
			}
			t.Run(fmt.Sprintf("%s, active %v", tc.name, active), func(t *testing.T) {
				f.exec(`UPDATE policies SET settings = $1::text::jsonb WHERE is_default`, tc.def)
				f.exec(`UPDATE policies SET settings = $1::text::jsonb WHERE id = 'strict'`, tc.group)
				f.exec(`UPDATE auto_enrollment_tokens SET default_host_group_id = 'strict', is_active = $2 WHERE id = $1`, id, active)
				f.as(tc.role)
				rec := f.do(h.Update, http.MethodPatch, "/", `{"default_host_group_id":"`+tc.to+`"}`, "tokenId", id)
				group := f.text(`SELECT COALESCE(default_host_group_id, '') FROM auto_enrollment_tokens WHERE id = $1`, id)
				if tc.refused == "" {
					if rec.Code != http.StatusOK || group != tc.to {
						t.Errorf("%d %s", rec.Code, rec.Body.String())
					}
					return
				}
				if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), tc.refused) || group != "strict" {
					t.Errorf("%d %s, want %s; the token is in %q", rec.Code, rec.Body.String(), tc.refused, group)
				}
				f.as("superadmin")
				if rec := f.do(h.Update, http.MethodPatch, "/", `{"default_host_group_id":"`+tc.to+`"}`, "tokenId", id); rec.Code != http.StatusOK {
					t.Errorf("with every permission: %d %s", rec.Code, rec.Body.String())
				}
			})
		}
	}

	f.exec(`UPDATE policies SET settings = $1::text::jsonb WHERE is_default`, rebooting)
	f.as("settings-only")
	if rec := f.do(h.Create, http.MethodPost, "/", `{"token_name":"no group"}`); rec.Code != http.StatusCreated {
		t.Errorf("a new token without a group: %d %s", rec.Code, rec.Body.String())
	}
	if rec := f.do(h.Create, http.MethodPost, "/", `{"token_name":"plain","default_host_group_id":"plain"}`); rec.Code != http.StatusForbidden {
		t.Errorf("a new token for a group that patches by itself, as before: %d", rec.Code)
	}
}

func TestPolicyWritesAreCheckedForEmptyGroups(t *testing.T) {
	f := newPoliciesFixture(t)
	f.exec(`INSERT INTO role_permissions (id, role, can_manage_policies, can_manage_hosts, updated_at) VALUES ('r1', 'no-patching', true, true, NOW())`)
	f.exec(`INSERT INTO role_permissions (id, role, can_manage_policies, can_manage_hosts, can_manage_patching, updated_at) VALUES ('r2', 'no-reboot', true, true, true, NOW())`)
	const (
		strict    = `{"version":1,"schedule":{"trigger":"manual"},"reboot":{"reboot_policy":"never"},"approval":{"approver_must_differ":true}}`
		automatic = `{"version":1,"schedule":{"trigger":"on_available"}}`
		rebooting = `{"version":1,"schedule":{"trigger":"on_available"},"reboot":{"reboot_policy":"always"}}`
		patching  = "patching_permission_required"
		reboot    = "reboot_permission_required"
	)
	f.group("empty")
	f.group("other")
	f.exec(`INSERT INTO policies (id, name, priority, settings) VALUES ('first', 'first', 10, '{}'), ('second', 'second', 20, '{}')`)
	reorder := func() *httptest.ResponseRecorder {
		return f.do(f.h.Reorder, http.MethodPost, "/", `{"policy_ids":["second","first"]}`)
	}
	edit := func(id, settings string) func() *httptest.ResponseRecorder {
		name := id + `"`
		if id == "policy-default" {
			name = `Default","description":"Applies to every host that no other policy covers."`
		}
		return func() *httptest.ResponseRecorder {
			return f.do(f.h.Update, http.MethodPut, "/", `{"name":"`+name+`,"settings":`+settings+`}`, "policyId", id)
		}
	}
	assign := func(id, group string) func() *httptest.ResponseRecorder {
		return func() *httptest.ResponseRecorder { return f.assign(id, "group", group) }
	}
	rings := func(group string) func() *httptest.ResponseRecorder {
		return func() *httptest.ResponseRecorder {
			return f.do(f.h.PutRings, http.MethodPut, "/", `{"rings":[{"targets":[{"type":"group","id":"`+group+`"}]}]}`, "policyId", "first")
		}
	}
	remove := func() *httptest.ResponseRecorder {
		return f.do(f.h.Delete, http.MethodDelete, "/", "", "policyId", "first")
	}
	for _, tc := range []struct {
		name, def, first, second string
		assigned                 []string
		ringed                   bool
		write                    func() *httptest.ResponseRecorder
		role, refused            string
	}{
		{"delete a manual policy", automatic, `{"version":1,"schedule":{"trigger":"manual"}}`, "{}", []string{"first"}, false, remove, "no-patching", patching},
		{"delete a policy that stops reboots", rebooting, `{"version":1,"reboot":{"reboot_policy":"never"}}`, "{}", []string{"first"}, false, remove, "no-reboot", reboot},
		{"delete a four-eyes policy", "{}", strictSettings, "{}", []string{"first"}, false, remove, "no-reboot", approvalRulesPermissionCode},
		{"delete a policy that changes nothing", automatic, automatic, "{}", []string{"first"}, false, remove, "no-patching", ""},
		{"delete an unassigned policy", rebooting, strict, "{}", nil, false, remove, "no-patching", ""},
		{"edit a four-eyes policy", "{}", strictSettings, "{}", []string{"first"}, false, edit("first", `{"version":1}`), "no-reboot", approvalRulesPermissionCode},
		{"edit away a manual trigger", automatic, `{"version":1,"schedule":{"trigger":"manual"}}`, "{}", []string{"first"}, false, edit("first", `{"version":1}`), "no-patching", patching},
		{"make it stricter", "{}", automatic, "{}", []string{"first"}, false, edit("first", strict), "no-patching", ""},
		{"assign an automatic policy", "{}", automatic, "{}", nil, false, assign("first", "empty"), "no-patching", patching},
		{"assign a rebooting policy", "{}", rebooting, "{}", nil, false, assign("first", "empty"), "no-reboot", reboot},
		{"assign a policy without four-eyes", strictSettings, `{"version":1,"approval":{"approver_must_differ":false}}`, "{}", nil, false, assign("first", "empty"), "no-reboot", approvalRulesPermissionCode},
		{"assign a strict policy", rebooting, strict, "{}", nil, false, assign("first", "empty"), "no-patching", ""},
		{"reorder puts an automatic policy first", "{}", `{"version":1,"schedule":{"trigger":"manual"}}`, automatic, []string{"first", "second"}, false, reorder, "no-patching", patching},
		{"reorder where both are the same", "{}", automatic, automatic, []string{"first", "second"}, false, reorder, "no-patching", ""},
		{"Default loses four-eyes", strictSettings, "{}", "{}", nil, false, edit("policy-default", `{"version":1}`), "no-reboot", approvalRulesPermissionCode},
		{"a ring takes the group in", "{}", automatic, "{}", []string{"first"}, true, rings("empty"), "no-patching", patching},
		{"rings that leave the group out", "{}", automatic, "{}", []string{"first"}, false, rings("other"), "no-patching", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f.exec(`DELETE FROM rollout_rings`)
			f.exec(`DELETE FROM policy_assignments`)
			f.exec(`INSERT INTO policies (id, name, priority, settings) VALUES ('first', 'first', 10, '{}') ON CONFLICT DO NOTHING`)
			f.exec(`UPDATE policies SET priority = 20 WHERE id = 'second'`)
			for id, settings := range map[string]string{"policy-default": tc.def, "first": tc.first, "second": tc.second} {
				f.exec(`UPDATE policies SET settings = $2::text::jsonb WHERE id = $1`, id, settings)
			}
			for _, id := range tc.assigned {
				f.exec(`INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ($1, 'group', 'empty')`, id)
			}
			if tc.ringed {
				f.exec(`INSERT INTO rollout_rings (id, policy_id, ordinal, targets) VALUES ('ring', 'first', 1, '[{"type":"group","id":"other"}]')`)
			}
			state := func() string {
				return f.text(`SELECT (SELECT string_agg(id || priority || settings::text, ',' ORDER BY id) FROM policies) || COALESCE((SELECT string_agg(policy_id || target_id, ',' ORDER BY policy_id, target_id) FROM policy_assignments), '') || COALESCE((SELECT string_agg(targets::text, ',') FROM rollout_rings), '')`)
			}
			before := state()
			f.as(tc.role)
			rec := tc.write()
			if tc.refused == "" {
				if rec.Code >= 300 || state() == before {
					t.Errorf("%d %s", rec.Code, rec.Body.String())
				}
				return
			}
			if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), tc.refused) || state() != before {
				t.Errorf("%d %s, want %s", rec.Code, rec.Body.String(), tc.refused)
			}
			if named := strings.Contains(rec.Body.String(), `"group_name":"empty-name"`); named == strings.HasPrefix(tc.name, "Default") {
				t.Errorf("the group is named: %v: %s", named, rec.Body.String())
			}
			f.as("superadmin")
			if rec := tc.write(); rec.Code >= 300 || state() == before {
				t.Errorf("with every permission: %d %s", rec.Code, rec.Body.String())
			}
		})
	}

	f.exec(`UPDATE policies SET settings = $1::text::jsonb WHERE is_default`, rebooting)
	f.exec(`UPDATE policies SET settings = $1::text::jsonb WHERE id = 'first'`, strict)
	f.exec(`INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ('first', 'group', 'empty') ON CONFLICT DO NOTHING`)
	groups := NewHostGroupsHandler(store.NewHostGroupsStore(f.d), store.NewHostsStore(f.d)).WithPolicyGuard(NewPolicyGuard(store.NewPermissionsStore(f.d)))
	f.as("no-patching")
	if rec := f.do(groups.Delete, http.MethodDelete, "/", "", "id", "empty"); rec.Code != http.StatusOK {
		t.Errorf("deleting a group that no host or token is in: %d %s", rec.Code, rec.Body.String())
	}
}
