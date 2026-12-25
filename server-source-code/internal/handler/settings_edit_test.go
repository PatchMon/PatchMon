package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestASettingsSaveNeverRestoresOlderSignInSettings(t *testing.T) {
	t.Setenv("OIDC_CLIENT_ID", "pm-env")
	ctx := context.Background()
	d := pgtest.OpenEmpty(t)
	settings, enc := store.NewSettingsStore(d), testEncryption(t)
	exec := func(sql string) {
		t.Helper()
		if _, err := d.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	const older = `UPDATE settings SET discord_oauth_enabled = true, discord_client_id = 'old', oidc_enabled = true, oidc_issuer_url = 'https://old.example', oidc_client_id = 'pm-env', default_user_role = 'admin', signup_enabled = true`
	const newer = `UPDATE settings SET discord_oauth_enabled = false, discord_client_id = 'new', oidc_enabled = false, oidc_issuer_url = 'https://new.example', default_user_role = 'readonly', signup_enabled = false`
	sh := &SettingsHandler{settings: settings, enc: enc}
	env := func(key string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			rc := chi.NewRouteContext()
			rc.URLParams.Add("key", key)
			sh.UpdateEnvironmentConfig(w, r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rc)))
		}
	}
	importCfg := &config.Config{OidcEnabled: true, OidcIssuerURL: "https://old.example", OidcClientID: "pm-env", OidcEnforceHTTPS: true}
	mh := NewMetricsHandler(settings, nil, &config.Config{})
	for _, tc := range []struct {
		name, body string
		h          http.HandlerFunc
		want       int
	}{
		{"discord", `{"discord_button_text":"x"}`, (&DiscordHandler{settings: settings, enc: enc}).UpdateSettings, 200},
		{"discord, stale form", `{"discord_button_text":"x","discord_client_id":"old"}`, (&DiscordHandler{settings: settings, enc: enc}).UpdateSettings, 403},
		{"oidc", `{"oidc_button_text":"x"}`, (&OidcHandler{cfg: &config.Config{}, settings: settings, enc: enc}).UpdateSettings, 200},
		{"oidc, stale form", `{"oidc_issuer_url":"https://old.example"}`, (&OidcHandler{cfg: &config.Config{}, settings: settings, enc: enc}).UpdateSettings, 403},
		{"oidc import", ``, (&OidcHandler{cfg: importCfg, settings: settings, enc: enc}).ImportFromEnv, 403},
		{"default role, sent again", `{"value":"admin"}`, env("DEFAULT_USER_ROLE"), 403},
		{"another environment setting", `{"value":"debug"}`, env("LOG_LEVEL"), 200},
		{"settings", `{"update_interval":45}`, sh.Update, 200},
		{"logo reset", `{"logoType":"dark"}`, sh.ResetLogo, 200},
		{"logo upload", `{"logoType":"dark","fileName":"l.png","fileContent":"iVBORw0KGgo="}`, sh.UploadLogo, 200},
		{"ai", `{"ai_enabled":true}`, (&AIHandler{settings: settings, enc: enc}).UpdateSettings, 200},
		{"metrics", `{"metrics_enabled":false}`, mh.Update, 200},
		{"metrics id", ``, mh.RegenerateID, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			exec(older)
			tx, err := d.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(ctx) }()
			if _, err := tx.Exec(ctx, newer); err != nil {
				t.Fatal(err)
			}
			rec := httptest.NewRecorder()
			done := make(chan struct{})
			go func() {
				defer close(done)
				req := httptest.NewRequest(http.MethodPut, "/", strings.NewReader(tc.body))
				tc.h(rec, req.WithContext(context.WithValue(req.Context(), middleware.UserRoleKey, "admin")))
			}()
			waiting := 0
			for deadline := time.Now().Add(10 * time.Second); waiting == 0; time.Sleep(5 * time.Millisecond) {
				if err := d.RawQueryRow(ctx, `SELECT COUNT(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock' AND query LIKE '%Settings%'`).Scan(&waiting); err != nil || time.Now().After(deadline) {
					t.Fatalf("the save never waited for the settings row: %v", err)
				}
			}
			if err := tx.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			<-done
			if rec.Code != tc.want {
				t.Fatalf("%d %s", rec.Code, rec.Body)
			}
			s, err := settings.GetFirst(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if s.DiscordOAuthEnabled || strVal(s.DiscordClientID, "") != "new" || s.OidcEnabled || strVal(s.OidcIssuerURL, "") != "https://new.example" || s.DefaultUserRole != "readonly" || s.SignupEnabled {
				t.Errorf("older settings came back: %+v", s)
			}
		})
	}
}

