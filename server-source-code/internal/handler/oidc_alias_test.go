package handler

import (
	"context"
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/auth/oidc"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/context/hostctxtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

func throughContext(t *testing.T, aliases []string, h http.HandlerFunc) http.Handler {
	t.Helper()
	reg := hostctxtest.Registry(t,
		&hostctx.Entry{ID: "c1", Host: "ctx1.example.test", DatabaseURL: "postgresql://u:p@127.0.0.1:1/one", Aliases: aliases},
		&hostctx.Entry{ID: "c2", Host: "ctx2.example.test", DatabaseURL: "postgresql://u:p@127.0.0.1:1/two"},
	)
	pc := hostctxtest.PoolCache(reg, map[string]*database.DB{"ctx1.example.test": {}, "ctx2.example.test": {}})
	return hostctx.Middleware(reg, pc, nil, nil, nil, "")(h)
}

func ssoRedirectFor(t *testing.T, aliases []string, forwardedHost, target, redirectURI string) string {
	t.Helper()
	got := "unset"
	h := throughContext(t, aliases, func(_ http.ResponseWriter, r *http.Request) {
		got = ssoStartRedirect(r, redirectURI)
	})
	req := httptest.NewRequest(http.MethodGet, target, nil)
	if forwardedHost != "" {
		req.Header.Set("X-Forwarded-Host", forwardedHost)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if got == "unset" {
		if forwardedHost == "" {
			return ssoStartRedirect(req, redirectURI)
		}
		t.Fatalf("request on %q did not reach the handler: %d", forwardedHost, rec.Code)
	}
	return got
}

func TestSSOStartRedirect(t *testing.T) {
	const login = "/api/v1/auth/oidc/login?return_to=%2Fhosts%3Fa%3D1"
	alias := []string{"patch.customer.test"}
	for _, tc := range []struct {
		name        string
		aliases     []string
		host        string
		target      string
		redirectURI string
		want        string
	}{
		{"custom domain to sign-up hostname", alias, "patch.customer.test", login,
			"https://ctx1.example.test/api/v1/auth/oidc/callback", "https://ctx1.example.test" + login},
		{"sign-up hostname to custom domain", alias, "ctx1.example.test", login,
			"https://patch.customer.test/api/v1/auth/oidc/callback", "https://patch.customer.test" + login},
		{"registry spelling of the host is used", alias, "ctx1.example.test", login,
			"https://PATCH.Customer.Test:443/api/v1/auth/oidc/callback", "https://patch.customer.test" + login},
		{"already on the redirect host", alias, "ctx1.example.test", login, "https://ctx1.example.test/api/v1/auth/oidc/callback", ""},
		{"already on the redirect host, other case", alias, "Patch.Customer.Test", login, "https://patch.customer.test/cb", ""},
		{"context without a custom domain", nil, "ctx1.example.test", login, "https://sso.example.test/api/v1/auth/oidc/callback", ""},
		{"context without a custom domain, other context's host", nil, "ctx1.example.test", login, "https://ctx2.example.test/cb", ""},
		{"no context", alias, "", login, "https://ctx1.example.test/cb", ""},
		{"foreign host", alias, "patch.customer.test", login, "https://attacker.example.test/cb", ""},
		{"another context's hostname", alias, "patch.customer.test", login, "https://ctx2.example.test/cb", ""},
		{"hostname as a prefix", alias, "patch.customer.test", login, "https://ctx1.example.test.attacker.test/cb", ""},
		{"hostname as a suffix", alias, "patch.customer.test", login, "https://attacker.test.ctx1.example.test/cb", ""},
		{"hostname in the path", alias, "patch.customer.test", login, "https://attacker.test/ctx1.example.test", ""},
		{"hostname as userinfo", alias, "patch.customer.test", login, "https://ctx1.example.test@attacker.test/cb", ""},
		{"userinfo on our own host", alias, "patch.customer.test", login, "https://user:pw@ctx1.example.test/cb", ""},
		{"hostname in the fragment", alias, "patch.customer.test", login, "https://attacker.test/#@ctx1.example.test", ""},
		{"trailing dot", alias, "patch.customer.test", login, "https://ctx1.example.test./cb", ""},
		{"other port", alias, "patch.customer.test", login, "https://ctx1.example.test:8443/cb", ""},
		{"https port on http", alias, "patch.customer.test", login, "http://ctx1.example.test:443/cb", ""},
		{"other scheme", alias, "patch.customer.test", login, "javascript://ctx1.example.test/%0aalert(1)", ""},
		{"opaque", alias, "patch.customer.test", login, "https:ctx1.example.test", ""},
		{"scheme relative", alias, "patch.customer.test", login, "//ctx1.example.test/cb", ""},
		{"relative", alias, "patch.customer.test", login, "/api/v1/auth/oidc/callback", ""},
		{"empty", alias, "patch.customer.test", login, "", ""},
		{"plain http redirect URI on a plain http request", alias, "patch.customer.test", login,
			"http://ctx1.example.test/api/v1/auth/oidc/callback", "http://ctx1.example.test" + login},
		{"unparseable", alias, "patch.customer.test", login, "https://ctx1.example.test/%zz", ""},
	} {
		if got := ssoRedirectFor(t, tc.aliases, tc.host, tc.target, tc.redirectURI); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestSSOStartRedirectNeverLeavesTheContext(t *testing.T) {
	allowed := map[string]bool{"ctx1.example.test": true, "patch.customer.test": true}
	for _, target := range []string{
		"/api/v1/auth/oidc/login?return_to=https://attacker.test/",
		"/api/v1/auth/oidc/login?return_to=//attacker.test",
		"/api/v1/auth/oidc/login?host=attacker.test&redirect_uri=https://attacker.test/cb",
		"//attacker.test/api/v1/auth/oidc/login",
		"/api/v1/auth/oidc/login/..%2f..%2f@attacker.test",
		"/%5Cattacker.test/login",
	} {
		for _, host := range []string{"patch.customer.test", "attacker.test, patch.customer.test"} {
			got := ssoRedirectFor(t, []string{"patch.customer.test"}, host, target, "https://ctx1.example.test/api/v1/auth/oidc/callback")
			u, err := url.Parse(got)
			if err != nil || u.Scheme != "https" || !allowed[u.Host] || u.User != nil {
				t.Errorf("%s via %s: redirect %q leaves the context", target, host, got)
			}
			if !strings.HasPrefix(got, "https://ctx1.example.test/") {
				t.Errorf("%s via %s: got %q", target, host, got)
			}
		}
	}
}

func oidcHandlerWithRedirect(t *testing.T, redirectURI string) *OidcHandler {
	t.Helper()
	oc := oidc.Config{IssuerURL: "http://127.0.0.1:1", ClientID: "id", ClientSecret: "secret", RedirectURI: redirectURI, Scopes: "openid"}
	client, _ := oidc.NewClient(context.Background(), oc)
	if client == nil {
		t.Fatal("no OIDC client")
	}
	return &OidcHandler{
		cfg: &config.Config{},
		entries: map[string]*oidcContextEntry{"ctx1.example.test": {
			client:          client,
			resolved:        &config.ResolvedOidcConfig{RedirectURI: redirectURI},
			configuredValid: true,
			expiresAt:       time.Now().Add(time.Hour),
		}},
	}
}

func TestOidcLoginOnTheOtherHostnameStartsOnTheRedirectHost(t *testing.T) {
	h := oidcHandlerWithRedirect(t, "https://ctx1.example.test/api/v1/auth/oidc/callback")
	srv := throughContext(t, []string{"patch.customer.test"}, func(w http.ResponseWriter, r *http.Request) {
		h.entries["ctx1.example.test"].identity = hostctx.Identity(r.Context())
		h.Login(w, r)
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/oidc/login?return_to=%2Fhosts", nil)
	req.Header.Set("X-Forwarded-Host", "patch.customer.test")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "https://ctx1.example.test/api/v1/auth/oidc/login?return_to=%2Fhosts" {
		t.Fatalf("got %d Location %q", rec.Code, rec.Header().Get("Location"))
	}
	if len(rec.Result().Cookies()) != 0 {
		t.Fatal("no state cookie may be set on the hostname the callback will not arrive on")
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/auth/oidc/login", nil)
	req.Header.Set("X-Forwarded-Host", "ctx1.example.test")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if loc := rec.Header().Get("Location"); strings.Contains(loc, "customer.test") || strings.Contains(loc, "/auth/oidc/login") {
		t.Fatalf("a login on the redirect host must not be sent elsewhere, got %d Location %q", rec.Code, loc)
	}
}

func TestOidcLoginWithoutACustomDomainIsNotRedirected(t *testing.T) {
	h := oidcHandlerWithRedirect(t, "https://sso-front.example.test/api/v1/auth/oidc/callback")
	srv := throughContext(t, nil, h.Login)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/oidc/login", nil)
	req.Header.Set("X-Forwarded-Host", "ctx1.example.test")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if loc := rec.Header().Get("Location"); strings.Contains(loc, "/auth/oidc/login") {
		t.Fatalf("got %d Location %q", rec.Code, loc)
	}
}

func TestSSOStartRedirectNeverDowngradesToPlainHTTP(t *testing.T) {
	for name, secure := range map[string]func(*http.Request){
		"forwarded as https": func(r *http.Request) { r.Header.Set("X-Forwarded-Proto", "https") },
		"direct TLS":         func(r *http.Request) { r.TLS = &tls.ConnectionState{} },
	} {
		got := "unset"
		h := throughContext(t, []string{"patch.customer.test"}, func(_ http.ResponseWriter, r *http.Request) {
			got = ssoStartRedirect(r, "http://ctx1.example.test/api/v1/auth/oidc/callback")
		})
		req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/oidc/login", nil)
		req.Header.Set("X-Forwarded-Host", "patch.customer.test")
		secure(req)
		h.ServeHTTP(httptest.NewRecorder(), req)
		if got != "" {
			t.Errorf("%s: redirected to %q", name, got)
		}
	}
}

func TestDiscordLoginOnTheOtherHostnameStartsOnTheRedirectHost(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	t.Setenv("AI_ENCRYPTION_KEY", "discord-alias-test-encryption-key-01")
	enc, err := util.NewEncryption()
	if err != nil {
		t.Fatal(err)
	}
	secret, err := enc.Encrypt("discord-secret")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(context.Background(), `UPDATE settings SET discord_oauth_enabled=true, discord_client_id='123', discord_client_secret=$1,
		discord_redirect_uri='https://ctx1.example.test/api/v1/auth/discord/callback'`, secret); err != nil {
		t.Fatal(err)
	}
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	h := &DiscordHandler{
		cfg:          &config.Config{},
		resolved:     &config.ResolvedConfig{CORSOrigin: "http://127.0.0.1"},
		settings:     store.NewSettingsStore(d),
		discordStore: store.NewDiscordSessionStore(&hostctx.RedisResolver{Default: rdb}),
		auth:         (&AuthHandler{cfg: &config.Config{}}).WithLocalAuthPolicy(fixedLocalAuthPolicy{}),
		enc:          enc,
	}
	srv := throughContext(t, []string{"patch.customer.test"}, h.Login)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/discord/login?return_to=%2Fhosts", nil)
	req.Header.Set("X-Forwarded-Host", "patch.customer.test")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "https://ctx1.example.test/api/v1/auth/discord/login?return_to=%2Fhosts" {
		t.Fatalf("got %d Location %q: %s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	if len(rec.Result().Cookies()) != 0 {
		t.Fatal("no state cookie may be set on the hostname the callback will not arrive on")
	}
	if len(mr.Keys()) != 0 {
		t.Fatalf("no sign-in session may be stored before the redirect, have %v", mr.Keys())
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/auth/discord/login", nil)
	req.Header.Set("X-Forwarded-Host", "ctx1.example.test")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	loc, _ := url.Parse(rec.Header().Get("Location"))
	if rec.Code != http.StatusFound || loc == nil || loc.Hostname() == "ctx1.example.test" || loc.Hostname() == "patch.customer.test" || loc.Hostname() == "" {
		t.Fatalf("a login on the redirect host must go to Discord, got %d Location %q", rec.Code, rec.Header().Get("Location"))
	}
	var state bool
	for _, c := range rec.Result().Cookies() {
		state = state || c.Name == "discord_state"
	}
	if !state {
		t.Fatal("the state cookie must be set on the redirect host")
	}
}
