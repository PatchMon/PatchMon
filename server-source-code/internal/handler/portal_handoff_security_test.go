package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/pquerna/otp/totp"
	"github.com/redis/go-redis/v9"

	"github.com/PatchMon/PatchMon/server-source-code/internal/auth/oidc"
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
	oh := &OidcHandler{cfg: f.auth.cfg, settings: store.NewSettingsStore(f.d).WithSignInPolicy(SignInPolicy(f.auth.cfg, nil)), users: f.users}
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
	f.exec(`UPDATE settings SET oidc_client_secret = 'secret'`)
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

func TestFirstPasswordNeedsARecentLiveSessionAndTheCode(t *testing.T) {
	f := newPortalFixture(t)
	sessions := store.NewSessionsStore(f.d)
	newSession := func(u *models.User) string {
		t.Helper()
		s, err := sessions.Create(f.ctx, u.ID, uuid.NewString(), uuid.NewString(), "127.0.0.1", "t", "", "", time.Now().Add(time.Hour), false, nil)
		if err != nil {
			t.Fatal(err)
		}
		return s.ID
	}
	put := func(u *models.User, sessionID string, body map[string]string) *httptest.ResponseRecorder {
		b, _ := json.Marshal(body)
		ctx := context.WithValue(context.WithValue(f.ctx, middleware.UserIDKey, u.ID), middleware.SessionIDKey, sessionID)
		ctx = context.WithValue(ctx, middleware.TokenIssuedAtKey, time.Now().Unix())
		rec := httptest.NewRecorder()
		f.auth.ChangePassword(rec, httptest.NewRequest(http.MethodPut, "/api/v1/auth/change-password", strings.NewReader(string(b))).WithContext(ctx))
		return rec
	}
	newPassword := map[string]string{"newPassword": hardeningPassword}

	t.Run("revoked session", func(t *testing.T) {
		u := f.create("revoked", "revoked@example.test", false, false, true)
		sid := newSession(u)
		if err := sessions.RevokeByID(f.ctx, sid, u.ID); err != nil {
			t.Fatal(err)
		}
		if rec := put(u, sid, newPassword); rec.Code != http.StatusUnauthorized || f.reload(u.ID).PasswordHash != nil {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("2FA code required", func(t *testing.T) {
		u := f.create("withtfa", "withtfa@example.test", false, true, true)
		sid := newSession(u)
		if rec := put(u, sid, newPassword); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"tfa_required"`) || f.reload(u.ID).PasswordHash != nil {
			t.Fatalf("no code: %d %s", rec.Code, rec.Body.String())
		}
		if rec := put(u, sid, map[string]string{"newPassword": hardeningPassword, "token": "000000"}); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"invalid_tfa_code"`) || f.reload(u.ID).PasswordHash != nil {
			t.Fatalf("wrong code: %d %s", rec.Code, rec.Body.String())
		}
		code, err := totp.GenerateCode(f.secret, time.Now().UTC())
		if err != nil {
			t.Fatal(err)
		}
		if rec := put(u, sid, map[string]string{"newPassword": hardeningPassword, "token": code}); rec.Code != http.StatusOK || f.reload(u.ID).PasswordHash == nil {
			t.Fatalf("right code: %d %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("sign-in more than 15 minutes ago", func(t *testing.T) {
		u := f.create("stale", "stale@example.test", false, false, true)
		sid := newSession(u)
		f.exec(`UPDATE user_sessions SET authenticated_at = NOW() - interval '16 minutes' WHERE id = $1`, sid)
		if rec := put(u, sid, newPassword); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"code":"reauth_required"`) || f.reload(u.ID).PasswordHash != nil {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
		f.exec(`UPDATE user_sessions SET authenticated_at = NULL WHERE id = $1`, sid)
		if rec := put(u, sid, newPassword); rec.Code != http.StatusForbidden || f.reload(u.ID).PasswordHash != nil {
			t.Fatalf("session from before the column existed: %d %s", rec.Code, rec.Body.String())
		}
		fresh := newSession(u)
		if rec := put(u, fresh, newPassword); rec.Code != http.StatusOK {
			t.Fatalf("fresh session: %d %s", rec.Code, rec.Body.String())
		}
	})
}

func TestPortalOffKeepsASuperadminWayIn(t *testing.T) {
	setup := func(t *testing.T) (*portalFixture, *models.User, *models.User) {
		f := newPortalFixture(t)
		c := f.claims(portalSub("997", "owner@example.test"), "owner@example.test", "")
		c.Owner = true
		if rec := f.handoff(c); !signedIn(rec) {
			t.Fatalf("owner: %d", rec.Code)
		}
		owner, err := f.users.GetByPortalSubject(f.ctx, portalSub("997", "owner@example.test"))
		if err != nil {
			t.Fatal(err)
		}
		b := f.create("bpass", "bpass@example.test", true, false, true)
		f.exec(`UPDATE users SET role = 'superadmin' WHERE id = $1`, b.ID)
		return f, owner, f.reload(b.ID)
	}
	expect := store.AdminEditExpect{Role: "superadmin", IsActive: true}
	role, inactive := "admin", false

	t.Run("demote, deactivate or delete the last superadmin with a password", func(t *testing.T) {
		f, owner, b := setup(t)
		f.portalOff()
		caller := store.CallerExpect{ID: owner.ID, Role: "superadmin"}
		if _, _, err := f.users.ApplyAdminEdit(f.ctx, b.ID, expect, caller, store.AdminUserChanges{Role: &role}); !errors.Is(err, store.ErrLastWayIn) {
			t.Fatalf("demote: %v", err)
		}
		if _, _, err := f.users.ApplyAdminEdit(f.ctx, b.ID, expect, caller, store.AdminUserChanges{IsActive: &inactive}); !errors.Is(err, store.ErrLastWayIn) {
			t.Fatalf("deactivate: %v", err)
		}
		if err := f.users.DeleteKeepingAdmin(f.ctx, b.ID, expect, caller); !errors.Is(err, store.ErrLastWayIn) {
			t.Fatalf("delete: %v", err)
		}
		if after := f.reload(b.ID); after.Role != "superadmin" || !after.IsActive {
			t.Fatalf("changed: %s %v", after.Role, after.IsActive)
		}
	})

	t.Run("allowed while portal sign-in is on", func(t *testing.T) {
		f, owner, b := setup(t)
		if _, _, err := f.users.ApplyAdminEdit(f.ctx, b.ID, expect, store.CallerExpect{ID: owner.ID, Role: "superadmin"}, store.AdminUserChanges{Role: &role}); err != nil {
			t.Fatalf("demote: %v", err)
		}
	})

	t.Run("SSO counts only while it is usable", func(t *testing.T) {
		f, owner, b := setup(t)
		d := f.create("dsso", "dsso@example.test", false, false, true)
		f.exec(`UPDATE users SET role = 'superadmin', oidc_sub = 'idp|d', oidc_provider = 'https://idp.example.test' WHERE id = $1`, d.ID)
		f.portalOff()
		caller := store.CallerExpect{ID: owner.ID, Role: "superadmin"}
		if _, _, err := f.users.ApplyAdminEdit(f.ctx, b.ID, expect, caller, store.AdminUserChanges{Role: &role}); !errors.Is(err, store.ErrLastWayIn) {
			t.Fatalf("SSO not usable, so only the password counts: %v", err)
		}
		f.ssoOn(false)
		if _, _, err := f.users.ApplyAdminEdit(f.ctx, b.ID, expect, caller, store.AdminUserChanges{Role: &role}); err != nil {
			t.Fatalf("SSO usable, so D still counts: %v", err)
		}
		if _, err := f.users.ClearOidcLinkRevoking(f.ctx, d.ID, store.AccessRevocation{}); !errors.Is(err, store.ErrLastWayIn) {
			t.Fatalf("OIDC unlink of the last superadmin with a way in: %v", err)
		}
		if _, err := f.users.ApplyOidcRoleSync(f.ctx, d.ID, store.OidcLoginProfile{LastLogin: time.Now()}, "user", store.AuditEntry{Event: "oidc_role_sync_refused"}); !errors.Is(err, store.ErrLastWayIn) {
			t.Fatalf("role sync demotion: %v", err)
		}
		if after := f.reload(d.ID); after.Role != "superadmin" || after.OidcSub == nil {
			t.Fatalf("changed: %s %v", after.Role, after.OidcSub)
		}
	})
}

func TestAdminUserObjectSaysWhichSignInsAreLinked(t *testing.T) {
	discord := "424242"
	if resp := userToAdminResponse(&models.User{DiscordID: &discord}); resp["discord_linked"] != true || resp["oidc_linked"] != false {
		t.Fatalf("Discord-linked user: %v", resp)
	}
	if resp := userToAdminResponse(&models.User{}); resp["discord_linked"] != false {
		t.Fatalf("plain user: %v", resp)
	}
}

func TestOpenPortalRelinkWindowBlocksOtherEmailAdoption(t *testing.T) {
	f := newPortalFixture(t)
	h := f.discordHandler(t)
	unlinked := func(name string) *models.User {
		t.Helper()
		u := f.create(name, name+"@example.test", false, false, true)
		f.bind(u, portalSub("998", name+"@example.test"))
		if _, err := f.users.ClearPortalLinkRevoking(f.ctx, u.ID, store.AccessRevocation{}); err != nil {
			t.Fatal(err)
		}
		return f.reload(u.ID)
	}

	d := unlinked("winddiscord")
	if rec := f.discordSignIn(t, h, "4001", "winddiscord@example.test"); hasCookie(rec, "token") || f.reload(d.ID).DiscordID != nil {
		t.Fatalf("Discord adopted inside a portal relink window: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if ok, err := f.users.AdoptDiscordByEmail(f.ctx, d.ID, "4001", "d4001", nil); ok || err != nil {
		t.Fatalf("store adopted inside the window: %v %v", ok, err)
	}

	o := unlinked("windoidc")
	oh := &OidcHandler{cfg: &config.Config{}, users: f.users, auth: f.auth, entries: map[string]*oidcContextEntry{"": {
		resolved: &config.ResolvedOidcConfig{IssuerURL: testIssuer, DefaultRole: "user"}, client: &oidc.Client{}, configuredValid: true, expiresAt: time.Now().Add(time.Hour)}}}
	if got, failURL := oh.resolveOidcUser(context.Background(), &oidc.UserInfo{Issuer: testIssuer, Sub: "idp|wo", Email: "windoidc@example.test", EmailVerified: true}); got != nil || f.reload(o.ID).OidcSub != nil {
		t.Fatalf("OIDC email link inside a portal relink window: %v %q", got, failURL)
	}
	if ok, err := f.users.LinkOidcByEmail(f.ctx, o.ID, "idp|wo", testIssuer, nil); ok || err != nil {
		t.Fatalf("store linked inside the window: %v %v", ok, err)
	}

	f.exec(`UPDATE users SET portal_relink_allowed_until = (NOW() AT TIME ZONE 'UTC') - interval '1 minute' WHERE id IN ($1, $2)`, d.ID, o.ID)
	if ok, err := f.users.AdoptDiscordByEmail(f.ctx, d.ID, "4001", "d4001", nil); !ok || err != nil {
		t.Fatalf("after the window: %v %v", ok, err)
	}
	if ok, err := f.users.LinkOidcByEmail(f.ctx, o.ID, "idp|wo", testIssuer, nil); !ok || err != nil {
		t.Fatalf("after the window: %v %v", ok, err)
	}
}

func TestFirstPasswordRejectsATokenIssuedBeforeTheLastSignIn(t *testing.T) {
	f := newPortalFixture(t)
	u := f.create("victim", "victim@example.test", false, false, true)
	f.bind(u, portalSub("999", "victim@example.test"))
	s, err := store.NewSessionsStore(f.d).Create(f.ctx, u.ID, uuid.NewString(), uuid.NewString(), "127.0.0.1", "t", "", "", time.Now().Add(time.Hour), false, nil)
	if err != nil {
		t.Fatal(err)
	}
	stolenAt := time.Now().Add(-20 * time.Minute)
	f.exec(`UPDATE user_sessions SET authenticated_at = $1 WHERE id = $2`, stolenAt.UTC(), s.ID)
	put := func(issuedAt time.Time) *httptest.ResponseRecorder {
		ctx := context.WithValue(context.WithValue(f.ctx, middleware.UserIDKey, u.ID), middleware.SessionIDKey, s.ID)
		ctx = context.WithValue(ctx, middleware.TokenIssuedAtKey, issuedAt.Unix())
		rec := httptest.NewRecorder()
		f.auth.ChangePassword(rec, httptest.NewRequest(http.MethodPut, "/api/v1/auth/change-password", strings.NewReader(`{"newPassword":"`+hardeningPassword+`"}`)).WithContext(ctx))
		return rec
	}
	if rec := put(stolenAt); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "reauth_required") {
		t.Fatalf("stale session: %d %s", rec.Code, rec.Body.String())
	}
	f.exec(`UPDATE user_sessions SET authenticated_at = NOW() WHERE id = $1`, s.ID)
	if rec := put(stolenAt); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "reauth_required") || f.reload(u.ID).PasswordHash != nil {
		t.Fatalf("token from before the victim signed in again: %d %s", rec.Code, rec.Body.String())
	}
	if rec := put(time.Now()); rec.Code != http.StatusOK {
		t.Fatalf("token from the new sign-in: %d %s", rec.Code, rec.Body.String())
	}
}

func TestOpenOIDCRelinkWindowBlocksDiscordAdoption(t *testing.T) {
	f := newPortalFixture(t)
	h := f.discordHandler(t)
	u := f.create("oidcwind", "oidcwind@example.test", false, false, true)
	f.exec(`UPDATE users SET oidc_relink_allowed_until = (NOW() AT TIME ZONE 'UTC') + interval '1 hour' WHERE id = $1`, u.ID)
	if rec := f.discordSignIn(t, h, "4101", "oidcwind@example.test"); hasCookie(rec, "token") || f.reload(u.ID).DiscordID != nil {
		t.Fatalf("Discord adopted inside an OIDC relink window: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if ok, err := f.users.AdoptDiscordByEmail(f.ctx, u.ID, "4101", "d4101", nil); ok || err != nil {
		t.Fatalf("store adopted inside the window: %v %v", ok, err)
	}
	f.exec(`UPDATE users SET oidc_relink_allowed_until = (NOW() AT TIME ZONE 'UTC') - interval '1 minute' WHERE id = $1`, u.ID)
	if ok, err := f.users.AdoptDiscordByEmail(f.ctx, u.ID, "4101", "d4101", nil); !ok || err != nil {
		t.Fatalf("after the window: %v %v", ok, err)
	}
}

func TestAdminUserObjectCarriesTheOIDCRelinkWindow(t *testing.T) {
	f := newPortalFixture(t)
	u := f.create("relinkdisplay", "relinkdisplay@example.test", false, false, true)
	if resp := userToAdminResponse(f.reload(u.ID)); resp["oidc_relink_allowed_until"] != nil {
		t.Fatalf("no window: %v", resp["oidc_relink_allowed_until"])
	}
	until := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	f.exec(`UPDATE users SET oidc_relink_allowed_until = $1 WHERE id = $2`, until, u.ID)
	if resp := userToAdminResponse(f.reload(u.ID)); resp["oidc_relink_allowed_until"] != "2030-01-02T03:04:05Z" {
		t.Fatalf("open window: %v", resp["oidc_relink_allowed_until"])
	}
}
