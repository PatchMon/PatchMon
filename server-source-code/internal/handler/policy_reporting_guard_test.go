package handler

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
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

func TestGroupChangesThatAlterHostDownAlertsAreAudited(t *testing.T) {
	f := newPoliciesFixture(t)
	f.host("h1")
	f.host("h2")
	f.group("quiet")
	f.group("plain")
	p := f.create(`{"name":"Quiet","settings":` + quietSettings + `}`)
	f.assign(p.ID, "group", "quiet")
	guard := NewPolicyGuard(store.NewPermissionsStore(f.d)).WithAudit(store.NewAuditLogsStore(f.d))
	hh := NewHostsHandler(store.NewHostsStore(f.d), store.NewHostGroupsStore(f.d), store.NewSettingsStore(f.d), nil, nil, nil, nil, f.d, nil).WithPolicyGuard(guard)
	gh := NewHostGroupsHandler(store.NewHostGroupsStore(f.d), store.NewHostsStore(f.d)).WithPolicyGuard(guard)
	const global, off = `{"host_down_alerts":null,"host_down_threshold_seconds":null}`, `{"host_down_alerts":false,"host_down_threshold_seconds":null}`
	step := func(what string, fn http.HandlerFunc, method, body, want string, params ...string) {
		t.Helper()
		f.exec(`DELETE FROM audit_logs`)
		if rec := f.do(fn, method, "/hosts/groups", body, params...); rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", what, rec.Code, rec.Body.String())
		}
		rows := f.count(`SELECT count(*) FROM audit_logs WHERE event = $1`, auditEventHostDownAlertsChanged)
		if want == "" && rows != 0 || want != "" && (rows != 1 || f.audited(auditEventHostDownAlertsChanged, "changes", want) != 1) {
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
