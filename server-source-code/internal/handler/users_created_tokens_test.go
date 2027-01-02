package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestCreatedTokensListsOnlyTheUsersLiveTokens(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	ctx := context.Background()
	users := store.NewUsersStore(d)
	owner := &models.User{Username: "owner", Email: "owner@ex.test", Role: "admin", IsActive: true}
	other := &models.User{Username: "other", Email: "other@ex.test", Role: "admin", IsActive: true}
	for _, u := range []*models.User{owner, other} {
		if err := users.Create(ctx, u); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.Exec(ctx, `INSERT INTO auto_enrollment_tokens (id, token_name, token_key, token_secret, created_by_user_id, is_active, allowed_ip_ranges, expires_at, metadata, updated_at, created_at) VALUES
		('t1', 'homepage', 'k1', 's', $1, true, '{}', NULL, '{"integration_type":"gethomepage"}', NOW(), NOW() - interval '2 minutes'),
		('t2', 'api', 'k2', 's', $1, true, '{}', NOW() + interval '1 day', '{"integration_type":"api"}', NOW(), NOW() - interval '1 minute'),
		('t3', 'disabled', 'k3', 's', $1, false, '{}', NULL, NULL, NOW(), NOW()),
		('t4', 'expired', 'k4', 's', $1, true, '{}', NOW() - interval '1 day', NULL, NOW(), NOW()),
		('t5', 'someone else', 'k5', 's', $2, true, '{}', NULL, NULL, NOW(), NOW())`, owner.ID, other.ID); err != nil {
		t.Fatal(err)
	}
	perms := store.NewPermissionsStore(d)
	if err := perms.UpsertRole(ctx, &models.RolePermission{ID: "r-um", Role: "user_manager", CanViewUsers: true, CanManageUsers: true}); err != nil {
		t.Fatal(err)
	}
	h := &UsersHandler{users: users, permissions: perms}
	getAs := func(role, id string) *httptest.ResponseRecorder {
		rc := chi.NewRouteContext()
		rc.URLParams.Add("userId", id)
		rec := httptest.NewRecorder()
		c := context.WithValue(context.WithValue(ctx, chi.RouteCtxKey, rc), middleware.UserRoleKey, role)
		h.CreatedTokens(rec, httptest.NewRequest(http.MethodGet, "/", nil).WithContext(c))
		return rec
	}
	get := func(id string) *httptest.ResponseRecorder { return getAs("superadmin", id) }
	rec := get(owner.ID)
	var body struct {
		Tokens []store.CreatedToken `json:"tokens"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); rec.Code != http.StatusOK || err != nil {
		t.Fatalf("%d %s %v", rec.Code, rec.Body.String(), err)
	}
	if len(body.Tokens) != 2 || body.Tokens[0].ID != "t1" || body.Tokens[0].IntegrationType != "gethomepage" || body.Tokens[0].ExpiresAt != nil ||
		body.Tokens[1].ID != "t2" || body.Tokens[1].IntegrationType != "api" || body.Tokens[1].ExpiresAt == nil {
		t.Fatalf("tokens = %+v", body.Tokens)
	}
	if rec := get("missing"); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown user: %d %s", rec.Code, rec.Body.String())
	}
	if rec := getAs("user_manager", owner.ID); rec.Code != http.StatusForbidden {
		t.Fatalf("a role that does not cover admin: %d %s", rec.Code, rec.Body.String())
	}
}
