package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"
	goredis "github.com/redis/go-redis/v9"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/context/hostctxtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

// TestRouterWithACloudRegistry pins what PatchMon Cloud's router does with a host, whatever else a server can be.
func TestRouterWithACloudRegistry(t *testing.T) {
	const host, reload = "acme.example.test", "reload-secret-0123456789"
	for k, v := range map[string]string{"ENV_FILE": "/nonexistent", "DATABASE_URL": pgtest.URL(t), "JWT_SECRET": "router-test-secret-0123456789abcdef",
		"AI_ENCRYPTION_KEY": "router-test-encryption-key-0123456", "APP_ENV": "development", "CORS_ORIGIN": "http://example.com", "AUTH_RATE_LIMIT_MAX": "1000",
		"REGISTRY_DATABASE_URL": "postgresql://registry", "REGISTRY_RELOAD_SECRET": reload} {
		t.Setenv(k, v)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	def, own := pgtest.OpenEmpty(t), pgtest.OpenEmpty(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	reg := hostctxtest.Registry(t, &hostctx.Entry{ID: "c1", Slug: "acme", Host: host, DatabaseURL: "postgresql://u:p@127.0.0.1:1/acme"})
	h := NewRouter(ctx, cfg, def, rdb, nil, nil, nil, reg, hostctxtest.PoolCache(reg, map[string]*database.DB{host: own}), nil, nil, nil, nil, nil)
	inDefault, inOwn := &mcpRouter{t: t, h: h, d: def, rdb: rdb}, &mcpRouter{t: t, h: h, d: own, rdb: rdb}
	in := map[string]string{"X-Forwarded-Host": host}

	for d, attempts := range map[*database.DB]int{def: 2, own: 4} {
		if _, err := d.Exec(ctx, `UPDATE settings SET max_login_attempts = $1, lockout_duration_minutes = 15`, attempts); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name    string
		headers map[string]string
		max     int
		key     string
	}{{"the default context", nil, 2, "login:lockout:"}, {"a registered context", in, 4, "t:" + host + ":login:lockout:"}} {
		n := 0
		for ; n < 10; n++ {
			req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(`{"username":"nobody","password":"wrong"}`))
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			if h.ServeHTTP(rec, req); rec.Code == http.StatusTooManyRequests {
				break
			}
		}
		if n != tc.max && n != tc.max-1 {
			t.Errorf("%s locks after %d attempts, its own setting is %d", tc.name, n, tc.max)
		}
		found := false
		for _, k := range rdb.Keys(ctx, "*login:lockout:*").Val() {
			found = found || strings.HasPrefix(k, tc.key)
		}
		if !found {
			t.Errorf("%s: no key %q in %v", tc.name, tc.key, rdb.Keys(ctx, "*").Val())
		}
	}

	if rec := inOwn.do(http.MethodGet, "/api/v1/settings/login-settings", "", "", map[string]string{"X-Forwarded-Host": "ghost.example.test"}); rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"code":"host_not_found"`) {
		t.Errorf("an unknown host: %d %s", rec.Code, rec.Body)
	}
	rec := inOwn.do(http.MethodGet, "/api/v1/settings/login-settings", "", "", map[string]string{"X-Forwarded-Host": host, "X-Forwarded-Proto": "https", "Origin": "https://" + host})
	if rec.Code != http.StatusOK || rec.Header().Get("Access-Control-Allow-Origin") != "https://"+host {
		t.Errorf("the context's own origin: %d %q", rec.Code, rec.Header().Get("Access-Control-Allow-Origin"))
	}

	installID := func(d *database.DB) (id string) {
		if err := d.RawQueryRow(ctx, `SELECT install_id::text FROM install_identity`).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	hash := bcryptHash(t, mcpTestPassword, 4)
	for _, d := range []*database.DB{def, own} {
		if _, err := d.Exec(ctx, `INSERT INTO users (id, username, email, role, is_active, updated_at, password_hash) VALUES ('same-id', 'admin', 'admin@example.test', 'superadmin', true, NOW(), $1)`, hash); err != nil {
			t.Fatal(err)
		}
	}
	tokens := map[*database.DB]string{}
	for d, headers := range map[*database.DB]map[string]string{def: nil, own: in} {
		rec := inOwn.do(http.MethodPost, "/api/v1/auth/login", "", `{"username":"admin","password":"`+mcpTestPassword+`"}`, headers)
		tokens[d] = jsonField(t, rec, "token")
		var body struct {
			Install struct {
				InstallID string `json:"install_id"`
			} `json:"install"`
		}
		rec = inOwn.do(http.MethodGet, "/api/v1/license/status", tokens[d], "", headers)
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &body) != nil || body.Install.InstallID != installID(d) {
			t.Errorf("the licence must be read from the context's own database: %d %s", rec.Code, rec.Body)
		}
		rec = inOwn.do(http.MethodGet, "/api/v1/license/request-file", tokens[d], "", headers)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"code":"license_upload_unavailable"`) {
			t.Errorf("a request file on a server with several contexts: %d %s", rec.Code, rec.Body)
		}
	}
	if rec := inDefault.do(http.MethodGet, "/api/v1/auth/profile", tokens[own], "", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("a context's session on the default one: %d", rec.Code)
	}
	if rec := inOwn.do(http.MethodGet, "/api/v1/auth/profile", tokens[def], "", in); rec.Code != http.StatusUnauthorized {
		t.Errorf("a default session in a context: %d", rec.Code)
	}

	if rec := inOwn.do(http.MethodPost, "/internal/reload-tenant?host="+host, "", "", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("reload without the secret: %d %s", rec.Code, rec.Body)
	}
	if rec := inOwn.do(http.MethodPost, "/internal/reload-tenant?host="+host, "", "", map[string]string{"X-Registry-Reload-Secret": reload}); rec.Code != http.StatusOK {
		t.Errorf("reload with the secret: %d %s", rec.Code, rec.Body)
	}
}
