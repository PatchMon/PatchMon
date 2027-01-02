package handler

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
)

const (
	strictSettings = `{"version":1,"approval":{"approver_must_differ":true}}`
	laxSettings    = `{"version":1,"approval":{"approver_must_differ":false}}`
)

type approvalFixture struct {
	t   *testing.T
	d   *database.DB
	ph  *PoliciesHandler
	hh  *HostsHandler
	hgh *HostGroupsHandler
}

func newApprovalFixture(t *testing.T, defaultStrict bool) *approvalFixture {
	t.Helper()
	d := pgtest.OpenEmpty(t)
	p := &hostctx.DBResolver{Default: d}
	perms := store.NewPermissionsStore(p)
	if err := perms.UpsertRole(context.Background(), &models.RolePermission{ID: "r-pol", Role: "pol_admin", CanViewHosts: true, CanManageHosts: true,
		CanManagePolicies: true, CanManagePatching: true, CanRebootHosts: true}); err != nil {
		t.Fatal(err)
	}
	audit := store.NewAuditLogsStore(p)
	guard := NewPolicyGuard(perms).WithAudit(audit)
	f := &approvalFixture{t: t, d: d,
		ph: NewPoliciesHandler(store.NewPoliciesStore(p), policy.NewResolver(store.NewPoliciesStore(p)), audit).WithPermissions(perms),
		hh: NewHostsHandler(store.NewHostsStore(p), store.NewHostGroupsStore(p), store.NewSettingsStore(p), nil, nil, nil, store.NewPendingConfigStore(p), p, nil).
			WithPolicyGuard(guard).WithPolicies(store.NewPoliciesStore(p)),
		hgh: NewHostGroupsHandler(store.NewHostGroupsStore(p), store.NewHostsStore(p)).WithPolicyGuard(guard)}
	if defaultStrict {
		f.exec(`UPDATE policies SET settings = '` + strictSettings + `' WHERE is_default`)
	}
	return f
}

func (f *approvalFixture) exec(sql string) {
	f.t.Helper()
	if _, err := f.d.Exec(context.Background(), sql); err != nil {
		f.t.Fatalf("%s: %v", sql, err)
	}
}

