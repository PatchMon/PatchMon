package handler

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

type fakeDiscordAPI struct{ email, id string }

func (rt fakeDiscordAPI) RoundTrip(r *http.Request) (*http.Response, error) {
	var body string
	switch {
	case r.URL.Host == "discord.com" && strings.HasSuffix(r.URL.Path, "/oauth2/token"):
		body = `{"access_token":"at","token_type":"Bearer","expires_in":3600}`
	case r.URL.Host == "discord.com" && strings.HasSuffix(r.URL.Path, "/users/@me"):
		b, _ := json.Marshal(map[string]any{"id": rt.id, "username": "d" + rt.id, "email": rt.email, "verified": true})
		body = string(b)
	default:
		return nil, io.EOF
	}
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

func (f *portalFixture) discordHandler(t *testing.T) *DiscordHandler {
	t.Helper()
	t.Setenv("AI_ENCRYPTION_KEY", strings.Repeat("ab", 32))
	enc, err := util.NewEncryption()
	if err != nil {
		t.Fatal(err)
	}
	secret, err := enc.Encrypt("client-secret")
	if err != nil {
		t.Fatal(err)
	}
	f.exec(`UPDATE settings SET discord_oauth_enabled = true, discord_client_id = 'cid', discord_client_secret = $1, discord_redirect_uri = 'https://acme.example.test/api/v1/auth/discord/callback', signup_enabled = false`, secret)
	rdb := redis.NewClient(&redis.Options{Addr: f.mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	return &DiscordHandler{cfg: &config.Config{}, resolved: &config.ResolvedConfig{CORSOrigin: "https://acme.example.test"}, settings: store.NewSettingsStore(f.d),
		users: f.users, discordStore: store.NewDiscordSessionStore(&hostctx.RedisResolver{Default: rdb}), dashboardPrefs: store.NewDashboardPreferencesStore(f.d), auth: f.auth, enc: enc}
}

func (f *portalFixture) discordSignIn(t *testing.T, h *DiscordHandler, discordID, email string) *httptest.ResponseRecorder {
	t.Helper()
	old := http.DefaultTransport
	http.DefaultTransport = fakeDiscordAPI{email: email, id: discordID}
	defer func() { http.DefaultTransport = old }()
	state := "state-" + uuid.NewString()
	if err := h.discordStore.Store(f.ctx, state, &store.DiscordSessionData{CodeVerifier: "v", State: state, Mode: "login"}, time.Minute); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/discord/callback?code=c&state="+state, nil).WithContext(f.ctx)
	req.AddCookie(&http.Cookie{Name: "discord_state", Value: state})
	rec := httptest.NewRecorder()
	h.Callback(rec, req)
	return rec
}

func TestDiscordAutoAdoptionLeavesOtherSignInsAlone(t *testing.T) {
	f := newPortalFixture(t)
	h := f.discordHandler(t)
	oidcUser := f.create("oidconly", "oidconly@example.test", false, false, true)
	f.exec(`UPDATE users SET oidc_sub = 'idp|oi', oidc_provider = 'https://idp.example.test' WHERE id = $1`, oidcUser.ID)
	if rec := f.discordSignIn(t, h, "1003", "oidconly@example.test"); hasCookie(rec, "token") || f.reload(oidcUser.ID).DiscordID != nil {
		t.Fatalf("OIDC-bound account adopted by Discord: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	portal := f.create("portalonly", "portalonly@example.test", false, false, true)
	f.bind(portal, portalSub("900", "portalonly@example.test"))
	if rec := f.discordSignIn(t, h, "1001", "portalonly@example.test"); hasCookie(rec, "token") || f.reload(portal.ID).DiscordID != nil {
		t.Fatalf("portal-bound account adopted by Discord: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	plain := f.create("plain", "plain@example.test", false, false, true)
	if rec := f.discordSignIn(t, h, "1002", "plain@example.test"); f.reload(plain.ID).DiscordID == nil {
		t.Fatalf("plain account not adopted: %d %s", rec.Code, rec.Header().Get("Location"))
	}
}

func TestEmailAdoptionWritesRefuseAnyOtherBindingOrCredential(t *testing.T) {
	f := newPortalFixture(t)
	oidcBound := f.create("oidcb", "oidcb@example.test", false, false, true)
	f.exec(`UPDATE users SET oidc_sub = 'idp|ob', oidc_provider = 'https://idp.example.test' WHERE id = $1`, oidcBound.ID)
	discordBound := f.create("discordb", "discordb@example.test", false, false, true)
	f.exec(`UPDATE users SET discord_id = '3001' WHERE id = $1`, discordBound.ID)
	withPassword := f.create("pwd", "pwd@example.test", true, false, true)
	withTfa := f.create("tfa", "tfa@example.test", false, true, true)
	portal := f.create("portalb", "portalb@example.test", false, false, true)
	f.bind(portal, portalSub("980", "portalb@example.test"))

	for _, u := range []*models.User{oidcBound, withPassword, withTfa, portal} {
		if ok, err := f.users.AdoptDiscordByEmail(f.ctx, u.ID, "d-"+u.Username, u.Username, nil); ok || err != nil {
			t.Errorf("Discord adopted %s: %v %v", u.Username, ok, err)
		}
	}
	for _, u := range []*models.User{discordBound, withPassword, withTfa, portal} {
		if ok, err := f.users.LinkOidcByEmail(f.ctx, u.ID, "idp|"+u.Username, testIssuer, nil); ok || err != nil {
			t.Errorf("OIDC email link on %s: %v %v", u.Username, ok, err)
		}
	}
	plain := f.create("plainx", "plainx@example.test", false, false, true)
	if ok, err := f.users.LinkOidcByEmail(f.ctx, plain.ID, "idp|plainx", testIssuer, nil); !ok || err != nil {
		t.Fatalf("plain account: %v %v", ok, err)
	}
}

func TestPortalRelinkWindowNeedsTheExactEmail(t *testing.T) {
	f := newPortalFixture(t)
	u := f.create("jurgen", "jürgen@example.test", false, false, true)
	f.bind(u, portalSub("990", "jürgen@example.test"))
	if _, err := f.users.ClearPortalLinkRevoking(f.ctx, u.ID, store.AccessRevocation{}); err != nil {
		t.Fatal(err)
	}
	f.exec(`UPDATE users SET email = 'JÜRGEN@example.test' WHERE id = $1`, u.ID)
	if ok, err := f.users.LinkPortalWithoutCredential(f.ctx, u.ID, portalSub("991", "x"), nil); ok || err != nil {
		t.Fatalf("relink after a case change of the email: %v %v", ok, err)
	}
	if ok, err := f.users.LinkPortalIfUnlinked(f.ctx, u.ID, portalSub("992", "x"), nil); ok || err != nil {
		t.Fatalf("confirmed relink after a case change of the email: %v %v", ok, err)
	}
}

func TestPortalEmailMatchWaitsOutAnOIDCRelinkWindow(t *testing.T) {
	f := newPortalFixture(t)
	u := f.create("kim", "kim@example.test", false, false, true)
	f.exec(`UPDATE users SET oidc_relink_allowed_until = (NOW() AT TIME ZONE 'UTC') + interval '1 hour', oidc_relink_email = email WHERE id = $1`, u.ID)
	sub := portalSub("995", "kim@example.test")
	if rec := f.handoff(f.claims(sub, "kim@example.test", "")); rec.Code != http.StatusForbidden || hasCookie(rec, "token") {
		t.Fatalf("inside an OIDC relink window: %d %s", rec.Code, rec.Body.String())
	}
	if ok, err := f.users.LinkPortalWithoutCredential(f.ctx, u.ID, sub, nil); ok || err != nil {
		t.Fatalf("store bound inside an OIDC relink window: %v %v", ok, err)
	}
	f.exec(`UPDATE users SET oidc_relink_allowed_until = (NOW() AT TIME ZONE 'UTC') - interval '1 minute' WHERE id = $1`, u.ID)
	if rec := f.handoff(f.claims(sub, "kim@example.test", "")); !signedIn(rec) {
		t.Fatalf("after the OIDC relink window: %d %s", rec.Code, rec.Body.String())
	}
}

func TestDisableLocalAuthKeepsASuperadminWayIn(t *testing.T) {
	f := newPortalFixture(t)
	c := f.claims(portalSub("996", "own@example.test"), "own@example.test", "")
	c.Owner = true
	if rec := f.handoff(c); !signedIn(rec) {
		t.Fatalf("owner: %d %s", rec.Code, rec.Body.String())
	}
	oh := &OidcHandler{cfg: f.auth.cfg, settings: store.NewSettingsStore(f.d), users: f.users}
	put := func(ctx context.Context, body string) *httptest.ResponseRecorder {
		ctx = context.WithValue(ctx, middleware.UserRoleKey, "superadmin")
		rec := httptest.NewRecorder()
		oh.UpdateSettings(rec, httptest.NewRequest(http.MethodPut, "/api/v1/auth/oidc/settings", strings.NewReader(body)).WithContext(ctx))
		return rec
	}
	localAuthOff := func() bool {
		s, err := oh.settings.GetFirst(f.ctx)
		if err != nil {
			t.Fatal(err)
		}
		return s.OidcEnabled && s.OidcDisableLocalAuth
	}
	sso := `{"oidc_enabled":true,"oidc_issuer_url":"https://idp.example.test","oidc_client_id":"pm","oidc_redirect_uri":"https://acme.example.test/api/v1/auth/oidc/callback"}`
	if rec := put(f.ctx, sso); rec.Code != http.StatusOK {
		t.Fatalf("enable SSO: %d %s", rec.Code, rec.Body.String())
	}
	if rec := put(f.ctx, `{"oidc_disable_local_auth":true}`); rec.Code != http.StatusConflict || localAuthOff() {
		t.Fatalf("no superadmin signs in with SSO: %d %s", rec.Code, rec.Body.String())
	}
	if rec := put(f.ctx, `{"oidc_enabled":false}`); rec.Code != http.StatusOK {
		t.Fatalf("disable SSO: %d %s", rec.Code, rec.Body.String())
	}
	f.exec(`UPDATE settings SET oidc_disable_local_auth = true`)
	if rec := put(f.ctx, `{"oidc_enabled":true}`); rec.Code != http.StatusConflict || localAuthOff() {
		t.Fatalf("enabling SSO while local auth is set to off: %d %s", rec.Code, rec.Body.String())
	}
	if rec := put(context.Background(), `{"oidc_enabled":true}`); rec.Code != http.StatusOK || !localAuthOff() {
		t.Fatalf("without the client portal the rule does not apply: %d %s", rec.Code, rec.Body.String())
	}
	f.exec(`UPDATE settings SET oidc_enabled = false`)
	ssoAdmin := f.create("ssoadmin", "ssoadmin@example.test", false, false, true)
	f.exec(`UPDATE users SET role = 'superadmin', oidc_sub = 'idp|sa', oidc_provider = 'https://idp.example.test' WHERE id = $1`, ssoAdmin.ID)
	if rec := put(f.ctx, `{"oidc_enabled":true}`); rec.Code != http.StatusOK || !localAuthOff() {
		t.Fatalf("a superadmin signs in with SSO: %d %s", rec.Code, rec.Body.String())
	}
}
