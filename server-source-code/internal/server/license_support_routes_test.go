package server

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestLicenceSupportRouteNeedsUseSupport(t *testing.T) {
	m := newMCPRouter(t, false)
	ctx := context.Background()
	perms := store.NewPermissionsStore(m.d)
	for _, p := range []models.RolePermission{
		{Role: "sup_licence_manager", CanManageLicense: true, CanManageBilling: true, CanManageSettings: true},
		{Role: "sup_only", CanUseSupport: true},
	} {
		p.ID = uuid.NewString()
		if err := perms.UpsertRole(ctx, &p); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.NewLicenseStore(m.d).State(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := m.d.Exec(ctx, `UPDATE license_state SET support_tier = 'priority'`); err != nil {
		t.Fatal(err)
	}
	_, manager := m.user("sup_licence_manager")
	_, support := m.user("sup_only")

	const path = "/api/v1/license/support"
	if rec := m.do(http.MethodGet, path, "", "", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("without a session: %d %s", rec.Code, rec.Body.String())
	}
	if rec := m.do(http.MethodGet, path, manager, "", nil); rec.Code != http.StatusForbidden {
		t.Errorf("can_manage_license without can_use_support: %d %s", rec.Code, rec.Body.String())
	}
	rec := m.do(http.MethodGet, path, support, "", nil)
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"support_tier":null}` {
		t.Errorf("can_use_support without a usable licence: %d %s", rec.Code, rec.Body.String())
	}
	if rec := m.do(http.MethodGet, "/api/v1/license/status", support, "", nil); rec.Code != http.StatusForbidden {
		t.Errorf("can_use_support must not open the licence status: %d", rec.Code)
	}
	if rec := m.do(http.MethodGet, "/api/v1/license/entitlements", support, "", nil); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "support_tier") {
		t.Errorf("entitlements: %d %s", rec.Code, rec.Body.String())
	}
}
