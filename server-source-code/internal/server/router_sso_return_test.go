package server

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

const consentPath = "/oauth/authorize?client_id=test&state=abc&scope=hosts%3Aread"

type fakeIdP struct {
	srv   *httptest.Server
	key   *rsa.PrivateKey
	mu    sync.Mutex
	nonce string
	sub   string
	email string

	groups     []string
	unverified bool
}

func newFakeIdP(t *testing.T) *fakeIdP {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeIdP{key: key, sub: "sub-" + uuid.NewString()[:8], email: uuid.NewString()[:8] + "@sso.example"}
	mux := http.NewServeMux()
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	writeJSON := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		u := f.srv.URL
		writeJSON(w, map[string]any{"issuer": u, "authorization_endpoint": u + "/authorize", "token_endpoint": u + "/token", "jwks_uri": u + "/jwks", "userinfo_endpoint": u + "/userinfo", "id_token_signing_alg_values_supported": []string{"RS256"}})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, _ *http.Request) {
		enc := base64.RawURLEncoding
		writeJSON(w, map[string]any{"keys": []map[string]string{{"kty": "RSA", "kid": "k1", "use": "sig", "alg": "RS256", "n": enc.EncodeToString(key.N.Bytes()), "e": enc.EncodeToString(big.NewInt(int64(key.E)).Bytes())}}})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, _ *http.Request) {
		f.mu.Lock()
		nonce := f.nonce
		f.mu.Unlock()
		tok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{"iss": f.srv.URL, "sub": f.sub, "aud": "patchmon", "exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix(), "nonce": nonce, "email": f.email, "email_verified": !f.unverified, "groups": f.groups})
		tok.Header["kid"] = "k1"
		signed, err := tok.SignedString(key)
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		writeJSON(w, map[string]any{"access_token": "at", "token_type": "Bearer", "expires_in": 3600, "id_token": signed})
	})
	mux.HandleFunc("/userinfo", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, map[string]any{"sub": f.sub, "email": f.email, "email_verified": !f.unverified, "groups": f.groups})
	})
	return f
}

func oidcRouter(t *testing.T) (*mcpRouter, *fakeIdP) {
	t.Helper()
	idp := newFakeIdP(t)
	m := newMCPRouter(t, true,
		"OIDC_ENABLED", "true",
		"OIDC_ISSUER_URL", idp.srv.URL,
		"OIDC_CLIENT_ID", "patchmon",
		"OIDC_CLIENT_SECRET", "oidc-secret",
		"OIDC_REDIRECT_URI", "http://example.com/api/v1/auth/oidc/callback",
		"OIDC_ENFORCE_HTTPS", "false",
	)
	issuer := idp.srv.URL
	u := &models.User{ID: uuid.NewString(), Username: "sso" + uuid.NewString()[:8], Email: idp.email, Role: "user", IsActive: true, OidcSub: &idp.sub, OidcProvider: &issuer}
	if err := store.NewUsersStore(m.d).Create(context.Background(), u); err != nil {
		t.Fatal(err)
	}
	return m, idp
}

