package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
	"github.com/go-chi/chi/v5"
)

func testEncryption(t *testing.T) *util.Encryption {
	t.Helper()
	t.Setenv("AI_ENCRYPTION_KEY", strings.Repeat("5e", 32))
	enc, err := util.NewEncryption()
	if err != nil {
		t.Fatal(err)
	}
	return enc
}

func unavailableEncryption() map[string]*util.Encryption {
	return map[string]*util.Encryption{"nil": nil, "failing": {}}
}

func assertSealed(t *testing.T, enc *util.Encryption, stored, plain string) {
	t.Helper()
	if stored == plain || !util.IsEncrypted(stored) {
		t.Fatalf("stored %q is not ciphertext", stored)
	}
	got, err := enc.Decrypt(stored)
	if err != nil || got != plain {
		t.Fatalf("stored value decrypts to %q (%v), want %q", got, err, plain)
	}
}

func TestEncryptSecretFailsClosed(t *testing.T) {
	enc := testEncryption(t)
	own, err := enc.Encrypt("own")
	if err != nil {
		t.Fatal(err)
	}
	for name, bad := range unavailableEncryption() {
		for _, v := range []string{"plain-secret", own} {
			out, err := encryptSecret(bad, "test", v)
			if !errors.Is(err, errSecretEncryption) || out != "" {
				t.Errorf("%s: encryptSecret(%q) = %q, %v; want errSecretEncryption", name, v, out, err)
			}
		}
	}
}

func TestEncryptSecretNeverKeepsSubmittedCiphertext(t *testing.T) {
	t.Setenv("AI_ENCRYPTION_KEY", "some-other-installation-key")
	other, err := util.NewEncryption()
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := other.Encrypt("foreign")
	if err != nil {
		t.Fatal(err)
	}
	enc := testEncryption(t)
	own, err := enc.Encrypt("own")
	if err != nil {
		t.Fatal(err)
	}
	shaped := strings.Repeat("a", 24) + ":" + strings.Repeat("b", 32) + ":plain-secret"
	if !util.IsEncrypted(shaped) {
		t.Fatal("test value does not have the ciphertext shape")
	}
	for _, v := range []string{"plain-secret", shaped, foreign, own} {
		out, err := encryptSecret(enc, "test", v)
		if err != nil {
			t.Fatalf("encryptSecret(%q): %v", v, err)
		}
		if out == v {
			t.Fatalf("encryptSecret(%q) kept the submitted value", v)
		}
		assertSealed(t, enc, out, v)
	}
}

func TestApplySecretUpdatesFailClosed(t *testing.T) {
	enc := testEncryption(t)
	prior, err := enc.Encrypt("prior")
	if err != nil {
		t.Fatal(err)
	}
	withPrior := func() *models.Settings {
		return &models.Settings{AiAPIKey: &prior, DiscordClientSecret: &prior, OidcClientSecret: &prior}
	}
	applies := []struct {
		name  string
		key   string
		plain string
		run   func(*models.Settings, map[string]interface{}, *util.Encryption) error
		field func(*models.Settings) *string
	}{
		{"settings", "ai_api_key", "sk-plain", applySettingsUpdate, func(s *models.Settings) *string { return s.AiAPIKey }},
		{"settings", "discord_client_secret", "disc-plain", applySettingsUpdate, func(s *models.Settings) *string { return s.DiscordClientSecret }},
		{"discord", "discordClientSecret", "disc-plain", applyDiscordSettingsUpdate, func(s *models.Settings) *string { return s.DiscordClientSecret }},
		{"oidc", "oidc_client_secret", "oidc-plain", applyOidcSettingsUpdate, func(s *models.Settings) *string { return s.OidcClientSecret }},
	}
	for _, a := range applies {
		req := map[string]interface{}{a.key: a.plain}
		for name, bad := range unavailableEncryption() {
			s := withPrior()
			if err := a.run(s, req, bad); !errors.Is(err, errSecretEncryption) {
				t.Errorf("%s %s with %s encryption: err %v, want errSecretEncryption", a.name, a.key, name, err)
			}
			if got := a.field(s); got == nil || *got != prior {
				t.Errorf("%s %s with %s encryption: field changed", a.name, a.key, name)
			}
		}
		s := withPrior()
		if err := a.run(s, req, enc); err != nil {
			t.Fatalf("%s %s: %v", a.name, a.key, err)
		}
		got := a.field(s)
		if got == nil {
			t.Fatalf("%s %s: field cleared", a.name, a.key)
		}
		assertSealed(t, enc, *got, a.plain)

		s = withPrior()
		if err := a.run(s, map[string]interface{}{a.key: prior}, enc); err != nil {
			t.Errorf("%s %s with ciphertext input: %v", a.name, a.key, err)
			continue
		}
		if got := a.field(s); got == nil || *got == prior {
			t.Errorf("%s %s: submitted ciphertext stored verbatim", a.name, a.key)
			continue
		}
		assertSealed(t, enc, *a.field(s), prior)
	}
}

