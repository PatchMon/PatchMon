package server

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	goredis "github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/context/hostctxtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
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

func TestRouterUnreadableSecretReopensPasswordAndPortalSignIn(t *testing.T) {
	const host = "acme.example.test"
	pub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ENV_FILE", "/nonexistent")
	t.Setenv("DATABASE_URL", pgtest.URL(t))
	t.Setenv("JWT_SECRET", "router-test-secret-0123456789abcdef")
	t.Setenv("APP_ENV", "development")
	t.Setenv("CORS_ORIGIN", "http://example.com")
	t.Setenv("PORTAL_HANDOFF_PUBLIC_KEYS", "k1="+base64.RawURLEncoding.EncodeToString(pub))
	t.Setenv("PORTAL_HANDOFF_ISSUER", "https://portal.example.test")
	t.Setenv("PORTAL_HANDOFF_URL", "https://portal.example.test/patchmon/sign-in")
	for _, k := range []string{"OIDC_ISSUER_URL", "OIDC_CLIENT_ID", "OIDC_CLIENT_SECRET", "OIDC_REDIRECT_URI", "OIDC_SCOPES", "OIDC_ENABLED"} {
		t.Setenv(k, "")
	}
	t.Setenv("AI_ENCRYPTION_KEY", "another-installation-key-0123456789")
	other, err := util.NewEncryption()
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := other.Encrypt("s3cret")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("AI_ENCRYPTION_KEY", "router-test-encryption-key-0123456")
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	d := pgtest.OpenEmpty(t)
	if _, err := d.Exec(ctx, `UPDATE settings SET oidc_enabled = true, oidc_disable_local_auth = true, oidc_issuer_url = 'https://idp.example.invalid',
		oidc_client_id = 'patchmon', oidc_client_secret = $1, oidc_redirect_uri = 'https://acme.example.test/api/v1/auth/oidc/callback'`, foreign); err != nil {
		t.Fatal(err)
	}
	const password = "Router-Test-Pass-9!"
	hash, err := bcrypt.GenerateFromPassword([]byte(password), 12)
	if err != nil {
		t.Fatal(err)
	}
	hashStr := string(hash)
	admin := &models.User{ID: uuid.NewString(), Username: "pwadmin", Email: "pwadmin@example.test", Role: "superadmin", IsActive: true, PasswordHash: &hashStr}
	if err := store.NewUsersStore(d).Create(ctx, admin); err != nil {
		t.Fatal(err)
	}
	mr := miniredis.RunT(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	reg := hostctxtest.Registry(t, &hostctx.Entry{ID: "c1", Slug: "acme", Host: host, DatabaseURL: "postgresql://u:p@127.0.0.1:1/acme"})
	h := NewRouter(ctx, cfg, d, rdb, nil, nil, nil, reg, hostctxtest.PoolCache(reg, map[string]*database.DB{host: d}), nil, nil, nil, nil, nil)

	do := func(method, path, token, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.RemoteAddr = "192.0.2.10:1234"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Forwarded-Host", host)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	var res struct {
		Enabled          bool   `json:"enabled"`
		DisableLocalAuth bool   `json:"disableLocalAuth"`
		Token            string `json:"token"`
	}
	call := func(method, path, token, body string, want int) {
		t.Helper()
		rec := do(method, path, token, body)
		if rec.Code != want {
			t.Fatalf("%s %s: %d %s, want %d", method, path, rec.Code, rec.Body.String(), want)
		}
		res.Enabled, res.DisableLocalAuth = false, false
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
	}

	if call(http.MethodGet, "/api/v1/auth/oidc/config", "", "", http.StatusOK); res.Enabled || res.DisableLocalAuth {
		t.Fatalf("oidc config: enabled %v disableLocalAuth %v", res.Enabled, res.DisableLocalAuth)
	}
	if call(http.MethodGet, "/api/v1/auth/portal/config", "", "", http.StatusOK); !res.Enabled {
		t.Fatal("portal button hidden")
	}
	if call(http.MethodPost, "/api/v1/auth/login", "", `{"username":"pwadmin","password":"`+password+`"}`, http.StatusOK); res.Token == "" {
		t.Fatal("no token")
	}
	token := res.Token

	rec := do(http.MethodPut, "/api/v1/auth/oidc/settings", token, `{"oidc_client_secret":"s3cret"}`)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "Give another superadmin a way in first") {
		t.Fatalf("re-entering the secret with no SSO superadmin: %d %s", rec.Code, rec.Body.String())
	}
	var stored string
	if err := d.RawQueryRow(ctx, `SELECT oidc_client_secret FROM settings`).Scan(&stored); err != nil || stored != foreign {
		t.Fatalf("stored secret changed: %v", err)
	}

	call(http.MethodPut, "/api/v1/auth/oidc/settings", token, `{"oidc_disable_local_auth":false}`, http.StatusOK)
	call(http.MethodPut, "/api/v1/auth/oidc/settings", token, `{"oidc_client_secret":"s3cret"}`, http.StatusOK)
	if call(http.MethodGet, "/api/v1/auth/oidc/config", "", "", http.StatusOK); !res.Enabled || res.DisableLocalAuth {
		t.Fatalf("after recovery: enabled %v disableLocalAuth %v", res.Enabled, res.DisableLocalAuth)
	}
}
