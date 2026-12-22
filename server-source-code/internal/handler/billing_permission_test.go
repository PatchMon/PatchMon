package handler

import (
	"context"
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

func TestBillingPermissionWhenOmittedOrExplicit(t *testing.T) {
	t.Parallel()
	on, off := true, false
	with := func(v bool) *models.RolePermission { return &models.RolePermission{CanManageBilling: v} }
	cases := []struct {
		name      string
		requested *bool
		rc        store.RoleEditCheck
		want      bool
	}{
		{"existing role keeps on", nil, store.RoleEditCheck{Caller: with(true), Current: with(true)}, true},
		{"existing role keeps off", nil, store.RoleEditCheck{Caller: with(true), Current: with(false)}, false},
		{"new role starts off", nil, store.RoleEditCheck{Caller: with(true)}, false},
		{"new role from a superadmin starts off", nil, store.RoleEditCheck{}, false},
		{"explicit off", &off, store.RoleEditCheck{Current: with(true)}, false},
		{"explicit on", &on, store.RoleEditCheck{Current: with(false)}, true},
	}
	for _, c := range cases {
		if got := billingPermission(c.requested, c.rc); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
	if got := missingPermissions(with(false), with(true)); !slices.Equal(got, []string{"can_manage_billing"}) {
		t.Errorf("missing for a caller without billing = %v", got)
	}
}

func TestUpdateRoleBillingPermission(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	perms := store.NewPermissionsStore(d)
	h := NewPermissionsHandler(perms)
	for _, p := range []models.RolePermission{
		{Role: "bill_with", CanManageSettings: true, CanViewHosts: true, CanManageBilling: true},
		{Role: "bill_without", CanManageSettings: true, CanViewHosts: true},
	} {
		p.ID = uuid.NewString()
		if err := perms.UpsertRole(context.Background(), &p); err != nil {
			t.Fatal(err)
		}
	}
	steps := []struct {
		name, caller, body string
		code               int
		want               bool
	}{
		{"created without the field", "superadmin", `{"can_use_support":false}`, http.StatusOK, false},
		{"a caller without it cannot grant it", "bill_without", `{"can_manage_billing":true,"can_use_support":false}`, http.StatusForbidden, false},
		{"explicit on", "bill_with", `{"can_manage_billing":true}`, http.StatusOK, true},
		{"omitted keeps on", "bill_with", `{"can_view_hosts":true}`, http.StatusOK, true},
		{"a caller without it cannot edit a role that has it", "bill_without", `{"can_manage_billing":false}`, http.StatusForbidden, true},
		{"explicit off", "bill_with", `{"can_manage_billing":false}`, http.StatusOK, false},
		{"omitted keeps off", "superadmin", `{"can_view_hosts":true}`, http.StatusOK, false},
	}
	for _, s := range steps {
		rec := httptest.NewRecorder()
		h.UpdateRole(rec, roleCallerRequest(t, d, http.MethodPut, "bill_a", s.caller, s.body))
		if rec.Code != s.code {
			t.Fatalf("%s: %d %s, want %d", s.name, rec.Code, rec.Body.String(), s.code)
		}
		if s.name == "a caller without it cannot grant it" && !strings.Contains(rec.Body.String(), "can_manage_billing") {
			t.Fatalf("%s: the refusal does not name the permission: %s", s.name, rec.Body.String())
		}
		p, err := perms.GetByRole(context.Background(), "bill_a")
		if err != nil {
			t.Fatal(err)
		}
		if p.CanManageBilling != s.want {
			t.Fatalf("%s: can_manage_billing = %v, want %v", s.name, p.CanManageBilling, s.want)
		}
	}
}
