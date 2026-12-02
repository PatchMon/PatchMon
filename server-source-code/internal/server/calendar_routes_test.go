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

func TestCalendarRoutesNeedCalendarPermissions(t *testing.T) {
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

	const password = "Calendar-Route-Pass-9!"
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	hashStr := string(hash)
	perms := store.NewPermissionsStore(d)
	users := store.NewUsersStore(d)
	userWith := func(rp models.RolePermission) string {
		rp.ID = uuid.NewString()
		rp.Role = "cal_route_" + uuid.NewString()[:8]
		if err := perms.UpsertRole(ctx, &rp); err != nil {
			t.Fatal(err)
		}
		u := &models.User{ID: uuid.NewString(), Username: "cal" + uuid.NewString()[:8], Email: "cal-" + uuid.NewString()[:8] + "@example.com",
			Role: rp.Role, IsActive: true, PasswordHash: &hashStr}
		if err := users.Create(ctx, u); err != nil {
			t.Fatal(err)
		}
		return u.Username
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

	legacy := token(userWith(models.RolePermission{CanViewHosts: true, CanViewReports: true, CanViewDashboard: true}))
	viewer := token(userWith(models.RolePermission{CanViewCalendar: true}))
	events := "/api/v1/calendar/events?from=2026-11-01T00:00:00Z&to=2026-11-08T00:00:00Z"
	for _, c := range []struct {
		name, tok, method, path, body string
		forbidden                     bool
	}{
		{"events without can_view_calendar", legacy, http.MethodGet, events, "", true},
		{"feed create without calendar permissions", legacy, http.MethodPost, "/api/v1/calendar/feeds", `{"name":"x"}`, true},
		{"feed rename without calendar permissions", legacy, http.MethodPatch, "/api/v1/calendar/feeds/missing", `{"name":"x"}`, true},
		{"feed regenerate without calendar permissions", legacy, http.MethodPost, "/api/v1/calendar/feeds/missing/regenerate", "", true},
		{"events with can_view_calendar", viewer, http.MethodGet, events, "", false},
		{"feed create without can_subscribe_calendar", viewer, http.MethodPost, "/api/v1/calendar/feeds", `{"name":"x"}`, true},
		{"own feeds list without can_subscribe_calendar", viewer, http.MethodGet, "/api/v1/calendar/feeds", "", false},
		{"own feed delete without can_subscribe_calendar", viewer, http.MethodDelete, "/api/v1/calendar/feeds/missing", "", false},
	} {
		got := call(c.tok, c.method, c.path, c.body)
		if (got == http.StatusForbidden) != c.forbidden || got == http.StatusUnauthorized {
			t.Errorf("%s: got %d, forbidden want %v", c.name, got, c.forbidden)
		}
	}
}
