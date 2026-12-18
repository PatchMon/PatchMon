package server

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	goredis "github.com/redis/go-redis/v9"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/context/hostctxtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestRouterKeepsAPortalOwnerAbleToSignIn(t *testing.T) {
	const host = "acme.example.test"
	pub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ENV_FILE", "/nonexistent")
	t.Setenv("DATABASE_URL", pgtest.URL(t))
	t.Setenv("JWT_SECRET", "router-test-secret-0123456789abcdef")
	t.Setenv("AI_ENCRYPTION_KEY", "router-test-encryption-key-0123456")
	t.Setenv("APP_ENV", "development")
	t.Setenv("CORS_ORIGIN", "http://example.com")
	t.Setenv("PORTAL_HANDOFF_PUBLIC_KEYS", "k1="+base64.RawURLEncoding.EncodeToString(pub))
	t.Setenv("PORTAL_HANDOFF_ISSUER", "https://portal.example.test")
	t.Setenv("PORTAL_HANDOFF_URL", "https://portal.example.test/patchmon/sign-in")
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
	h := NewRouter(ctx, cfg, d, rdb, nil, nil, nil, reg, hostctxtest.PoolCache(reg, map[string]*database.DB{host: d}), nil, nil, nil, nil, nil)

	subject := "contact:1-" + strings.Repeat("a", 22)
	owner := &models.User{ID: uuid.NewString(), Username: "owner", Email: "owner@example.test", Role: "superadmin", IsActive: true, PortalSubject: &subject}
	if err := store.NewUsersStore(d).Create(ctx, owner); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(ctx, `UPDATE users SET portal_subject = $1 WHERE id = $2`, subject, owner.ID); err != nil {
		t.Fatal(err)
	}
	sess, err := store.NewSessionsStore(d).Create(ctx, owner.ID, uuid.NewString(), uuid.NewString(), "192.0.2.10", "test", "", "", time.Now().Add(time.Hour), false, nil)
	if err != nil {
		t.Fatal(err)
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"sub": owner.ID, "role": "superadmin", "typ": "access", "sessionId": sess.ID, "jti": uuid.NewString(),
		"iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix(),
	}).SignedString([]byte(cfg.JWTSecret))
	if err != nil {
		t.Fatal(err)
	}
	do := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.RemoteAddr = "192.0.2.10:1234"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("X-Forwarded-Host", host)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	if rec := do(http.MethodPut, "/api/v1/auth/portal/settings", `{"portal_signin_enabled":false}`); rec.Code != http.StatusConflict {
		t.Fatalf("portal switch off: %d %s", rec.Code, rec.Body.String())
	}
	if rec := do(http.MethodPut, "/api/v1/auth/profile", `{"email":"typo@example.test"}`); rec.Code != http.StatusConflict {
		t.Fatalf("owner email change: %d %s", rec.Code, rec.Body.String())
	}
	var enabled bool
	var email string
	if err := d.RawQueryRow(ctx, `SELECT s.portal_signin_enabled, u.email FROM settings s, users u WHERE u.id = $1`, owner.ID).Scan(&enabled, &email); err != nil || !enabled || email != owner.Email {
		t.Fatalf("changed: enabled=%v email=%q %v", enabled, email, err)
	}
}
