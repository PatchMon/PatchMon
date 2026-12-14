package handler

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestMCPTargetGuardLookupFailureIsUnavailable(t *testing.T) {
	guard := func(users, perms error) int {
		g := MCPTargetGuard(store.NewUsersStore(pgtest.Failing(users)), store.NewPermissionsStore(pgtest.Failing(perms)))
		req := httptest.NewRequest(http.MethodDelete, "/", nil)
		return g(req.WithContext(context.WithValue(req.Context(), middleware.UserRoleKey, "admin")), "target")
	}
	if got := guard(errDBDown, errDBDown); got != http.StatusServiceUnavailable {
		t.Fatalf("target lookup outage: status = %d, want 503", got)
	}
	if got := guard(pgx.ErrNoRows, errDBDown); got != http.StatusNotFound {
		t.Fatalf("unknown target: status = %d, want 404", got)
	}
}

func TestMCPTargetGuardPermissionLookupFailureIsUnavailable(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	x := newTfaResetHarness(t, d, d)
	var perms map[string]bool
	if err := json.Unmarshal([]byte(allPermsJSON), &perms); err != nil {
		t.Fatal(err)
	}
	cols := slices.Sorted(maps.Keys(perms))
	if _, err := d.Exec(ctx, `INSERT INTO role_permissions (id, role, created_at, updated_at, `+strings.Join(cols, ", ")+`)
		VALUES (gen_random_uuid()::text, 'outage_full', now(), now()`+strings.Repeat(", true", len(cols))+`) ON CONFLICT (role) DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	super := x.mkUser(ctx, "superadmin", false)
	guard := func(perms *store.PermissionsStore) int {
		req := httptest.NewRequest(http.MethodDelete, "/", nil)
		return MCPTargetGuard(x.users, perms)(req.WithContext(context.WithValue(req.Context(), middleware.UserRoleKey, "outage_full")), super.ID)
	}
	for n := range int64(3) {
		if got := guard(store.NewPermissionsStore(pgtest.FailingAfter(d, n, errDBDown))); got != http.StatusServiceUnavailable {
			t.Fatalf("permission lookup %d failing: status = %d, want 503", n+1, got)
		}
	}
	if got := guard(x.perms); got != 0 {
		t.Fatalf("with the database back: status = %d, want the request allowed", got)
	}
}
