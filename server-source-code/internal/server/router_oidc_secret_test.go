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
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

func TestStartupOidcEntryRefusesAnUndecryptableSecret(t *testing.T) {
	t.Setenv("ENV_FILE", "/nonexistent")
	t.Setenv("DATABASE_URL", pgtest.URL(t))
	t.Setenv("JWT_SECRET", "router-test-secret-0123456789abcdef")
	t.Setenv("AI_ENCRYPTION_KEY", "router-test-encryption-key-0123456")
	t.Setenv("APP_ENV", "development")
	t.Setenv("CORS_ORIGIN", "http://example.com")
	for _, k := range []string{"OIDC_ISSUER_URL", "OIDC_CLIENT_ID", "OIDC_CLIENT_SECRET", "OIDC_REDIRECT_URI", "OIDC_SCOPES", "OIDC_ENABLED"} {
		t.Setenv(k, "")
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	enc, err := util.NewEncryption()
	if err != nil {
		t.Fatal(err)
	}
	ciphertext, err := enc.Encrypt("s3cret")
	if err != nil {
		t.Fatal(err)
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

	ctx := context.Background()
	cases := []struct {
		name   string
		secret string
		want   bool
	}{
		{"plaintext", "s3cret", false},
		{"ciphertext-shaped", strings.Repeat("a", 24) + ":" + strings.Repeat("b", 32) + ":00", false},
		{"ciphertext under another key", foreign, false},
		{"ciphertext under the server key", ciphertext, true},
	}
	for _, c := range cases {
		d := pgtest.OpenEmpty(t)
		if _, err := d.Exec(ctx, `UPDATE settings SET oidc_enabled = true, oidc_issuer_url = 'https://idp.example.invalid',
			oidc_client_id = 'patchmon', oidc_client_secret = $1, oidc_redirect_uri = 'http://127.0.0.1/api/v1/auth/oidc/callback'`, c.secret); err != nil {
			t.Fatal(err)
		}
		mr := miniredis.RunT(t)
		rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
		t.Cleanup(func() { _ = rdb.Close() })

		h := NewRouter(ctx, cfg, d, rdb, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/auth/oidc/config", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: GET /auth/oidc/config: %d %s", c.name, rec.Code, rec.Body.String())
		}
		var res struct {
			Enabled bool `json:"enabled"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
			t.Fatal(err)
		}
		if res.Enabled != c.want {
			t.Errorf("%s: SSO enabled %v, want %v", c.name, res.Enabled, c.want)
		}
	}
}

func TestOidcConfigWithoutRedisRefusesAnUnreadableSecret(t *testing.T) {
	for _, k := range []string{"OIDC_ISSUER_URL", "OIDC_CLIENT_ID", "OIDC_CLIENT_SECRET", "OIDC_REDIRECT_URI", "OIDC_SCOPES", "OIDC_ENABLED"} {
		t.Setenv(k, "")
	}
	t.Setenv("AI_ENCRYPTION_KEY", "router-test-encryption-key-0123456")
	enc, err := util.NewEncryption()
	if err != nil {
		t.Fatal(err)
	}
	ciphertext, err := enc.Encrypt("s3cret")
	if err != nil {
		t.Fatal(err)
	}
	d := pgtest.OpenEmpty(t)
	settings := store.NewSettingsStore(d)
	cases := []struct {
		name   string
		secret string
		enc    *util.Encryption
		want   bool
	}{
		{"ciphertext under the key", ciphertext, enc, true},
		{"nil encryption", ciphertext, nil, false},
		{"failing encryption", ciphertext, &util.Encryption{}, false},
		{"plaintext row", "s3cret", enc, false},
	}
	for _, c := range cases {
		if _, err := d.Exec(context.Background(), `UPDATE settings SET oidc_enabled = true, oidc_disable_local_auth = true,
			oidc_issuer_url = 'https://idp.example.invalid', oidc_client_id = 'patchmon', oidc_client_secret = $1,
			oidc_redirect_uri = 'http://127.0.0.1/api/v1/auth/oidc/callback'`, c.secret); err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		oidcConfigWithoutRedis(&config.Config{}, settings, c.enc)(rec, httptest.NewRequest(http.MethodGet, "/api/v1/auth/oidc/config", nil))
		var res struct {
			Enabled          bool `json:"enabled"`
			DisableLocalAuth bool `json:"disableLocalAuth"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
			t.Fatal(err)
		}
		if res.Enabled != c.want || res.DisableLocalAuth != c.want {
			t.Errorf("%s: enabled %v disableLocalAuth %v, want both %v", c.name, res.Enabled, res.DisableLocalAuth, c.want)
		}
	}
}
