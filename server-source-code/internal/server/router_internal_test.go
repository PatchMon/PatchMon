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

func TestLicenceDeliveryRoutesAreOnlyOnTheInternalRouter(t *testing.T) {
	const host = "acme.example.test"
	const secret = "delivery-secret-0123456789abcdef0123"
	t.Setenv("ENV_FILE", "/nonexistent")
	t.Setenv("DATABASE_URL", pgtest.URL(t))
	t.Setenv("JWT_SECRET", "router-test-secret-0123456789abcdef")
	t.Setenv("AI_ENCRYPTION_KEY", "router-test-encryption-key-0123456")
	t.Setenv("APP_ENV", "development")
	t.Setenv("CORS_ORIGIN", "http://example.com")
	t.Setenv("PATCHMON_LICENSE_SERVER_URL", "https://licence.example.invalid")
	t.Setenv("LICENSE_DELIVERY_SECRET", secret)
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	d := pgtest.OpenEmpty(t)
	mr := miniredis.RunT(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	reg := hostctxtest.Registry(t, &hostctx.Entry{ID: "c1", Slug: "acme", Host: host, DatabaseURL: "postgresql://u:p@127.0.0.1:1/acme"})
	public, internal := NewRouters(ctx, cfg, d, rdb, nil, nil, nil, reg, hostctxtest.PoolCache(reg, map[string]*database.DB{host: d}), nil, nil, nil, nil, nil, nil)
	if internal == nil {
		t.Fatal("no internal router with a registry and LICENSE_DELIVERY_SECRET")
	}

	do := func(h http.Handler, path, fwd, sent, body string) (int, map[string]any) {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if fwd != "" {
			req.Header.Set("X-Forwarded-Host", fwd)
		}
		if sent != "" {
			req.Header.Set("X-Licence-Delivery-Secret", sent)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}

	for _, path := range []string{"/api/v1/internal/license/key", "/api/v1/internal/license/refresh"} {
		if code, body := do(public, path, host, secret, `{"key":"PMK1-ABCD"}`); code != http.StatusNotFound || body["code"] != "not_found" {
			t.Fatalf("public %s: %d %v", path, code, body)
		}
		if code, _ := do(internal, path, host, "", `{}`); code != http.StatusUnauthorized {
			t.Fatalf("internal %s without the secret: %d", path, code)
		}
		if code, body := do(internal, path, "ghost.example.test", secret, `{}`); code != http.StatusNotFound || body["code"] != "unknown_context" {
			t.Fatalf("internal %s for an unknown host: %d %v", path, code, body)
		}
		if code, body := do(internal, path, "", secret, `{}`); code != http.StatusNotFound || body["code"] != "unknown_context" {
			t.Fatalf("internal %s without a host: %d %v", path, code, body)
		}
	}

	code, body := do(internal, "/api/v1/internal/license/refresh", host, secret, "")
	if code != http.StatusConflict || body["code"] != "license_not_online" || body["source"] != "none" || body["licence_id"] != "" {
		t.Fatalf("refresh with no licence: %d %v", code, body)
	}
	code, body = do(internal, "/api/v1/internal/license/key", host, secret, `{"key":"not-a-key","expect_licence_id":""}`)
	if code != http.StatusBadRequest || body["code"] != "invalid_request" || body["source"] != "none" {
		t.Fatalf("key with a malformed key: %d %v", code, body)
	}

	t.Setenv("LICENSE_DELIVERY_SECRET", "")
	cfg, err = config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if _, internal := NewRouters(ctx, cfg, d, rdb, nil, nil, nil, reg, hostctxtest.PoolCache(reg, map[string]*database.DB{host: d}), nil, nil, nil, nil, nil, nil); internal != nil {
		t.Fatal("internal router built without LICENSE_DELIVERY_SECRET")
	}
	if _, internal := NewRouters(ctx, cfg, d, rdb, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil); internal != nil {
		t.Fatal("internal router built without a context registry")
	}
}
