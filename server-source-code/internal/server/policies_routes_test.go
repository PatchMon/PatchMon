package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	goredis "github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestPoliciesRoutesNeedTheirPermissions(t *testing.T) {
	t.Setenv("ENV_FILE", "/nonexistent")
	t.Setenv("DATABASE_URL", pgtest.URL(t))
	t.Setenv("JWT_SECRET", "router-test-secret-0123456789abcdef")
	t.Setenv("AI_ENCRYPTION_KEY", "router-test-encryption-key-0123456")
	t.Setenv("APP_ENV", "development")
	t.Setenv("CORS_ORIGIN", "http://example.com")
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	d := pgtest.Open(t)
	mr := miniredis.RunT(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	const password = "Policy-Route-Pass-9!"
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	hashStr := string(hash)
	perms := store.NewPermissionsStore(d)
	users := store.NewUsersStore(d)
	newUser := func(role string) string {
		u := &models.User{ID: uuid.NewString(), Username: "pol" + uuid.NewString()[:8], Email: "pol-" + uuid.NewString()[:8] + "@example.com",
			Role: role, IsActive: true, PasswordHash: &hashStr}
		if err := users.Create(ctx, u); err != nil {
			t.Fatal(err)
		}
		return u.Username
	}
	viewerRole := "pol_viewer_" + uuid.NewString()[:6]
	if err := perms.UpsertRole(ctx, &models.RolePermission{ID: uuid.NewString(), Role: viewerRole, CanViewDashboard: true, CanViewHosts: true, CanManagePatching: true}); err != nil {
		t.Fatal(err)
	}
	managerRole := "pol_manager_" + uuid.NewString()[:6]
	if err := perms.UpsertRole(ctx, &models.RolePermission{ID: uuid.NewString(), Role: managerRole, CanViewHosts: true, CanManagePolicies: true}); err != nil {
		t.Fatal(err)
	}
	blindRole := "pol_blind_" + uuid.NewString()[:6]
	if err := perms.UpsertRole(ctx, &models.RolePermission{ID: uuid.NewString(), Role: blindRole, CanManagePolicies: true}); err != nil {
		t.Fatal(err)
	}

	h := NewRouter(ctx, cfg, d, rdb, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	token := func(username string) string {
		body := `{"username":"` + username + `","password":"` + password + `"}`
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var resp struct {
			Token string `json:"token"`
		}
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &resp) != nil || resp.Token == "" {
			t.Fatalf("login %s: %d %s", username, rec.Code, rec.Body.String())
		}
		return resp.Token
	}
	call := func(tok, method, path, body string) int {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}

	viewer, manager, blind := token(newUser(viewerRole)), token(newUser(managerRole)), token(newUser(blindRole))
	create := `{"name":"Route test","settings":{"version":1}}`
	for _, c := range []struct {
		tok, method, path, body string
		want                    int
	}{
		{viewer, http.MethodGet, "/api/v1/policies", "", http.StatusOK},
		{viewer, http.MethodGet, "/api/v1/server/status", "", http.StatusForbidden},
		{viewer, http.MethodGet, "/api/v1/policies/upgrade-notes", "", http.StatusOK},
		{viewer, http.MethodGet, "/api/v1/policies/upgrade-notes/groups?kind=start_changed", "", http.StatusOK},
		{viewer, http.MethodGet, "/api/v1/policies/upgrade-notes/hosts?kind=start_changed&group=x", "", http.StatusOK},
		{viewer, http.MethodGet, "/api/v1/policies/upgrade-notes.csv?kind=start_changed", "", http.StatusOK},
		{blind, http.MethodGet, "/api/v1/policies/upgrade-notes/groups?kind=start_changed", "", http.StatusForbidden},
		{blind, http.MethodGet, "/api/v1/policies/upgrade-notes/hosts?kind=start_changed&group=x", "", http.StatusForbidden},
		{blind, http.MethodGet, "/api/v1/policies/upgrade-notes.csv?kind=start_changed", "", http.StatusForbidden},
		{viewer, http.MethodPost, "/api/v1/policies", create, http.StatusForbidden},
		{viewer, http.MethodPost, "/api/v1/policies/reorder", `{"policy_ids":[]}`, http.StatusForbidden},
		{viewer, http.MethodPut, "/api/v1/policies/policy-default", create, http.StatusForbidden},
		{viewer, http.MethodDelete, "/api/v1/policies/policy-default", "", http.StatusForbidden},
		{viewer, http.MethodPost, "/api/v1/policies/policy-default/assignments", `{}`, http.StatusForbidden},
		{viewer, http.MethodPut, "/api/v1/hosts/x/policy-override", `{"settings":{}}`, http.StatusForbidden},
		{viewer, http.MethodDelete, "/api/v1/hosts/x/policy-override", "", http.StatusForbidden},
		{viewer, http.MethodPost, "/api/v1/policies/upgrade-notes/acknowledge", `{"ids":["x"]}`, http.StatusForbidden},
		{viewer, http.MethodGet, "/api/v1/hosts/no-such-host/effective-policy", "", http.StatusNotFound},
		{blind, http.MethodGet, "/api/v1/policies", "", http.StatusForbidden},
		{blind, http.MethodGet, "/api/v1/hosts/x/effective-policy", "", http.StatusForbidden},
		{viewer, http.MethodGet, "/api/v1/policies/policy-default/rings", "", http.StatusOK},
		{viewer, http.MethodPut, "/api/v1/policies/policy-default/rings", `{"rings":[]}`, http.StatusForbidden},
		{viewer, http.MethodGet, "/api/v1/policies/policy-default/rollouts", "", http.StatusOK},
		{viewer, http.MethodGet, "/api/v1/rollouts/missing", "", http.StatusNotFound},
		{viewer, http.MethodPost, "/api/v1/rollouts/missing/resume", `{"from_ring":1}`, http.StatusForbidden},
		{viewer, http.MethodPost, "/api/v1/rollouts/missing/skip-host", `{"from_ring":1,"host_id":"x"}`, http.StatusForbidden},
		{viewer, http.MethodPost, "/api/v1/rollouts/missing/override", `{"from_ring":1}`, http.StatusForbidden},
		{viewer, http.MethodPost, "/api/v1/rollouts/missing/cancel", `{"from_ring":1}`, http.StatusForbidden},
		{manager, http.MethodPost, "/api/v1/rollouts/missing/override", `{"from_ring":1}`, http.StatusForbidden},
		{manager, http.MethodPost, "/api/v1/rollouts/missing/resume", `{"from_ring":1}`, http.StatusForbidden},
		{manager, http.MethodPost, "/api/v1/rollouts/missing/skip-host", `{"from_ring":1,"host_id":"x"}`, http.StatusForbidden},
		{manager, http.MethodPost, "/api/v1/rollouts/missing/cancel", `{"from_ring":1}`, http.StatusForbidden},
		{viewer, http.MethodPost, "/api/v1/hosts/apply-pending", `{"host_ids":["x"]}`, http.StatusForbidden},
		{viewer, http.MethodGet, "/api/v1/coordination-rules", "", http.StatusOK},
		{viewer, http.MethodPost, "/api/v1/coordination-rules", `{}`, http.StatusForbidden},
		{manager, http.MethodPost, "/api/v1/coordination-rules", `{}`, http.StatusForbidden},
		{manager, http.MethodDelete, "/api/v1/coordination-rules/x", "", http.StatusForbidden},
		{viewer, http.MethodGet, "/api/v1/coordination-rules/missing", "", http.StatusNotFound},
		{manager, http.MethodPost, "/api/v1/hosts/apply-pending", `{"host_ids":["x"]}`, http.StatusForbidden},
		{viewer, http.MethodPost, "/api/v1/policies/policy-default/apply-pending", "", http.StatusForbidden},
		{manager, http.MethodPost, "/api/v1/policies/policy-default/apply-pending", "", http.StatusForbidden},
		{manager, http.MethodPost, "/api/v1/policies", create, http.StatusCreated},
		{manager, http.MethodDelete, "/api/v1/policies/policy-default", "", http.StatusConflict},
	} {
		if got := call(c.tok, c.method, c.path, c.body); got != c.want {
			t.Errorf("%s %s: got %d, want %d", c.method, c.path, got, c.want)
		}
	}
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/policies"},
		{http.MethodPost, "/api/v1/policies"},
		{http.MethodGet, "/api/v1/hosts/x/effective-policy"},
		{http.MethodPut, "/api/v1/hosts/x/policy-override"},
		{http.MethodPut, "/api/v1/policies/x/rings"},
		{http.MethodPost, "/api/v1/rollouts/x/override"},
	} {
		req := httptest.NewRequest(c.method, c.path, strings.NewReader(create))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s without a session: got %d, want 401", c.method, c.path, rec.Code)
		}
	}
}
