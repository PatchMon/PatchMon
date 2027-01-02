// SPDX-License-Identifier: LicenseRef-PatchMon-Enterprise

package config

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
)

// setOidc gives every OIDC_* field of c a value that is not its default.
func setOidc(c *Config) (names []string) {
	v := reflect.ValueOf(c).Elem()
	for i := range v.NumField() {
		name := v.Type().Field(i).Name
		if !strings.HasPrefix(name, "Oidc") {
			continue
		}
		names = append(names, name)
		switch f := v.Field(i); f.Kind() {
		case reflect.String:
			f.SetString("operator-" + name)
		case reflect.Bool:
			f.SetBool(name != "OidcEnforceHTTPS")
		case reflect.Int:
			f.SetInt(77)
		}
	}
	return names
}

func TestAWorkspaceTakesNoSignInSetting(t *testing.T) {
	const origin = "https://acme.example.test"
	set, unset := &Config{CORSOrigin: "https://operator.example.test"}, &Config{}
	names := setOidc(set)
	if len(names) < 20 {
		t.Fatalf("only %v", names)
	}
	a, b := reflect.ValueOf(set.ForWorkspace(origin)).Elem(), reflect.ValueOf(unset.ForWorkspace(origin)).Elem()
	for _, name := range append(names, "CORSOrigin") {
		if name == "OidcSessionTTL" {
			continue
		}
		if x, y := a.FieldByName(name).Interface(), b.FieldByName(name).Interface(); x != y {
			t.Errorf("%s: %v", name, x)
		}
	}
	if set.OidcIssuerURL == "" || set.workspace {
		t.Error("the server's own settings changed")
	}
}

func TestAWorkspaceResolvesItsOwnSettings(t *testing.T) {
	for k, v := range map[string]string{"TZ": "Asia/Tokyo", "TIMEZONE": "Asia/Seoul", "OIDC_ENABLED": "true", "OIDC_ISSUER_URL": "https://operator.example.test", "OIDC_CLIENT_ID": "operator", "OIDC_CLIENT_SECRET": "operator", "OIDC_REDIRECT_URI": "https://operator.example.test/cb"} {
		t.Setenv(k, v)
	}
	cfg := &Config{CORSOrigin: "https://operator.example.test", Timezone: "Asia/Tokyo"}
	setOidc(cfg)
	own, id := "https://idp.acme.example.test", "own"
	settings := func(context.Context) (*models.Settings, error) {
		return &models.Settings{OidcEnabled: true, OidcIssuerURL: &own, OidcClientID: &id}, nil
	}
	if r, _ := ResolveOidcConfig(context.Background(), cfg, settings); !r.ConfiguredViaEnv || r.IssuerURL != "operator-OidcIssuerURL" || !r.DisableLocalAuth || len(EnvPreview(cfg)) == 0 {
		t.Errorf("the server itself: %+v", r)
	}
	paris := "Europe/Paris"
	zones := func(c *Config) [3]string {
		return [3]string{ResolveTimezone(nil, c), ResolveTimezone(&paris, c), ResolveConfig(context.Background(), c, &models.Settings{Timezone: &paris}).Timezone}
	}
	if got := zones(cfg); got != [3]string{"Asia/Tokyo", "Asia/Tokyo", "Asia/Tokyo"} {
		t.Errorf("time zones of the server: %v", got)
	}
	cfg = cfg.ForWorkspace("https://acme.example.test")
	if got := zones(cfg); got != [3]string{"UTC", paris, paris} {
		t.Errorf("time zones of a workspace: %v", got)
	}
	r, _ := ResolveOidcConfig(context.Background(), cfg, settings)
	if r.ConfiguredViaEnv || r.IssuerURL != own || r.ClientID != id || r.DisableLocalAuth || r.RedirectURI != "https://acme.example.test/api/v1/auth/oidc/callback" {
		t.Errorf("a workspace: %+v", r)
	}
	if ConfiguredViaEnv(cfg) || len(EnvPreview(cfg)) != 0 {
		t.Errorf("the page still offers them: %v", EnvPreview(cfg))
	}
}
