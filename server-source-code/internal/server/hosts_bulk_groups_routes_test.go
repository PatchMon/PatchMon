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

func TestBulkAddGroupsRoute(t *testing.T) {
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

	const password = "Bulk-Route-Pass-9!"
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	hashStr := string(hash)
	perms := store.NewPermissionsStore(d)
	users := store.NewUsersStore(d)
	newUser := func(role string) string {
		u := &models.User{ID: uuid.NewString(), Username: "bulk" + uuid.NewString()[:8], Email: "bulk-" + uuid.NewString()[:8] + "@example.com",
			Role: role, IsActive: true, PasswordHash: &hashStr}
		if err := users.Create(ctx, u); err != nil {
			t.Fatal(err)
		}
		return u.Username
	}
	role := func(manageHosts bool) string {
		name := "bulk_" + uuid.NewString()[:8]
		if err := perms.UpsertRole(ctx, &models.RolePermission{ID: uuid.NewString(), Role: name, CanViewHosts: true, CanManageHosts: manageHosts}); err != nil {
			t.Fatal(err)
		}
		return name
	}
	hostID, kept, added := uuid.NewString(), uuid.NewString(), uuid.NewString()
	for _, id := range []string{kept, added} {
		if _, err := d.Exec(ctx, `INSERT INTO host_groups (id, name, updated_at) VALUES ($1, $1, NOW())`, id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.Exec(ctx, `INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key) VALUES ($1, $1, 'linux', '1', NOW(), $1, $1)`, hostID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(ctx, `INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES (gen_random_uuid()::text, $1, $2)`, hostID, kept); err != nil {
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

	const path = "/api/v1/hosts/bulk/groups/add"
	add := `{"hostIds":["` + hostID + `"],"groupIds":["` + added + `"]}`
	viewer, manager := token(newUser(role(false))), token(newUser(role(true)))
	for _, c := range []struct {
		name, tok, body   string
		want, memberships int
	}{
		{"without can_manage_hosts", viewer, add, http.StatusForbidden, 1},
		{"no groups", manager, `{"hostIds":["` + hostID + `"]}`, http.StatusBadRequest, 1},
		{"adds", manager, add, http.StatusOK, 2},
	} {
		if got := call(c.tok, http.MethodPost, path, c.body); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
		var n int
		if err := d.RawQueryRow(ctx, `SELECT count(*) FROM host_group_memberships WHERE host_id = $1`, hostID).Scan(&n); err != nil || n != c.memberships {
			t.Errorf("%s: %d memberships (%v), want %d", c.name, n, err, c.memberships)
		}
	}
}