func TestSettingsAreReadAfterTheRequestBody(t *testing.T) {
	ctx := context.Background()
	d := pgtest.OpenEmpty(t)
	settings := store.NewSettingsStore(d)
	h := &DiscordHandler{settings: settings, enc: testEncryption(t)}
	set := func(id string) {
		t.Helper()
		if _, err := d.Exec(ctx, `UPDATE settings SET discord_client_id = $1`, id); err != nil {
			t.Fatal(err)
		}
	}
	set("old")
	body := &bodyAfter{Reader: strings.NewReader(`{"discord_button_text":"x"}`), before: func() { set("new") }}
	req := httptest.NewRequest(http.MethodPut, "/", body)
	rec := httptest.NewRecorder()
	h.UpdateSettings(rec, req.WithContext(context.WithValue(ctx, middleware.UserRoleKey, "admin")))
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if rec.Code != http.StatusOK || out["discord_client_id"] != "new" {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
}

// bodyAfter runs before when the handler starts reading the body.
type bodyAfter struct {
	*strings.Reader
	before func()
}

func (b *bodyAfter) Read(p []byte) (int, error) {
	if b.before != nil {
		b.before()
		b.before = nil
	}
	return b.Reader.Read(p)
}

func TestAnEmptyValueClearsASettingAndAnAbsentOneKeepsIt(t *testing.T) {
	ctx := context.Background()
	d := pgtest.OpenEmpty(t)
	settings, enc := store.NewSettingsStore(d), testEncryption(t)
	sh := &SettingsHandler{settings: settings, enc: enc}
	dh := &DiscordHandler{settings: settings, enc: enc}
	oh := &OidcHandler{cfg: &config.Config{}, settings: settings, enc: enc}
	for _, tc := range []struct {
		field, camel, text string
		h                  http.HandlerFunc
	}{
		{"oidc_superadmin_group", "oidcSuperadminGroup", "oidc_button_text", oh.UpdateSettings},
		{"oidc_admin_group", "oidcAdminGroup", "oidc_button_text", oh.UpdateSettings},
		{"oidc_host_manager_group", "oidcHostManagerGroup", "oidc_button_text", oh.UpdateSettings},
		{"oidc_readonly_group", "oidcReadonlyGroup", "oidc_button_text", oh.UpdateSettings},
		{"oidc_user_group", "oidcUserGroup", "oidc_button_text", oh.UpdateSettings},
		{"discord_client_id", "discordClientId", "discord_button_text", dh.UpdateSettings},
		{"discord_redirect_uri", "discordRedirectUri", "discord_button_text", dh.UpdateSettings},
		{"discord_client_id", "discordClientId", "discord_button_text", sh.Update},
		{"discord_redirect_uri", "discordRedirectUri", "discord_button_text", sh.Update},
	} {
		put := func(role, body string) (int, map[string]any) {
			req := httptest.NewRequest(http.MethodPut, "/", strings.NewReader(body))
			rec := httptest.NewRecorder()
			tc.h(rec, req.WithContext(context.WithValue(req.Context(), middleware.UserRoleKey, role)))
			var out map[string]any
			_ = json.Unmarshal(rec.Body.Bytes(), &out)
			return rec.Code, out
		}
		stored := func() string {
			t.Helper()
			var v *string
			if err := d.RawQueryRow(ctx, `SELECT `+tc.field+` FROM settings`).Scan(&v); err != nil {
				t.Fatal(err)
			}
			return strVal(v, "(none)")
		}
		for _, key := range []string{tc.field, tc.camel} {
			if code, _ := put("superadmin", `{"`+tc.field+`":"value"}`); code != http.StatusOK || stored() != "value" {
				t.Fatalf("%s: set: %d %s", key, code, stored())
			}
			for _, body := range []string{`{"` + tc.text + `":"x"}`, `{"` + tc.text + `":"x","` + key + `":null}`} {
				if code, _ := put("superadmin", body); code != http.StatusOK || stored() != "value" {
					t.Errorf("%s: %s changed it: %d %s", key, body, code, stored())
				}
			}
			if code, _ := put("admin", `{"`+key+`":""}`); code != http.StatusForbidden || stored() != "value" {
				t.Errorf("%s: cleared without the permission: %d %s", key, code, stored())
			}
			code, out := put("superadmin", `{"`+key+`":""}`)
			if shown, ok := out[tc.field]; code != http.StatusOK || !ok || shown != nil || stored() != "(none)" {
				t.Errorf("%s: %d, answered %v, stored %s", key, code, shown, stored())
			}
		}
	}
}