func TestSettingsSecretWritesFailClosed(t *testing.T) {
	t.Setenv("OIDC_CLIENT_ID", "pm-env")
	d := pgtest.OpenEmpty(t)
	enc := testEncryption(t)
	settings := store.NewSettingsStore(d)
	superadmin := context.WithValue(context.Background(), middleware.UserRoleKey, "superadmin")
	send := func(h http.HandlerFunc, method, body string) int {
		rec := httptest.NewRecorder()
		h(rec, httptest.NewRequest(method, "/", strings.NewReader(body)).WithContext(superadmin))
		return rec.Code
	}
	envCfg := &config.Config{OidcClientID: "pm-env", OidcIssuerURL: "https://env-idp.example", OidcClientSecret: "oidc-env-plain"}
	submitted, err := enc.Encrypt("sk-already-encrypted")
	if err != nil {
		t.Fatal(err)
	}

	writes := []struct {
		name   string
		column string
		plain  string
		send   func(*util.Encryption) int
	}{
		{"PUT /settings ai_api_key", "ai_api_key", "sk-settings", func(e *util.Encryption) int {
			return send((&SettingsHandler{settings: settings, enc: e}).Update, http.MethodPut, `{"ai_provider":"openai","ai_api_key":"sk-settings"}`)
		}},
		{"PUT /settings discord_client_secret", "discord_client_secret", "disc-settings", func(e *util.Encryption) int {
			return send((&SettingsHandler{settings: settings, enc: e}).Update, http.MethodPut, `{"discord_client_secret":"disc-settings"}`)
		}},
		{"PUT /auth/discord/settings", "discord_client_secret", "disc-discord", func(e *util.Encryption) int {
			return send((&DiscordHandler{settings: settings, enc: e}).UpdateSettings, http.MethodPut, `{"discord_client_secret":"disc-discord"}`)
		}},
		{"PUT /auth/oidc/settings", "oidc_client_secret", "oidc-plain", func(e *util.Encryption) int {
			return send((&OidcHandler{cfg: &config.Config{}, settings: settings, enc: e}).UpdateSettings, http.MethodPut, `{"oidc_client_secret":"oidc-plain"}`)
		}},
		{"POST /auth/oidc/settings/import-from-env", "oidc_client_secret", "oidc-env-plain", func(e *util.Encryption) int {
			return send((&OidcHandler{cfg: envCfg, settings: settings, enc: e}).ImportFromEnv, http.MethodPost, "")
		}},
		{"PUT /ai/settings", "ai_api_key", "sk-ai", func(e *util.Encryption) int {
			return send((&AIHandler{settings: settings, enc: e}).UpdateSettings, http.MethodPut, `{"ai_provider":"openai","ai_api_key":"sk-ai"}`)
		}},
		{"PUT /ai/settings with ciphertext input", "ai_api_key", submitted, func(e *util.Encryption) int {
			return send((&AIHandler{settings: settings, enc: e}).UpdateSettings, http.MethodPut, `{"ai_provider":"openai","ai_api_key":"`+submitted+`"}`)
		}},
	}
	for _, w := range writes {
		if _, err := d.Exec(context.Background(), `UPDATE settings SET ai_api_key = NULL, discord_client_secret = NULL, oidc_client_secret = NULL`); err != nil {
			t.Fatal(err)
		}
		for name, bad := range unavailableEncryption() {
			if got := w.send(bad); got != http.StatusInternalServerError {
				t.Errorf("%s with %s encryption: %d, want 500", w.name, name, got)
			}
			if got := settingsColumn(t, d, w.column); got != "" {
				t.Errorf("%s with %s encryption stored %q", w.name, name, got)
			}
		}
		if got := w.send(enc); got != http.StatusOK {
			t.Fatalf("%s: %d, want 200", w.name, got)
		}
		stored := settingsColumn(t, d, w.column)
		assertSealed(t, enc, stored, w.plain)
		for name, bad := range unavailableEncryption() {
			if got := w.send(bad); got != http.StatusInternalServerError {
				t.Errorf("%s over a stored secret with %s encryption: %d, want 500", w.name, name, got)
			}
			if got := settingsColumn(t, d, w.column); got != stored {
				t.Errorf("%s over a stored secret with %s encryption changed it to %q", w.name, name, got)
			}
		}
	}
}