func (m *mcpRouter) oidcFlow(t *testing.T, idp *fakeIdP, returnTo string) string {
	t.Helper()
	start := "/api/v1/auth/oidc/login"
	if returnTo != "" {
		start += "?return_to=" + url.QueryEscape(returnTo)
	}
	out := m.do("GET", start, "", "", nil)
	if out.Code != http.StatusFound {
		t.Fatalf("login start: %d %s", out.Code, out.Body.String())
	}
	authURL, err := url.Parse(out.Header().Get("Location"))
	if err != nil || !strings.HasPrefix(authURL.String(), idp.srv.URL+"/authorize") {
		t.Fatalf("not sent to the IdP: %s", out.Header().Get("Location"))
	}
	if strings.Contains(authURL.String(), "oauth%2Fauthorize") || strings.Contains(authURL.String(), "return_to") {
		t.Fatal("return_to leaked to the IdP")
	}
	state := authURL.Query().Get("state")
	idp.mu.Lock()
	idp.nonce = authURL.Query().Get("nonce")
	idp.mu.Unlock()
	var cookie *http.Cookie
	for _, c := range out.Result().Cookies() {
		if c.Name == "oidc_state" {
			cookie = c
		}
	}
	if cookie == nil || cookie.Value != state || !cookie.HttpOnly {
		t.Fatal("no HttpOnly oidc_state cookie bound to the state")
	}
	if strings.Contains(cookie.Value, "oauth") {
		t.Fatal("return_to carried in the cookie value")
	}
	req := httptest.NewRequest("GET", "/api/v1/auth/oidc/callback?code=c1&state="+url.QueryEscape(state), nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	m.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusFound {
		t.Fatalf("callback: %d %s", rec.Code, rec.Body.String())
	}
	hasToken := false
	for _, c := range rec.Result().Cookies() {
		if c.Name == "token" && c.Value != "" {
			hasToken = true
		}
	}
	if !hasToken {
		t.Fatalf("callback did not sign in: %s", rec.Header().Get("Location"))
	}
	return rec.Header().Get("Location")
}

func TestOIDCReturnToRoundTrip(t *testing.T) {
	m, idp := oidcRouter(t)
	if loc := m.oidcFlow(t, idp, consentPath); loc != consentPath {
		t.Fatalf("accepted return_to: landed on %q", loc)
	}
	if loc := m.oidcFlow(t, idp, ""); loc != "/?oidc=success" {
		t.Fatalf("no return_to: landed on %q", loc)
	}
	for _, bad := range []string{
		"https://evil.example/oauth/authorize?x=1",
		"//evil.example/oauth/authorize?x=1",
		"/oauth/authorize",
		"/dashboard",
		`/oauth/authorize?x=1\@evil`,
		"/oauth/authorize?x=1\r\nSet-Cookie: a=b",
		"/oauth/authorize?x=\x7f",
	} {
		if loc := m.oidcFlow(t, idp, bad); loc != "/?oidc=success" {
			t.Fatalf("rejected return_to %q: landed on %q", bad, loc)
		}
	}
}

func TestOIDCCallbackIgnoresReturnToOnTheCallback(t *testing.T) {
	m, idp := oidcRouter(t)
	out := m.do("GET", "/api/v1/auth/oidc/login", "", "", nil)
	authURL, _ := url.Parse(out.Header().Get("Location"))
	state := authURL.Query().Get("state")
	idp.mu.Lock()
	idp.nonce = authURL.Query().Get("nonce")
	idp.mu.Unlock()
	req := httptest.NewRequest("GET", "/api/v1/auth/oidc/callback?code=c1&state="+url.QueryEscape(state)+"&return_to="+url.QueryEscape(consentPath), nil)
	req.AddCookie(&http.Cookie{Name: "oidc_state", Value: state})
	rec := httptest.NewRecorder()
	m.h.ServeHTTP(rec, req)
	if loc := rec.Header().Get("Location"); loc != "/?oidc=success" {
		t.Fatalf("callback honoured a query return_to: %q", loc)
	}
}

func TestDiscordLoginStoresOnlySafeReturnTo(t *testing.T) {
	m := newMCPRouter(t, true)
	enc, err := util.NewEncryption()
	if err != nil {
		t.Fatal(err)
	}
	secret, err := enc.Encrypt("discord-secret")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.d.Exec(context.Background(), `UPDATE settings SET discord_oauth_enabled=true, discord_client_id='123', discord_client_secret=$1`, secret); err != nil {
		t.Fatal(err)
	}
	sessions := store.NewDiscordSessionStore(&hostctx.RedisResolver{Default: m.rdb})
	for returnTo, want := range map[string]string{consentPath: consentPath, "https://evil.example/oauth/authorize?x": "", "/oauth/authorize?a\\b": "", "": ""} {
		path := "/api/v1/auth/discord/login"
		if returnTo != "" {
			path += "?return_to=" + url.QueryEscape(returnTo)
		}
		out := m.do("GET", path, "", "", nil)
		if out.Code != http.StatusFound {
			t.Fatalf("discord login: %d %s", out.Code, out.Body.String())
		}
		loc, _ := url.Parse(out.Header().Get("Location"))
		if strings.Contains(loc.String(), "return_to") {
			t.Fatal("return_to leaked to Discord")
		}
		state := loc.Query().Get("state")
		var cookie string
		for _, c := range out.Result().Cookies() {
			if c.Name == "discord_state" {
				cookie = c.Value
			}
		}
		if cookie != state {
			t.Fatal("discord_state cookie not bound to the state")
		}
		data, err := sessions.GetAndDelete(context.Background(), state)
		if err != nil || data == nil {
			t.Fatalf("no server-side state: %v", err)
		}
		if data.ReturnTo != want {
			t.Fatalf("return_to %q stored as %q", returnTo, data.ReturnTo)
		}
	}
}
