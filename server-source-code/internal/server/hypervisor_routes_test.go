package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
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

func TestHypervisorRoutesNeedTheirPermissions(t *testing.T) {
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

	const password = "Hv-Route-Pass-9!"
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	hashStr := string(hash)
	perms := store.NewPermissionsStore(d)
	users := store.NewUsersStore(d)
	newUser := func(role string) string {
		u := &models.User{ID: uuid.NewString(), Username: "hv" + uuid.NewString()[:8], Email: "hv-" + uuid.NewString()[:8] + "@example.com",
			Role: role, IsActive: true, PasswordHash: &hashStr}
		if err := users.Create(ctx, u); err != nil {
			t.Fatal(err)
		}
		return u.Username
	}
	role := func(viewHosts, manageHosts bool) string {
		name := "hv_" + uuid.NewString()[:8]
		if err := perms.UpsertRole(ctx, &models.RolePermission{ID: uuid.NewString(), Role: name, CanViewHosts: viewHosts, CanManageHosts: manageHosts}); err != nil {
			t.Fatal(err)
		}
		return name
	}
	hostID, apiKey := uuid.NewString(), uuid.NewString()
	if _, err := d.Exec(ctx, `INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key) VALUES ($1, $1, 'linux', '1', NOW(), $1, $2)`, hostID, apiKey); err != nil {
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

	host := "/api/v1/hosts/" + hostID
	viewer, manager := token(newUser(role(true, false))), token(newUser(role(false, true)))
	for _, c := range []struct {
		method, path, body string
		viewer, manager    int
	}{
		{http.MethodGet, host + "/hypervisor-link", "", http.StatusOK, http.StatusForbidden},
		{http.MethodGet, host + "/guests", "", http.StatusOK, http.StatusForbidden},
		{http.MethodPut, host + "/hypervisor-link", `{"guest_id":"none"}`, http.StatusForbidden, http.StatusNotFound},
		{http.MethodDelete, host + "/hypervisor-link", "", http.StatusForbidden, http.StatusOK},
		{http.MethodPost, host + "/hypervisor-link/detect", "", http.StatusForbidden, http.StatusOK},
		{http.MethodGet, "/api/v1/hypervisor-guests", "", http.StatusForbidden, http.StatusOK},
		{http.MethodPost, host + "/hypervisor-link/verify", "", http.StatusForbidden, http.StatusConflict},
		{http.MethodPost, host + "/hypervisor-link/confirm", `{}`, http.StatusForbidden, http.StatusBadRequest},
		{http.MethodPost, host + "/guests/verify-all", "", http.StatusForbidden, http.StatusAccepted},
		{http.MethodGet, host + "/guest-snapshots", "", http.StatusOK, http.StatusForbidden},
		{http.MethodPost, "/api/v1/policies/readiness", `{"host_ids":[]}`, http.StatusOK, http.StatusForbidden},
		{http.MethodDelete, "/api/v1/guest-snapshots/" + hostID, "", http.StatusForbidden, http.StatusForbidden},
		{http.MethodPost, "/api/v1/guest-snapshots/" + hostID + "/confirm-thawed", "", http.StatusForbidden, http.StatusForbidden},
	} {
		if got := call(viewer, c.method, c.path, c.body); got != c.viewer {
			t.Errorf("%s %s as a viewer: %d, want %d", c.method, c.path, got, c.viewer)
		}
		if got := call(manager, c.method, c.path, c.body); got != c.manager {
			t.Errorf("%s %s as a manager: %d, want %d", c.method, c.path, got, c.manager)
		}
	}

	inventory, err := os.ReadFile("../hypervisor/testdata/inventory.json")
	if err != nil {
		t.Fatal(err)
	}
	post := func(key string) int {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/hosts/guests", bytes.NewReader(inventory))
		req.Header.Set("X-API-ID", hostID)
		req.Header.Set("X-API-KEY", key)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	if got := post(apiKey); got != http.StatusOK {
		t.Errorf("guest list: %d", got)
	}
	for key, want := range map[string]int{apiKey: http.StatusConflict, "wrong": http.StatusUnauthorized} {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/hosts/guest-jobs/"+hostID+"/result", strings.NewReader(`{"status":"started"}`))
		req.Header.Set("X-API-ID", hostID)
		req.Header.Set("X-API-KEY", key)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("job result: %d, want %d", rec.Code, want)
		}
	}
	if got := post("wrong"); got != http.StatusUnauthorized {
		t.Errorf("guest list with a wrong key: %d", got)
	}
}
