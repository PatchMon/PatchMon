package server

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"
	goredis "github.com/redis/go-redis/v9"

	"github.com/PatchMon/PatchMon/server-source-code/internal/accountlink"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/context/hostctxtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

func accountLinkRouter(t *testing.T, mode string) (*mcpRouter, string) {
	t.Helper()
	const host = "acme.example.test"
	t.Setenv("ENV_FILE", "/nonexistent")
	t.Setenv("DATABASE_URL", pgtest.URL(t))
	t.Setenv("JWT_SECRET", "router-test-secret-0123456789abcdef")
	t.Setenv("AI_ENCRYPTION_KEY", "router-test-encryption-key-0123456")
	t.Setenv("APP_ENV", "development")
	t.Setenv("CORS_ORIGIN", "http://example.com")
	t.Setenv("ACCOUNT_LINK", mode)
	t.Setenv("ACCOUNT_LINK_URL", "https://portal.example.invalid")
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	enc, err := util.NewEncryption()
	if err != nil {
		t.Fatal(err)
	}
	d := pgtest.OpenEmpty(t)
	mr := miniredis.RunT(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	reg := hostctxtest.Registry(t, &hostctx.Entry{ID: "c1", Slug: "acme", Host: host, DatabaseURL: "postgresql://u:p@127.0.0.1:1/acme"})
	resolver := &hostctx.DBResolver{Default: d}
	keyring, err := license.CompiledKeyring()
	if err != nil {
		t.Fatal(err)
	}
	lic := license.NewService(store.NewLicenseStore(resolver), keyring, reg, license.ConfigFromEnv(true, true, "2.2.0"), nil)
	links := accountlink.NewService(accountlink.ConfigFrom(cfg, reg), store.NewAccountLinkStore(resolver), lic, store.NewAuditLogsStore(resolver), enc, &hostctx.RedisResolver{Default: rdb}, nil)
	h, _ := NewRouters(context.Background(), cfg, d, rdb, nil, nil, nil, reg, hostctxtest.PoolCache(reg, map[string]*database.DB{host: d}), nil, nil, nil, nil, lic, links)
	return &mcpRouter{t: t, h: h, d: d, rdb: rdb}, host
}

var accountLinkRoutes = []struct{ method, path string }{
	{http.MethodPost, "/api/v1/account-link/cloud/start"},
	{http.MethodPost, "/api/v1/account-link/cloud/complete"},
	{http.MethodGet, "/api/v1/account-link/billing"},
}

func TestAccountLinkRoutePermissions(t *testing.T) {
	m, host := accountLinkRouter(t, "on")
	_, user := m.user("user")
	_, admin := m.user("superadmin")
	in := map[string]string{"X-Forwarded-Host": host}
	const status = "/api/v1/account-link/status"
	for _, rt := range append(accountLinkRoutes, struct{ method, path string }{http.MethodGet, status}) {
		if rec := m.do(rt.method, rt.path, "", `{}`, in); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s signed out: %d %s", rt.path, rec.Code, rec.Body)
		}
	}
	for _, rt := range accountLinkRoutes {
		if rec := m.do(rt.method, rt.path, user, `{}`, in); rec.Code != http.StatusForbidden {
			t.Errorf("%s without can_manage_billing: %d %s", rt.path, rec.Code, rec.Body)
		}
		if rec := m.do(rt.method, rt.path, admin, `{}`, nil); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"code":"not_found"`) {
			t.Errorf("%s without a registry entry: %d %s", rt.path, rec.Code, rec.Body)
		}
		if rt.method == http.MethodPost {
			if rec := m.do(rt.method, rt.path, admin, `{}`, map[string]string{"X-Forwarded-Host": host, "Origin": "https://evil.example"}); rec.Code != http.StatusForbidden {
				t.Errorf("%s from another origin: %d %s", rt.path, rec.Code, rec.Body)
			}
		}
	}
	if rec := m.do(http.MethodGet, status, admin, "", nil); rec.Code != http.StatusNotFound {
		t.Errorf("status without a registry entry: %d", rec.Code)
	}
	if rec := m.do(http.MethodGet, status, user, "", in); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"available":false`) {
		t.Errorf("status: %d %s", rec.Code, rec.Body)
	}
}

func TestAccountLinkRoutesWhileOff(t *testing.T) {
	m, host := accountLinkRouter(t, "off")
	_, admin := m.user("superadmin")
	in := map[string]string{"X-Forwarded-Host": host}
	for _, rt := range accountLinkRoutes {
		if rec := m.do(rt.method, rt.path, admin, `{}`, in); rec.Code != http.StatusNotFound {
			t.Errorf("%s: %d %s", rt.path, rec.Code, rec.Body)
		}
	}
	rec := m.do(http.MethodGet, "/api/v1/account-link/status", admin, "", in)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"available":false,"reason":"switched_off"`) {
		t.Errorf("status: %d %s", rec.Code, rec.Body)
	}
}

func TestAccountLinkBillingRateLimitIsPerUser(t *testing.T) {
	m, host := accountLinkRouter(t, "on")
	_, first := m.user("superadmin")
	_, second := m.user("superadmin")
	in := map[string]string{"X-Forwarded-Host": host}
	const path = "/api/v1/account-link/billing?page=0"
	for i := range 60 {
		if rec := m.do(http.MethodGet, path, first, "", in); rec.Code == http.StatusTooManyRequests {
			t.Fatalf("limited after %d", i)
		}
	}
	if rec := m.do(http.MethodGet, path, first, "", in); rec.Code != http.StatusTooManyRequests {
		t.Errorf("request 61: %d", rec.Code)
	}
	if rec := m.do(http.MethodGet, path, second, "", in); rec.Code == http.StatusTooManyRequests {
		t.Error("another user was limited")
	}
}
