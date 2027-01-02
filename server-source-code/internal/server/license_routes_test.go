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

func TestLicenceTrialCancelAndClaimRoutesNeedManageLicence(t *testing.T) {
	t.Setenv("ENV_FILE", "/nonexistent")
	t.Setenv("DATABASE_URL", pgtest.URL(t))
	t.Setenv("JWT_SECRET", "router-test-secret-0123456789abcdef")
	t.Setenv("AI_ENCRYPTION_KEY", "router-test-encryption-key-0123456")
	t.Setenv("APP_ENV", "development")
	t.Setenv("CORS_ORIGIN", "http://example.com")
	t.Setenv("PATCHMON_LICENSE_SERVER_URL", "http://127.0.0.1:9")
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	d := pgtest.Open(t)
	mr := miniredis.RunT(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	const password = "Licence-Route-Pass-9!"
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	hashStr := string(hash)
	perms := store.NewPermissionsStore(d)
	users := store.NewUsersStore(d)
	newUser := func(role string) string {
		u := &models.User{ID: uuid.NewString(), Username: "lic" + uuid.NewString()[:8], Email: "lic-" + uuid.NewString()[:8] + "@example.com",
			Role: role, IsActive: true, PasswordHash: &hashStr}
		if err := users.Create(ctx, u); err != nil {
			t.Fatal(err)
		}
		return u.Username
	}
	plainRole := "lic_plain_" + uuid.NewString()[:6]
	if err := perms.UpsertRole(ctx, &models.RolePermission{ID: uuid.NewString(), Role: plainRole, CanViewDashboard: true, CanManageSettings: true}); err != nil {
		t.Fatal(err)
	}
	managerRole := "lic_manager_" + uuid.NewString()[:6]
	if err := perms.UpsertRole(ctx, &models.RolePermission{ID: uuid.NewString(), Role: managerRole, CanManageLicense: true}); err != nil {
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
	send := func(method, tok, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	call := func(tok, path, body string) int { return send(http.MethodPost, tok, path, body).Code }

	plain, manager := token(newUser(plainRole)), token(newUser(managerRole))
	routes := []struct{ path, body string }{
		{"/api/v1/license/trial/cancel", ""},
		{"/api/v1/license/claim", `{"code":"not-a-claim"}`},
		{"/api/v1/license/claim/inspect", `{"code":"not-a-claim"}`},
	}
	for _, r := range routes {
		if got := call("", r.path, r.body); got != http.StatusUnauthorized {
			t.Errorf("%s without a session: got %d, want 401", r.path, got)
		}
		if got := call(plain, r.path, r.body); got != http.StatusForbidden {
			t.Errorf("%s without can_manage_license: got %d, want 403", r.path, got)
		}
		if got := call(manager, r.path, r.body); got == http.StatusForbidden || got == http.StatusUnauthorized {
			t.Errorf("%s with can_manage_license: got %d", r.path, got)
		}
	}
	const reach = "/api/v1/license/reach"
	for tok, want := range map[string]int{"": http.StatusUnauthorized, plain: http.StatusForbidden, manager: http.StatusOK} {
		if got := send(http.MethodGet, tok, reach, "").Code; got != want {
			t.Errorf("%s: got %d, want %d", reach, got, want)
		}
	}
	if got := strings.TrimSpace(send(http.MethodGet, manager, reach+"?server_url=https://example.test", "").Body.String()); got != `{"state":"bad_address"}` {
		t.Errorf("%s answered %s", reach, got)
	}
}
