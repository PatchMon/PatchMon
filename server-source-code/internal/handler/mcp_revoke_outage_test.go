package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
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
