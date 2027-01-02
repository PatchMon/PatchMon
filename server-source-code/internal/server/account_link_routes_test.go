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
	t.Setenv("ACCOUNT_LINK_PORTAL_LINKS", mode)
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
	{http.MethodPost, "/api/v1/account-link/portal-link"},
}

var supportRoutes = append([]struct{ method, path string }{
	{http.MethodGet, "/api/v1/support/cover"},
	{http.MethodGet, "/api/v1/support/tickets"},
	{http.MethodGet, "/api/v1/support/tickets/T-2652-0007"},
}, transferRoutes...)

func TestAccountLinkRoutePermissions(t *testing.T) {
	m, host := accountLinkRouter(t, "on")
	if _, err := m.d.Exec(context.Background(), `UPDATE role_permissions SET can_use_support = false WHERE role = 'user'`); err != nil {
		t.Fatal(err)
	}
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
			t.Errorf("%s without either permission: %d %s", rt.path, rec.Code, rec.Body)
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

func TestSupportRoutePermissions(t *testing.T) {
	m, host := accountLinkRouter(t, "on")
	for role, set := range map[string]string{"sup_only": "can_use_support", "bill_only": "can_manage_billing"} {
		if _, err := m.d.Exec(context.Background(), `INSERT INTO role_permissions (id, role, can_use_support, can_manage_billing, updated_at) VALUES ($1, $1, $2, $3, now())`,
			role, set == "can_use_support", set == "can_manage_billing"); err != nil {
			t.Fatal(err)
		}
	}
	_, support := m.user("sup_only")
	_, billing := m.user("bill_only")
	in := map[string]string{"X-Forwarded-Host": host}
	for _, rt := range supportRoutes {
		if rec := m.do(rt.method, rt.path, "", "", in); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s signed out: %d", rt.method, rt.path, rec.Code)
		}
		if rec := m.do(rt.method, rt.path, billing, "", in); rec.Code != http.StatusForbidden {
			t.Errorf("%s %s without can_use_support: %d", rt.method, rt.path, rec.Code)
		}
		if rec := m.do(rt.method, rt.path, support, "", in); rec.Code == http.StatusForbidden || rec.Code == http.StatusUnauthorized {
			t.Errorf("%s %s with can_use_support: %d %s", rt.method, rt.path, rec.Code, rec.Body)
		}
		if rec := m.do(rt.method, rt.path, support, "", nil); rec.Code != http.StatusNotFound {
			t.Errorf("%s %s without a registry entry: %d", rt.method, rt.path, rec.Code)
		}
		if rt.method == http.MethodPost {
			if rec := m.do(rt.method, rt.path, support, "", map[string]string{"X-Forwarded-Host": host, "Origin": "https://evil.example"}); rec.Code != http.StatusForbidden {
				t.Errorf("%s from another origin: %d", rt.path, rec.Code)
			}
		}
	}
	for path, want := range map[string]int{"/api/v1/account-link/cloud/start": http.StatusConflict, "/api/v1/account-link/billing": http.StatusForbidden} {
		method := http.MethodPost
		if strings.HasSuffix(path, "billing") {
			method = http.MethodGet
		}
		if rec := m.do(method, path, support, `{}`, in); rec.Code != want {
			t.Errorf("%s with only can_use_support: %d %s", path, rec.Code, rec.Body)
		}
	}
}

func TestSupportRoutesWhileOff(t *testing.T) {
	m, host := accountLinkRouter(t, "off")
	_, admin := m.user("superadmin")
	for _, rt := range supportRoutes {
		if rec := m.do(rt.method, rt.path, admin, "", map[string]string{"X-Forwarded-Host": host}); rec.Code != http.StatusNotFound {
			t.Errorf("%s %s: %d", rt.method, rt.path, rec.Code)
		}
	}
}

func TestPortalLinkRateLimit(t *testing.T) {
	m, host := accountLinkRouter(t, "on")
	_, first := m.user("superadmin")
	_, second := m.user("superadmin")
	in := map[string]string{"X-Forwarded-Host": host}
	const path = "/api/v1/account-link/portal-link"
	for i := range 10 {
		if rec := m.do(http.MethodPost, path, first, `{}`, in); rec.Code == http.StatusTooManyRequests {
			t.Fatalf("limited after %d", i)
		}
	}
	if rec := m.do(http.MethodPost, path, first, `{}`, in); rec.Code != http.StatusTooManyRequests {
		t.Errorf("request 11: %d", rec.Code)
	}
	if rec := m.do(http.MethodPost, path, second, `{}`, in); rec.Code == http.StatusTooManyRequests {
		t.Error("another user was limited")
	}
}