func TestNotificationDestinationWritesFailClosed(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	enc := testEncryption(t)
	ctx := context.Background()
	create := func(e *util.Encryption) (int, string) {
		rec := httptest.NewRecorder()
		body := `{"channel_type":"email","display_name":"Mail","config":{"smtp_password":"create-plain"}}`
		NewNotificationsHandler(d, e, nil, nil, nil, nil, nil).CreateDestination(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)))
		var res struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &res)
		return rec.Code, res.ID
	}
	update := func(e *util.Encryption, id string) int {
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("id", id)
		req := httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{"config":{"smtp_password":"update-plain"}}`))
		rec := httptest.NewRecorder()
		NewNotificationsHandler(d, e, nil, nil, nil, nil, nil).UpdateDestination(rec, req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx)))
		return rec.Code
	}
	stored := func(id string) string {
		t.Helper()
		var v string
		if err := d.RawQueryRow(ctx, `SELECT config_encrypted FROM notification_destinations WHERE id = $1`, id).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	count := func() int {
		t.Helper()
		var n int
		if err := d.RawQueryRow(ctx, `SELECT count(*) FROM notification_destinations`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	before := count()
	for name, bad := range unavailableEncryption() {
		if code, _ := create(bad); code != http.StatusInternalServerError {
			t.Errorf("create with %s encryption: %d, want 500", name, code)
		}
	}
	if n := count() - before; n != 0 {
		t.Fatalf("failed creates stored %d rows", n)
	}
	code, id := create(enc)
	if code != http.StatusCreated || id == "" {
		t.Fatalf("create: %d id %q", code, id)
	}
	first := stored(id)
	assertSealed(t, enc, first, `{"smtp_password":"create-plain"}`)

	for name, bad := range unavailableEncryption() {
		if code := update(bad, id); code != http.StatusInternalServerError {
			t.Errorf("update with %s encryption: %d, want 500", name, code)
		}
		if got := stored(id); got != first {
			t.Errorf("update with %s encryption changed the row to %q", name, got)
		}
	}
	if code := update(enc, id); code != http.StatusOK {
		t.Fatalf("update: %d", code)
	}
	assertSealed(t, enc, stored(id), `{"smtp_password":"update-plain"}`)
}

func settingsColumn(t *testing.T, d *database.DB, column string) string {
	t.Helper()
	var v string
	if err := d.RawQueryRow(context.Background(), `SELECT COALESCE(`+column+`, '') FROM settings LIMIT 1`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestOidcEntryWithUnreadableSecretLeavesPasswordSignInOn(t *testing.T) {
	for _, k := range []string{"OIDC_ISSUER_URL", "OIDC_CLIENT_ID", "OIDC_CLIENT_SECRET", "OIDC_REDIRECT_URI", "OIDC_SCOPES", "OIDC_ENABLED"} {
		t.Setenv(k, "")
	}
	d := pgtest.OpenEmpty(t)
	enc := testEncryption(t)
	ciphertext, err := enc.Encrypt("s3cret")
	if err != nil {
		t.Fatal(err)
	}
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
		h := &OidcHandler{cfg: &config.Config{}, settings: settings, enc: c.enc, entries: map[string]*oidcContextEntry{}}
		rec := httptest.NewRecorder()
		h.Config(rec, httptest.NewRequest(http.MethodGet, "/auth/oidc/config", nil))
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

func TestDiscordConfigWithUnreadableSecretIsUnconfigured(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	enc := testEncryption(t)
	ciphertext, err := enc.Encrypt("discord-secret")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(context.Background(), `UPDATE settings SET discord_oauth_enabled = true, discord_client_id = '123', discord_client_secret = $1`, ciphertext); err != nil {
		t.Fatal(err)
	}
	settings := store.NewSettingsStore(d)
	resolved := &config.ResolvedConfig{CORSOrigin: "http://127.0.0.1"}
	for name, bad := range unavailableEncryption() {
		got, err := (&DiscordHandler{settings: settings, resolved: resolved, enc: bad}).loadDiscordConfig(context.Background())
		if err != nil || got != nil {
			t.Errorf("%s encryption: config %+v, err %v; want none", name, got, err)
		}
	}
	got, err := (&DiscordHandler{settings: settings, resolved: resolved, enc: enc}).loadDiscordConfig(context.Background())
	if err != nil || got == nil || got.ClientSecret != "discord-secret" {
		t.Fatalf("working encryption: config %+v, err %v", got, err)
	}
}
