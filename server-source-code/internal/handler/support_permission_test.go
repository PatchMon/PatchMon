package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestSupportPermissionWhenOmittedOrExplicit(t *testing.T) {
	on, off := true, false
	with := func(v bool) *models.RolePermission { return &models.RolePermission{CanUseSupport: v} }
	cases := []struct {
		name      string
		requested *bool
		rc        store.RoleEditCheck
		want      bool
	}{
		{"existing role keeps on", nil, store.RoleEditCheck{Caller: with(false), Current: with(true)}, true},
		{"existing role keeps off", nil, store.RoleEditCheck{Caller: with(true), Current: with(false)}, false},
		{"existing role keeps off for a superadmin", nil, store.RoleEditCheck{Current: with(false)}, false},
		{"new role from a caller with it", nil, store.RoleEditCheck{Caller: with(true)}, true},
		{"new role from a caller without it", nil, store.RoleEditCheck{Caller: with(false)}, false},
		{"new role from a superadmin", nil, store.RoleEditCheck{}, true},
		{"explicit off", &off, store.RoleEditCheck{Current: with(true)}, false},
		{"explicit on", &on, store.RoleEditCheck{Current: with(false)}, true},
	}
	for _, c := range cases {
		if got := supportPermission(c.requested, c.rc); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestSupportPermissionIsAuditedAndInFullPermissions(t *testing.T) {
	granted, revoked := permissionChanges(&models.RolePermission{CanUseSupport: true}, &models.RolePermission{})
	if len(granted) != 0 || !slices.Equal(revoked, []string{"can_use_support"}) {
		t.Errorf("turned off: granted %v, revoked %v", granted, revoked)
	}
	granted, revoked = permissionChanges(nil, &models.RolePermission{CanUseSupport: true})
	if len(revoked) != 0 || !slices.Equal(granted, []string{"can_use_support"}) {
		t.Errorf("new role: granted %v, revoked %v", granted, revoked)
	}
	if !fullPermissions()["can_use_support"] {
		t.Error("fullPermissions leaves out can_use_support")
	}
}

func TestUpdateRoleSupportPermission(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	perms := store.NewPermissionsStore(d)
	h := NewPermissionsHandler(perms).WithAudit(store.NewAuditLogsStore(d))
	put := func(callerRole, role, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.UpdateRole(rec, roleCallerRequest(t, d, http.MethodPut, role, callerRole, body))
		return rec
	}
	support := func(role string) bool {
		t.Helper()
		p, err := perms.GetByRole(context.Background(), role)
		if err != nil {
			t.Fatal(err)
		}
		return p.CanUseSupport
	}
	for _, p := range []models.RolePermission{
		{Role: "sup_with", CanManageSettings: true, CanViewHosts: true, CanUseSupport: true},
		{Role: "sup_without", CanManageSettings: true, CanViewHosts: true},
	} {
		p.ID = uuid.NewString()
		if err := perms.UpsertRole(context.Background(), &p); err != nil {
			t.Fatal(err)
		}
	}
	steps := []struct {
		name, caller, role, body string
		code                     int
		want                     bool
	}{
		{"superadmin creates without the field", "superadmin", "sup_a", `{"can_view_hosts":true}`, http.StatusOK, true},
		{"omitted keeps on", "superadmin", "sup_a", `{"can_view_hosts":false}`, http.StatusOK, true},
		{"explicit off", "superadmin", "sup_a", `{"can_use_support":false}`, http.StatusOK, false},
		{"omitted keeps off", "superadmin", "sup_a", `{"can_view_hosts":true}`, http.StatusOK, false},
		{"a caller without it cannot grant it", "sup_without", "sup_a", `{"can_view_hosts":true,"can_use_support":true}`, http.StatusForbidden, false},
		{"explicit on", "sup_with", "sup_a", `{"can_view_hosts":true,"can_use_support":true}`, http.StatusOK, true},
		{"a caller without it cannot edit a role that has it", "sup_without", "sup_a", `{"can_view_hosts":true}`, http.StatusForbidden, true},
		{"a caller with it creates without the field", "sup_with", "sup_b", `{"can_view_hosts":true}`, http.StatusOK, true},
		{"a caller without it creates without the field", "sup_without", "sup_c", `{"can_view_hosts":true}`, http.StatusOK, false},
	}
	for _, s := range steps {
		rec := put(s.caller, s.role, s.body)
		if rec.Code != s.code {
			t.Fatalf("%s: %d %s, want %d", s.name, rec.Code, rec.Body.String(), s.code)
		}
		if got := support(s.role); got != s.want {
			t.Fatalf("%s: can_use_support = %v, want %v", s.name, got, s.want)
		}
	}
	if rec := put("sup_without", "sup_d", `{"can_use_support":true}`); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "can_use_support") {
		t.Fatalf("create with a permission the caller lacks: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := perms.GetByRole(context.Background(), "sup_d"); err == nil {
		t.Fatal("the refused role was created")
	}
	var n int
	if err := d.RawQueryRow(context.Background(), `SELECT count(*) FROM audit_logs WHERE event = 'role_permissions_updated'
		AND details::jsonb->>'role' = 'sup_a' AND details::jsonb->'revoked' ? 'can_use_support'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("audit rows revoking can_use_support = %d, want 1", n)
	}
}

func TestRoleResponsesCarryCanUseSupport(t *testing.T) {
	perms := store.NewPermissionsStore(testDatabase(t))
	for _, p := range []models.RolePermission{{Role: "resp_on", CanUseSupport: true}, {Role: "resp_off", CanViewHosts: true}} {
		if err := perms.UpsertRole(context.Background(), &p); err != nil {
			t.Fatal(err)
		}
	}
	h := NewPermissionsHandler(perms)
	get := func(handler http.HandlerFunc, role string, out any) {
		t.Helper()
		rec := httptest.NewRecorder()
		handler(rec, roleRequest(http.MethodGet, role, role, ""))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", role, rec.Code, rec.Body.String())
		}
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			t.Fatal(err)
		}
	}
	var list []map[string]any
	get(h.GetRoles, "resp_on", &list)
	listed := map[any]any{}
	for _, r := range list {
		listed[r["role"]] = r["can_use_support"]
	}
	for role, want := range map[string]bool{"resp_on": true, "resp_off": false} {
		var single, own map[string]any
		get(h.GetRole, role, &single)
		get(h.UserPermissions, role, &own)
		for name, got := range map[string]any{"role list": listed[role], "single role": single["can_use_support"], "user permissions": own["can_use_support"]} {
			if got != want {
				t.Errorf("%s, %s: can_use_support = %v, want %v", name, role, got, want)
			}
		}
	}
}
