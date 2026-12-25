package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/google/uuid"
)

func TestFleetPermissionsStartWithAdministratorsOnly(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	roles, err := store.NewPermissionsStore(d).ListRoles(context.Background())
	if err != nil || len(roles) == 0 {
		t.Fatalf("roles %v %v", roles, err)
	}
	for _, r := range roles {
		want := r.Role == "superadmin" || r.Role == "admin"
		if r.CanViewFleet != want || r.CanManageFleet != want {
			t.Errorf("%s: view %v, manage %v, want %v", r.Role, r.CanViewFleet, r.CanManageFleet, want)
		}
		if middleware.HasPermission(&r, "can_view_fleet") != want || middleware.HasPermission(&r, "can_manage_fleet") != want {
			t.Errorf("%s: the permission check disagrees with the stored role", r.Role)
		}
	}
	if full := fullPermissions(); !full["can_view_fleet"] || !full["can_manage_fleet"] {
		t.Error("fullPermissions leaves out the fleet permissions")
	}
}

func TestUpdateRoleFleetPermissions(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	perms := store.NewPermissionsStore(d)
	h := NewPermissionsHandler(perms)
	put := func(callerRole, role, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.UpdateRole(rec, roleCallerRequest(t, d, http.MethodPut, role, callerRole, body))
		return rec
	}
	if err := perms.UpsertRole(context.Background(), &models.RolePermission{ID: uuid.NewString(), Role: "fleet_without", CanManageSettings: true, CanViewHosts: true}); err != nil {
		t.Fatal(err)
	}
	for _, s := range []struct {
		name, caller, body string
		code               int
		view, manage       bool
	}{
		{"created without the fields", "superadmin", `{"can_view_hosts":true}`, http.StatusOK, false, false},
		{"view on", "superadmin", `{"can_view_hosts":true,"can_view_fleet":true}`, http.StatusOK, true, false},
		{"both on", "superadmin", `{"can_view_hosts":true,"can_view_fleet":true,"can_manage_fleet":true}`, http.StatusOK, true, true},
		{"omitted keeps both", "superadmin", `{"can_view_hosts":true}`, http.StatusOK, true, true},
		{"a caller without them cannot edit the role", "fleet_without", `{"can_view_hosts":true}`, http.StatusForbidden, true, true},
		{"manage off", "superadmin", `{"can_view_hosts":true,"can_manage_fleet":false}`, http.StatusOK, true, false},
		{"both off", "superadmin", `{"can_view_hosts":true,"can_view_fleet":false}`, http.StatusOK, false, false},
		{"a caller without them cannot grant them", "fleet_without", `{"can_view_hosts":true,"can_manage_fleet":true}`, http.StatusForbidden, false, false},
	} {
		if rec := put(s.caller, "fleet_a", s.body); rec.Code != s.code {
			t.Fatalf("%s: %d %s, want %d", s.name, rec.Code, rec.Body, s.code)
		}
		p, err := perms.GetByRole(context.Background(), "fleet_a")
		if err != nil || p.CanViewFleet != s.view || p.CanManageFleet != s.manage {
			t.Fatalf("%s: %+v %v", s.name, p, err)
		}
	}
	if rec := put("superadmin", "fleet_a", `{"can_view_fleet":true}`); rec.Code != http.StatusOK {
		t.Fatal(rec.Body)
	}
	rec := httptest.NewRecorder()
	h.GetRoles(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	var list []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	h.UserPermissions(rec, httptest.NewRequest(http.MethodGet, "/", nil).WithContext(context.WithValue(context.Background(), middleware.UserRoleKey, "fleet_a")))
	var own map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &own); err != nil {
		t.Fatal(err)
	}
	for _, r := range list {
		if r["role"] == "fleet_a" && (r["can_view_fleet"] != true || r["can_manage_fleet"] != false) {
			t.Errorf("role list: %v", r)
		}
	}
	if own["can_view_fleet"] != true || own["can_manage_fleet"] != false {
		t.Errorf("own permissions: %v", own)
	}
}
