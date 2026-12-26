package server

import (
	"net/http"
	"strings"
	"testing"
)

func TestSSOSettingsFromTheEnvironmentAreForSelfHostedServers(t *testing.T) {
	const page = "/api/v1/auth/oidc/settings"
	for name, c := range map[string]struct {
		adminMode string
		contexts  bool
		code      int
	}{
		"self-hosted":      {"", false, http.StatusOK},
		"managed":          {"on", true, http.StatusForbidden},
		"several contexts": {"", true, http.StatusForbidden},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("ADMIN_MODE", c.adminMode)
			r := newSignInRig(t, signInRigOptions{contexts: c.contexts, link: "off"})
			_, boss := r.signedIn(account{name: "boss", role: "superadmin"})
			shown := boss.do(http.MethodGet, page, nil).Body.String()
			if visible := c.code == http.StatusOK; strings.Contains(shown, `"configured_via_env":true`) != visible || strings.Contains(shown, r.idp.srv.URL) != visible {
				t.Errorf("settings page: %s", shown)
			}
			if managed := c.code != http.StatusOK; strings.Contains(shown, `"managed_by_server":true`) != managed || strings.Contains(shown, `"managed_server":true`) != managed {
				t.Errorf("settings page: %s", shown)
			}
			rec := boss.do(http.MethodPost, page+"/import-from-env", nil)
			if rec.Code != c.code {
				t.Errorf("import: %d %s", rec.Code, rec.Body)
			}
			if got := r.value(`SELECT oidc_issuer_url FROM settings`); (got == r.idp.srv.URL) != (c.code == http.StatusOK) {
				t.Errorf("stored issuer %q", got)
			}
			for _, k := range []string{"OIDC_ENABLED", "OIDC_ISSUER_URL", "OIDC_CLIENT_ID", "OIDC_CLIENT_SECRET", "OIDC_REDIRECT_URI", "OIDC_SCOPES"} {
				t.Setenv(k, "")
			}
			if shown := boss.do(http.MethodGet, page, nil).Body.String(); !strings.Contains(shown, `"managed_by_server":false`) {
				t.Errorf("without OIDC variables: %s", shown)
			}
		})
	}
}
