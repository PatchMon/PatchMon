package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func ssoPlanCtx(modules *string) context.Context {
	ctx := context.WithValue(context.Background(), middleware.UserRoleKey, "superadmin")
	return hostctx.WithEntry(ctx, &hostctx.Entry{Host: "free.example", Modules: modules})
}

func selfHostedCtx() context.Context {
	return context.WithValue(context.Background(), middleware.UserRoleKey, "superadmin")
}

func TestCustomSSOChange(t *testing.T) {
	t.Parallel()
	idp, other, text := "https://idp.example", "https://other.example", "Company SSO"
	off := &models.Settings{OidcIssuerURL: &idp}
	on := &models.Settings{OidcEnabled: true, OidcIssuerURL: &idp}
	cases := []struct {
		name          string
		before, after *models.Settings
		want          bool
	}{
		{"switching on", off, on, true},
		{"new provider while on", on, &models.Settings{OidcEnabled: true, OidcIssuerURL: &other}, true},
		{"role sync while on", on, &models.Settings{OidcEnabled: true, OidcIssuerURL: &idp, OidcSyncRoles: true}, true},
		{"switching off", on, off, false},
		{"switching off and clearing", on, &models.Settings{}, false},
		{"new provider while off", off, &models.Settings{OidcIssuerURL: &other}, false},
		{"button text while on", on, &models.Settings{OidcEnabled: true, OidcIssuerURL: &idp, OidcButtonText: &text}, false},
		{"nothing changed", on, on, false},
	}
	for _, c := range cases {
		if got := customSSOChange(c.before, c.after); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestRejectCustomSSOChangeFollowsTheRegistryEntry(t *testing.T) {
	t.Parallel()
	off, on := &models.Settings{}, &models.Settings{OidcEnabled: true}
	core, star, withKey, empty := "core", "*", "core,oidc_sso", ""
	cases := []struct {
		name          string
		ctx           context.Context
		before, after *models.Settings
		want          int
	}{
		{"no registry entry", selfHostedCtx(), off, on, http.StatusOK},
		{"entry without a list", ssoPlanCtx(nil), off, on, http.StatusOK},
		{"empty list", ssoPlanCtx(&empty), off, on, http.StatusOK},
		{"star", ssoPlanCtx(&star), off, on, http.StatusOK},
		{"list with the key", ssoPlanCtx(&withKey), off, on, http.StatusOK},
		{"list without the key", ssoPlanCtx(&core), off, on, http.StatusPaymentRequired},
		{"list without the key, switching off", ssoPlanCtx(&core), on, off, http.StatusOK},
	}
	h := &OidcHandler{}
	for _, c := range cases {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPut, "/auth/oidc/settings", nil).WithContext(c.ctx)
		err := restrictedOidcChange(req, nil, nil, h.lic.RefuseCustomSSO(c.ctx), c.before, c.after)
		rejected := err != nil
		if rejected {
			writeSettingsEditError(rec, err, "")
		}
		if rejected != (c.want != http.StatusOK) || rec.Code != c.want {
			t.Errorf("%s: rejected %v with %d, want %d", c.name, rejected, rec.Code, c.want)
			continue
		}
		if !rejected {
			continue
		}
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body["code"] != "custom_sso_not_in_plan" || body["module"] != "oidc_sso" {
			t.Errorf("%s: body %v", c.name, body)
		}
	}
}

func TestOidcGetSettingsReportsTheCustomSSOLock(t *testing.T) {
	t.Parallel()
	core, star := "core", "*"
	h := &OidcHandler{cfg: &config.Config{}}
	for name, c := range map[string]struct {
		ctx  context.Context
		want bool
	}{
		"no registry entry":    {selfHostedCtx(), false},
		"star":                 {ssoPlanCtx(&star), false},
		"list without the key": {ssoPlanCtx(&core), true},
	} {
		rec := httptest.NewRecorder()
		h.GetSettings(rec, httptest.NewRequest(http.MethodGet, "/auth/oidc/settings", nil).WithContext(c.ctx))
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body["custom_sso_locked"] != c.want {
			t.Errorf("%s: custom_sso_locked %v, want %v", name, body["custom_sso_locked"], c.want)
		}
		if _, ok := body["upgrade_url"]; ok && !c.want {
			t.Errorf("%s: upgrade_url shown", name)
		}
	}
}

func TestOidcSettingsWritesFollowTheCustomSSOPlan(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	settings := store.NewSettingsStore(d)
	oh := &OidcHandler{cfg: &config.Config{}, settings: settings, enc: testEncryption(t)}
	core := "core"
	gated := ssoPlanCtx(&core)

	put := func(ctx context.Context, body string) int {
		rec := httptest.NewRecorder()
		oh.UpdateSettings(rec, httptest.NewRequest(http.MethodPut, "/auth/oidc/settings", strings.NewReader(body)).WithContext(ctx))
		return rec.Code
	}
	state := func() *models.Settings {
		t.Helper()
		s, err := settings.GetFirst(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	issuer := func() string {
		if s := state(); s.OidcIssuerURL != nil {
			return *s.OidcIssuerURL
		}
		return ""
	}

	if got := put(gated, `{"oidc_issuer_url":"https://idp.example","oidc_client_id":"pm","oidc_client_secret":"s"}`); got != http.StatusOK {
		t.Fatalf("saving provider details while off: %d", got)
	}
	if got := put(gated, `{"oidc_enabled":true}`); got != http.StatusPaymentRequired {
		t.Errorf("switching on in a gated context: %d, want 402", got)
	}
	if got := put(gated, `{"oidc_enabled":true,"oidc_issuer_url":"https://idp2.example"}`); got != http.StatusPaymentRequired {
		t.Errorf("switching on with a new provider in a gated context: %d, want 402", got)
	}
	if state().OidcEnabled || issuer() != "https://idp.example" {
		t.Fatalf("a refused write changed the settings: enabled %v issuer %q", state().OidcEnabled, issuer())
	}

	if _, err := d.Exec(context.Background(), `UPDATE settings SET oidc_enabled = true`); err != nil {
		t.Fatal(err)
	}
	if got := put(gated, `{"oidc_issuer_url":"https://idp2.example"}`); got != http.StatusPaymentRequired {
		t.Errorf("repointing an existing provider in a gated context: %d, want 402", got)
	}
	if got := put(gated, `{"oidc_sync_roles":true}`); got != http.StatusPaymentRequired {
		t.Errorf("changing role sync in a gated context: %d, want 402", got)
	}
	if got := put(gated, `{"oidc_button_text":"Company SSO"}`); got != http.StatusOK {
		t.Errorf("button text in a gated context: %d, want 200", got)
	}
	if !state().OidcEnabled || issuer() != "https://idp.example" {
		t.Fatalf("existing sign-in configuration changed: enabled %v issuer %q", state().OidcEnabled, issuer())
	}
	if got := put(gated, `{"oidc_enabled":false}`); got != http.StatusOK {
		t.Errorf("switching off in a gated context: %d, want 200", got)
	}
	if state().OidcEnabled {
		t.Fatal("switching off did not save")
	}

	withKey := "core,oidc_sso"
	if got := put(ssoPlanCtx(&withKey), `{"oidc_enabled":true}`); got != http.StatusOK {
		t.Errorf("switching on with the key in the plan: %d, want 200", got)
	}
	if got := put(selfHostedCtx(), `{"oidc_issuer_url":"https://idp3.example"}`); got != http.StatusOK {
		t.Errorf("repointing without a registry entry: %d, want 200", got)
	}
}

func TestOidcImportFromEnvIsRefusedInARegisteredContext(t *testing.T) {
	t.Setenv("OIDC_CLIENT_ID", "pm-env")
	d := pgtest.OpenEmpty(t)
	settings := store.NewSettingsStore(d)
	oh := &OidcHandler{
		cfg:      &config.Config{OidcEnabled: true, OidcClientID: "pm-env", OidcIssuerURL: "https://env-idp.example"},
		settings: settings,
	}
	importIn := func(ctx context.Context) int {
		rec := httptest.NewRecorder()
		oh.ImportFromEnv(rec, httptest.NewRequest(http.MethodPost, "/auth/oidc/settings/import-from-env", nil).WithContext(ctx))
		return rec.Code
	}
	for _, plan := range []string{"core", "core,oidc_sso"} {
		if got := importIn(ssoPlanCtx(&plan)); got != http.StatusForbidden {
			t.Errorf("import in a context with %s: %d, want 403", plan, got)
		}
	}
	s, err := settings.GetFirst(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if s.OidcEnabled || (s.OidcClientID != nil && *s.OidcClientID != "") {
		t.Fatalf("a refused import changed the settings: enabled %v client %v", s.OidcEnabled, s.OidcClientID)
	}
	if got := importIn(selfHostedCtx()); got != http.StatusOK {
		t.Errorf("import without a registry entry: %d, want 200", got)
	}
}