func (f *approvalFixture) host(id string) {
	f.exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key) VALUES ('` + id + `', '` + id + `', 'linux', '1', NOW(), '` + id + `', '` + id + `')`)
}

func (f *approvalFixture) do(role string, fn http.HandlerFunc, method, body string, params ...string) (int, string) {
	f.t.Helper()
	rc := chi.NewRouteContext()
	for i := 0; i+1 < len(params); i += 2 {
		rc.URLParams.Add(params[i], params[i+1])
	}
	ctx := context.WithValue(context.WithValue(context.WithValue(hostctx.WithDB(context.Background(), f.d), chi.RouteCtxKey, rc),
		middleware.UserRoleKey, role), middleware.UserIDKey, "")
	rec := httptest.NewRecorder()
	fn(rec, httptest.NewRequest(method, "/", strings.NewReader(body)).WithContext(ctx))
	return rec.Code, rec.Body.String()
}

func (f *approvalFixture) refused(what string, code int, body string) {
	f.t.Helper()
	if code != http.StatusForbidden || !strings.Contains(body, `"code":"approval_rules_permission_required"`) || !strings.Contains(body, `"host_ids"`) {
		f.t.Fatalf("%s without can_manage_approval_rules: %d %s", what, code, body)
	}
}

func TestRemovingFourEyesNeedsTheApprovalRulesPermission(t *testing.T) {
	type path struct {
		name  string
		setup func(f *approvalFixture)
		write func(f *approvalFixture, role string) (int, string)
	}
	paths := []path{
		{"policy update", func(f *approvalFixture) {
			f.host("h")
			f.exec(`INSERT INTO policies (id, name, priority, settings) VALUES ('s', 's', 10, '` + strictSettings + `'); INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ('s', 'host', 'h')`)
		}, func(f *approvalFixture, role string) (int, string) {
			return f.do(role, f.ph.Update, http.MethodPut, `{"name":"s","settings":`+laxSettings+`}`, "policyId", "s")
		}},
		{"default policy update", func(f *approvalFixture) {
			f.host("h")
			f.exec(`UPDATE policies SET settings = '` + strictSettings + `' WHERE is_default`)
		}, func(f *approvalFixture, role string) (int, string) {
			return f.do(role, f.ph.Update, http.MethodPut, `{"name":"Default","description":"Applies to every host that no other policy covers.","settings":`+laxSettings+`}`, "policyId", "policy-default")
		}},
		{"host assignment of a lax policy", func(f *approvalFixture) {
			f.host("h")
			f.exec(`UPDATE policies SET settings = '` + strictSettings + `' WHERE is_default; INSERT INTO policies (id, name, priority, settings) VALUES ('lax', 'lax', 10, '` + laxSettings + `')`)
		}, func(f *approvalFixture, role string) (int, string) {
			return f.do(role, f.ph.AddAssignment, http.MethodPost, `{"target_type":"host","target_id":"h"}`, "policyId", "lax")
		}},
		{"assignment removal", func(f *approvalFixture) {
			f.host("h")
			f.exec(`INSERT INTO policies (id, name, priority, settings) VALUES ('s', 's', 10, '` + strictSettings + `'); INSERT INTO policy_assignments (id, policy_id, target_type, target_id) VALUES ('as', 's', 'host', 'h')`)
		}, func(f *approvalFixture, role string) (int, string) {
			return f.do(role, f.ph.RemoveAssignment, http.MethodDelete, "", "policyId", "s", "assignmentId", "as")
		}},
		{"reorder", func(f *approvalFixture) {
			f.host("h")
			f.exec(`INSERT INTO host_groups (id, name, updated_at) VALUES ('g1', 'g1', NOW()), ('g2', 'g2', NOW());
				INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ('m1', 'h', 'g1'), ('m2', 'h', 'g2');
				INSERT INTO policies (id, name, priority, settings) VALUES ('s', 's', 10, '` + strictSettings + `'), ('lax', 'lax', 20, '` + laxSettings + `');
				INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ('s', 'group', 'g1'), ('lax', 'group', 'g2')`)
		}, func(f *approvalFixture, role string) (int, string) {
			return f.do(role, f.ph.Reorder, http.MethodPost, `{"policy_ids":["lax","s"]}`)
		}},
		{"policy delete", func(f *approvalFixture) {
			f.host("h")
			f.exec(`INSERT INTO policies (id, name, priority, settings) VALUES ('s', 's', 10, '` + strictSettings + `'); INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ('s', 'host', 'h')`)
		}, func(f *approvalFixture, role string) (int, string) {
			return f.do(role, f.ph.Delete, http.MethodDelete, "", "policyId", "s")
		}},
		{"removing a tightening override", func(f *approvalFixture) {
			f.host("h")
			f.exec(`INSERT INTO host_policy_overrides (host_id, settings) VALUES ('h', '` + strictSettings + `')`)
		}, func(f *approvalFixture, role string) (int, string) {
			return f.do(role, f.ph.DeleteOverride, http.MethodDelete, "", "hostId", "h")
		}},
		{"moving the host out of a strict group", func(f *approvalFixture) {
			f.host("h")
			f.exec(`INSERT INTO host_groups (id, name, updated_at) VALUES ('g', 'g', NOW()); INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ('m', 'h', 'g');
				INSERT INTO policies (id, name, priority, settings) VALUES ('s', 's', 10, '` + strictSettings + `'); INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ('s', 'group', 'g')`)
		}, func(f *approvalFixture, role string) (int, string) {
			return f.do(role, f.hh.UpdateGroups, http.MethodPut, `{"groupIds":[]}`, "hostId", "h")
		}},
		{"creating a host in a lax group", func(f *approvalFixture) {
			f.exec(`UPDATE policies SET settings = '` + strictSettings + `' WHERE is_default; INSERT INTO host_groups (id, name, updated_at) VALUES ('g', 'g', NOW());
				INSERT INTO policies (id, name, priority, settings) VALUES ('lax', 'lax', 10, '` + laxSettings + `'); INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ('lax', 'group', 'g')`)
		}, func(f *approvalFixture, role string) (int, string) {
			return f.do(role, f.hh.Create, http.MethodPost, `{"friendly_name":"new","hostGroupIds":["g"]}`)
		}},
	}
	for _, p := range paths {
		t.Run(p.name, func(t *testing.T) {
			f := newApprovalFixture(t, false)
			p.setup(f)
			code, body := p.write(f, "pol_admin")
			f.refused(p.name, code, body)
			var n int
			if err := f.d.RawQueryRow(context.Background(), `SELECT count(*) FROM audit_logs WHERE event = 'approval_rules_change_refused' AND NOT success`).Scan(&n); err != nil || n != 1 {
				t.Errorf("the refusal is audited: %d %v", n, err)
			}
			if code, body := p.write(f, "superadmin"); code >= 300 {
				t.Errorf("superadmin holds can_manage_approval_rules: %d %s", code, body)
			}
			a := newApprovalFixture(t, false)
			p.setup(a)
			if code, body := p.write(a, "admin"); code >= 300 {
				t.Errorf("admin holds can_manage_approval_rules: %d %s", code, body)
			}
		})
	}
}

func TestTurningFourEyesOnNeedsNoNewPermission(t *testing.T) {
	f := newApprovalFixture(t, false)
	f.host("h")
	f.exec(`INSERT INTO policies (id, name, priority, settings) VALUES ('p', 'p', 10, '` + laxSettings + `'); INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ('p', 'host', 'h')`)
	if code, body := f.do("pol_admin", f.ph.Update, http.MethodPut, `{"name":"p","settings":`+strictSettings+`}`, "policyId", "p"); code != http.StatusOK {
		t.Fatalf("tightening: %d %s", code, body)
	}
	if code, body := f.do("pol_admin", f.ph.Update, http.MethodPut, `{"name":"renamed","settings":`+strictSettings+`}`, "policyId", "p"); code != http.StatusOK {
		t.Fatalf("an edit that leaves four-eyes on: %d %s", code, body)
	}
}

func TestEnrolmentIntoAGroupThatDropsFourEyesIsRefused(t *testing.T) {
	f := newApprovalFixture(t, true)
	f.exec(`INSERT INTO host_groups (id, name, updated_at) VALUES ('lax-g', 'lax-g', NOW()), ('plain', 'plain', NOW());
		INSERT INTO policies (id, name, priority, settings) VALUES ('lax', 'lax', 10, '` + laxSettings + `'); INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ('lax', 'group', 'lax-g')`)
	ctx := hostctx.WithDB(context.Background(), f.d)
	guard := NewPolicyGuard(store.NewPermissionsStore(f.d))
	req := httptest.NewRequest(http.MethodPost, "/", nil).WithContext(context.WithValue(ctx, middleware.UserRoleKey, "pol_admin"))
	if err := guard.ForToken(req).Moves(ctx, f.d.Queries, "", "lax-g"); err == nil || !strings.Contains(err.Error(), "can_manage_approval_rules") {
		t.Fatalf("a token pointing at lax-g needs the permission: %v", err)
	}
	req = httptest.NewRequest(http.MethodPost, "/", nil).WithContext(context.WithValue(ctx, middleware.UserRoleKey, "superadmin"))
	if err := guard.ForToken(req).Moves(ctx, f.d.Queries, "", "lax-g"); err != nil {
		t.Fatalf("superadmin: %v", err)
	}
}

func TestOnlySuperadminAndAdminHoldTheApprovalRulesPermission(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	rows, err := d.Raw(context.Background(), `SELECT role, can_manage_approval_rules FROM role_permissions`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var role string
		var has bool
		if err := rows.Scan(&role, &has); err != nil {
			t.Fatal(err)
		}
		if has != (role == "superadmin" || role == "admin") {
			t.Errorf("%s: can_manage_approval_rules = %v", role, has)
		}
	}
}

func TestTokenEnrolmentIntoALaxGroupIsRefused(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	hosts := store.NewHostsStore(d)
	h := NewAutoEnrollmentHandler(store.NewAutoEnrollmentStore(d), store.NewHostGroupsStore(d), hosts, store.NewSettingsStore(d), &fakePresence{seen: map[string]bool{}}, slog.Default(), &config.Config{}).
		WithPolicyGuard(NewPolicyGuard(store.NewPermissionsStore(d)).WithAudit(store.NewAuditLogsStore(d)))
	f := &enrolFixture{t: t, d: d, hosts: hosts, h: h}
	tokID, key, secret := f.token(100, 0)
	for _, q := range []string{
		`UPDATE policies SET settings = '` + strictSettings + `' WHERE is_default`,
		`INSERT INTO host_groups (id, name, updated_at) VALUES ('lax-g', 'lax-g', NOW())`,
		`INSERT INTO policies (id, name, priority, settings) VALUES ('lax', 'lax', 10, '` + laxSettings + `')`,
		`INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ('lax', 'group', 'lax-g')`,
		`UPDATE auto_enrollment_tokens SET default_host_group_id = 'lax-g' WHERE id = '` + tokID + `'`,
	} {
		if _, err := d.Exec(context.Background(), q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	code, out := f.enrol(key, secret, map[string]interface{}{"friendly_name": "lax-host", "machine_id": "m-lax-host"})
	if code != http.StatusForbidden || out["code"] != approvalRulesPermissionCode {
		t.Fatalf("enrolment into a group that drops four-eyes: %d %v", code, out)
	}
	var left, audited int
	if err := d.RawQueryRow(context.Background(), `SELECT (SELECT count(*) FROM hosts WHERE friendly_name = 'lax-host'), (SELECT count(*) FROM audit_logs WHERE event = 'approval_rules_change_refused')`).Scan(&left, &audited); err != nil || left != 0 || audited != 1 {
		t.Fatalf("a refused enrolment leaves no host behind and is audited: hosts %d, audits %d, %v", left, audited, err)
	}
	if _, err := d.Exec(context.Background(), `UPDATE policies SET settings = '`+strictSettings+`' WHERE id = 'lax'`); err != nil {
		t.Fatal(err)
	}
	if code, out := f.enrol(key, secret, map[string]interface{}{"friendly_name": "lax-host", "machine_id": "m-lax-host"}); code != http.StatusCreated {
		t.Fatalf("once the group keeps four-eyes: %d %v", code, out)
	}
}

func TestAnEmptyGroupLoosenedBeforeEnrolmentStillRefusesIt(t *testing.T) {
	f := newApprovalFixture(t, true)
	f.exec(`INSERT INTO host_groups (id, name, updated_at) VALUES ('g', 'g', NOW());
		INSERT INTO policies (id, name, priority, settings) VALUES ('s', 's', 10, '` + strictSettings + `'); INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ('s', 'group', 'g')`)
	if code, body := f.do("pol_admin", f.ph.Update, http.MethodPut, `{"name":"s","settings":`+laxSettings+`}`, "policyId", "s"); code != http.StatusForbidden || !strings.Contains(body, approvalRulesPermissionCode) {
		t.Fatalf("hosts that join the empty group later would lose four-eyes: %d %s", code, body)
	}
	if code, body := f.do("superadmin", f.ph.Update, http.MethodPut, `{"name":"s","settings":`+laxSettings+`}`, "policyId", "s"); code != http.StatusOK {
		t.Fatalf("with the permission: %d %s", code, body)
	}
	hosts := store.NewHostsStore(f.d)
	h := NewAutoEnrollmentHandler(store.NewAutoEnrollmentStore(f.d), store.NewHostGroupsStore(f.d), hosts, store.NewSettingsStore(f.d), &fakePresence{seen: map[string]bool{}}, slog.Default(), &config.Config{})
	e := &enrolFixture{t: t, d: f.d, hosts: hosts, h: h}
	tokID, key, secret := e.token(100, 0)
	f.exec(`UPDATE auto_enrollment_tokens SET default_host_group_id = 'g' WHERE id = '` + tokID + `'`)
	if code, out := e.enrol(key, secret, map[string]interface{}{"friendly_name": "late", "machine_id": "m-late"}); code != http.StatusForbidden {
		t.Fatalf("the check runs with the write, so enrolling into the now-lax group is refused: %d %v", code, out)
	}
}

func TestTheRefusalListsHostsOnlyToThoseWhoMaySeeThem(t *testing.T) {
	f := newApprovalFixture(t, false)
	if err := store.NewPermissionsStore(f.d).UpsertRole(context.Background(), &models.RolePermission{ID: "r-blind", Role: "policies_only", CanManagePolicies: true, CanManagePatching: true, CanRebootHosts: true}); err != nil {
		t.Fatal(err)
	}
	f.host("h")
	f.exec(`INSERT INTO policies (id, name, priority, settings) VALUES ('s', 's', 10, '` + strictSettings + `'); INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ('s', 'host', 'h')`)
	code, body := f.do("policies_only", f.ph.Update, http.MethodPut, `{"name":"s","settings":`+laxSettings+`}`, "policyId", "s")
	if code != http.StatusForbidden || !strings.Contains(body, approvalRulesPermissionCode) || strings.Contains(body, "host_ids") {
		t.Fatalf("a role without can_view_hosts gets no host list: %d %s", code, body)
	}
	var details string
	if err := f.d.RawQueryRow(context.Background(), `SELECT details FROM audit_logs WHERE event = 'approval_rules_change_refused'`).Scan(&details); err != nil || !strings.Contains(details, `"h"`) {
		t.Fatalf("the audit row keeps the hosts: %s %v", details, err)
	}
}

func TestAdminWithoutARoleRowGetsTheApprovalRulesPermission(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	if _, err := d.Exec(context.Background(), `DELETE FROM role_permissions WHERE role IN ('admin', 'superadmin')`); err != nil {
		t.Fatal(err)
	}
	h := NewPermissionsHandler(store.NewPermissionsStore(&hostctx.DBResolver{Default: d}))
	for _, role := range []string{"admin", "superadmin"} {
		rec := httptest.NewRecorder()
		ctx := context.WithValue(hostctx.WithDB(context.Background(), d), middleware.UserRoleKey, role)
		h.UserPermissions(rec, httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"can_manage_approval_rules":true`) {
			t.Errorf("%s: %d %s", role, rec.Code, rec.Body.String())
		}
	}
}
