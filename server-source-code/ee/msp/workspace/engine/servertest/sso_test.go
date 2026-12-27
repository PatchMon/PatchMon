package servertest

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

const loginPath, ssoSettings = "/api/v1/auth/oidc/login", "/api/v1/auth/oidc/settings"

func TestSSOOfTheServerIsNotAWorkspaces(t *testing.T) {
	idp := newIdentityProvider(t)
	env := map[string]string{"OIDC_ENABLED": "true", "OIDC_ISSUER_URL": idp.URL, "OIDC_CLIENT_ID": "patchmon", "OIDC_CLIENT_SECRET": "oidc-secret",
		"OIDC_REDIRECT_URI": "https://" + proxyName + "/api/v1/auth/oidc/callback", "OIDC_BUTTON_TEXT": "Operator SSO", "OIDC_ENFORCE_HTTPS": "false",
		"OIDC_POST_LOGOUT_URI": "https://" + proxyName + "/bye"}
	inEachContext(t, env, func(t *testing.T, kind string, p *process, v via, token string) {
		theirs, runsServer := kind != "workspace", kind == "plain" || kind == "main"
		page := func(path string) (out struct {
			Enabled          bool
			ButtonText       string
			ConfiguredViaEnv bool              `json:"configured_via_env"`
			ManagedByServer  bool              `json:"managed_by_server"`
			EnvPreview       map[string]string `json:"env_preview"`
		}) {
			t.Helper()
			rec := p.send(v, http.MethodGet, path, token, "")
			if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
				t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
			}
			return out
		}
		if c := page("/api/v1/auth/oidc/config"); c.Enabled != theirs || (c.ButtonText == "Operator SSO") != theirs {
			t.Errorf("sign-in page: %+v", c)
		}
		if s := page(ssoSettings); s.ConfiguredViaEnv != runsServer || (len(s.EnvPreview) != 0) != runsServer || s.ManagedByServer != (theirs && !runsServer) {
			t.Errorf("settings page: %+v", s)
		}
		rec := p.send(v, http.MethodGet, loginPath, "", "")
		if atProvider := strings.HasPrefix(rec.Header().Get("Location"), idp.URL+"/authorize"); atProvider != theirs || !theirs && rec.Code != http.StatusBadRequest {
			t.Errorf("sign in: %d %s", rec.Code, rec.Header().Get("Location"))
		}
		rec = p.send(v, http.MethodGet, "/api/v1/auth/oidc/logout", token, "")
		if to := rec.Header().Get("Location"); (to == "https://"+acme+"/login") == theirs || strings.Contains(to, proxyName) != theirs {
			t.Errorf("sign out leads to %s", to)
		}
		rec = p.send(v, http.MethodPost, ssoSettings+"/import-from-env", token, "")
		want := http.StatusForbidden
		if runsServer {
			want = http.StatusOK
		}
		if saved := p.count(addressOf(v), `settings WHERE oidc_client_id = 'patchmon'`) == 1; rec.Code != want || saved != (want == http.StatusOK) {
			t.Errorf("import: %d %s", rec.Code, rec.Body)
		}

		p.reload(map[string]string{"OIDC_DISABLE_LOCAL_AUTH": "true"})
		if kind == "workspace" && p.count(acme, `settings WHERE oidc_client_secret IS NOT NULL OR oidc_issuer_url IS NOT NULL OR oidc_enabled`) != 0 {
			t.Error("the server's SSO settings are in the workspace")
		}
		p = p.again(kind)
		if _, code := p.signIn(v, "admin", password(addressOf(v))); (code == http.StatusForbidden) != theirs || !theirs && code != http.StatusOK {
			t.Errorf("password sign-in while the server allows only SSO: %d", code)
		}
	})
}

// again is a new process on the same databases.
func (p *process) again(kind string) *process {
	i := slices.IndexFunc(kindsOfContext, func(k kindOfContext) bool { return k.name == kind })
	return kindsOfContext[i].started(p.install)
}

func sealed(t *testing.T, secret string) string {
	t.Helper()
	enc, err := util.NewEncryption()
	if err != nil {
		t.Fatal(err)
	}
	out, err := enc.Encrypt(secret)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestAnOwnProviderOnAPrivateAddress(t *testing.T) {
	idp := newIdentityProvider(t)
	inEachContext(t, map[string]string{"OUTBOUND_BLOCK_PRIVATE_ADDRESSES": "false"}, func(t *testing.T, kind string, p *process, v via, _ string) {
		p.exec(addressOf(v), `UPDATE settings SET oidc_enabled = true, oidc_issuer_url = $1, oidc_client_id = 'own', oidc_client_secret = $2, oidc_enforce_https = false`, idp.URL, sealed(t, "own-secret"))
		p = p.again(kind)
		rec := p.send(v, http.MethodGet, loginPath, "", "")
		to, err := url.Parse(rec.Header().Get("Location"))
		if err != nil {
			t.Fatal(err)
		}
		if kind == "workspace" {
			if rec.Code != http.StatusServiceUnavailable {
				t.Errorf("a workspace reached a private provider: %d %s", rec.Code, to)
			}
		} else if rec.Code != http.StatusFound || !strings.HasPrefix(to.String(), idp.URL+"/authorize") || to.Query().Get("client_id") != "own" {
			t.Errorf("sign in: %d %s", rec.Code, to)
		}
	})
}

func TestDiscordLeadsBackToTheWorkspace(t *testing.T) {
	inEachContext(t, nil, func(t *testing.T, kind string, p *process, v via, _ string) {
		p.exec(addressOf(v), `UPDATE settings SET discord_oauth_enabled = true, discord_client_id = 'own', discord_client_secret = $1, discord_redirect_uri = NULL`, sealed(t, "own-secret"))
		rec := p.send(v, http.MethodGet, "/api/v1/auth/discord/login", "", "")
		to, err := url.Parse(rec.Header().Get("Location"))
		if err != nil {
			t.Fatal(err)
		}
		back := to.Query().Get("redirect_uri")
		if rec.Code != http.StatusFound || !strings.HasSuffix(back, "/api/v1/auth/discord/callback") || (back == "https://"+acme+"/api/v1/auth/discord/callback") != (kind == "workspace") {
			t.Errorf("%d, back to %q", rec.Code, back)
		}
	})
}

func TestAWorkspaceDoesNotLearnMainsOrigins(t *testing.T) {
	p := newInstall(t).start(true)
	for v, own := range map[via]string{byProxy: proxyName, inAcme: acme} {
		token := p.token(v)
		for _, address := range []string{proxyName, acme} {
			p.exec(addressOf(v), `UPDATE settings SET server_url = $1`, "https://"+address)
			rec := p.send(v, http.MethodGet, "/api/v1/settings/server-url/cors-check", token, "")
			if strings.Contains(rec.Body.String(), `"allowed":true`) != (address == own) {
				t.Errorf("at %s: %s", own, rec.Body)
			}
		}
	}
}
