package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-chi/chi/v5"
	"github.com/pquerna/otp/totp"
	"github.com/redis/go-redis/v9"

	"github.com/PatchMon/PatchMon/server-source-code/internal/auth/oidc"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

type firstLinkFixture struct {
	t      *testing.T
	ctx    context.Context
	d      *database.DB
	mr     *miniredis.Miniredis
	users  *store.UsersStore
	oh     *OidcHandler
	secret string
}

func newFirstLinkFixture(t *testing.T) *firstLinkFixture {
	t.Helper()
	ctx := context.Background()
	d := pgtest.OpenEmpty(t)
	users := store.NewUsersStore(d)
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	rr := &hostctx.RedisResolver{Default: rdb}
	auth := &AuthHandler{cfg: &config.Config{JWTSecret: "first-link-test-secret-0123456789"}, users: users, sessions: store.NewSessionsStore(d),
		loginLockout: store.NewLoginLockoutStore(rr, nil, 3, 15), tfaLockout: store.NewTfaLockoutStore(rr, nil, 3, 15), tfaReplay: store.NewTfaReplayStore(rr)}
	auth.WithAudit(store.NewAuditLogsStore(d))
	oh := &OidcHandler{cfg: &config.Config{}, users: users, auth: auth, oidcStore: store.NewOidcSessionStore(rr), entries: map[string]*oidcContextEntry{"": {
		resolved: &config.ResolvedOidcConfig{IssuerURL: testIssuer, AutoCreateUsers: true, DefaultRole: "user", SyncRoles: true, AdminGroup: "admins"},
		client:   &oidc.Client{}, configuredValid: true, expiresAt: time.Now().Add(time.Hour)}}}
	secret, _, err := util.GenerateTOTPSecret("PatchMon", "test")
	if err != nil {
		t.Fatal(err)
	}
	return &firstLinkFixture{t: t, ctx: ctx, d: d, mr: mr, users: users, oh: oh, secret: secret}
}

func (f *firstLinkFixture) create(username, email string, password, twoFactor, active bool) *models.User {
	f.t.Helper()
	u := &models.User{Username: username, Email: email, Role: "user", IsActive: active}
	if password {
		h := hardeningHash()
		u.PasswordHash = &h
	}
	if err := f.users.Create(f.ctx, u); err != nil {
		f.t.Fatal(err)
	}
	if twoFactor {
		codes := "[]"
		if err := f.users.UpdateTfaSecret(f.ctx, u.ID, &f.secret); err != nil {
			f.t.Fatal(err)
		}
		if err := f.users.UpdateTfaEnabledRevoking(f.ctx, u.ID, &codes, store.AccessRevocation{}); err != nil {
			f.t.Fatal(err)
		}
	}
	return u
}

func (f *firstLinkFixture) info(sub, email string) *oidc.UserInfo {
	return &oidc.UserInfo{Issuer: testIssuer, Sub: sub, Email: email, EmailVerified: true, PreferredUsername: sub, Groups: []string{"admins"}}
}

// signIn runs the part of the callback after the token exchange and returns the pending-link cookie, if one was set.
func (f *firstLinkFixture) signIn(sub, email string) (*models.User, string, *http.Cookie) {
	f.t.Helper()
	info := f.info(sub, email)
	user, failURL := f.oh.resolveOidcUser(f.ctx, info)
	if user == nil || failURL != oidcConfirmLinkPath {
		return user, failURL, nil
	}
	rec := httptest.NewRecorder()
	f.oh.startPendingLink(rec, httptest.NewRequest(http.MethodGet, "/api/v1/auth/oidc/callback", nil), user, info, "")
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != oidcConfirmLinkPath {
		f.t.Fatalf("pending link redirect: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == oidcPendingLinkCookie {
			if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != oidcPendingLinkPath {
				f.t.Fatalf("pending cookie attributes: %+v", c)
			}
			return user, failURL, c
		}
	}
	f.t.Fatal("no pending-link cookie")
	return nil, "", nil
}

func (f *firstLinkFixture) call(method string, cookie *http.Cookie, body map[string]string) *httptest.ResponseRecorder {
	b, _ := json.Marshal(body)
	req := httptest.NewRequest(method, oidcPendingLinkPath, bytes.NewReader(b)).WithContext(f.ctx)
	req.RemoteAddr = "198.51.100.20:40000"
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	if method == http.MethodGet {
		f.oh.PendingLink(rec, req)
	} else {
		f.oh.ConfirmPendingLink(rec, req)
	}
	return rec
}

func (f *firstLinkFixture) reload(u *models.User) *models.User {
	f.t.Helper()
	after, err := f.users.GetByID(f.ctx, u.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	return after
}

// auditCounts polls because audit rows are written asynchronously.
func (f *firstLinkFixture) auditCounts(expr, want string) string {
	f.t.Helper()
	var got string
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if err := f.d.RawQueryRow(f.ctx, `SELECT `+expr+` FROM audit_logs`).Scan(&got); err != nil {
			f.t.Fatal(err)
		}
		if got == want {
			break
		}
	}
	return got
}

func (f *firstLinkFixture) code() string {
	f.t.Helper()
	c, err := totp.GenerateCode(f.secret, time.Now().UTC())
	if err != nil {
		f.t.Fatal(err)
	}
	return c
}

func hasCookie(rec *httptest.ResponseRecorder, name string) bool {
	for _, c := range rec.Result().Cookies() {
		if c.Name == name && c.MaxAge >= 0 && c.Value != "" {
			return true
		}
	}
	return false
}

func TestFirstSsoSignInNeedsTheAccountOwnerToConfirm(t *testing.T) {
	t.Run("an account whose email was set to someone else's is not taken over", func(t *testing.T) {
		f := newFirstLinkFixture(t)
		mallory := f.create("mallory", "mallory@example.com", true, false, true)
		if rec := putProfile(&AuthHandler{users: f.users, cfg: &config.Config{}}, mallory.ID, map[string]any{"email": "ceo@corp.test"}); rec.Code != http.StatusOK {
			t.Fatalf("profile email change: %d %s", rec.Code, rec.Body.String())
		}
		got, failURL, cookie := f.signIn("ceo-sub", "ceo@corp.test")
		if got == nil || got.ID != mallory.ID || failURL != oidcConfirmLinkPath {
			t.Fatalf("got %v %q", got, failURL)
		}
		if after := f.reload(mallory); after.OidcSub != nil || after.Role != "user" {
			t.Fatalf("linked or role-synced before confirmation: sub=%v role=%s", after.OidcSub, after.Role)
		}
		for i := range 2 {
			if rec := f.call(http.MethodPost, cookie, map[string]string{"password": "not-mallorys-password"}); rec.Code != http.StatusUnauthorized {
				t.Fatalf("guess %d: %d %s", i, rec.Code, rec.Body.String())
			}
		}
		if rec := f.call(http.MethodPost, cookie, map[string]string{"password": "still-wrong"}); rec.Code != http.StatusTooManyRequests {
			t.Fatalf("third wrong password should lock: %d %s", rec.Code, rec.Body.String())
		}
		if rec := f.call(http.MethodPost, cookie, map[string]string{"password": hardeningPassword}); rec.Code != http.StatusTooManyRequests {
			t.Fatalf("locked out even with the right password: %d %s", rec.Code, rec.Body.String())
		}
		after := f.reload(mallory)
		if after.OidcSub != nil || after.Role != "user" {
			t.Fatalf("after refused guesses: sub=%v role=%s", after.OidcSub, after.Role)
		}
		var n int
		if err := f.d.RawQueryRow(f.ctx, `SELECT count(*) FROM users WHERE LOWER(email) = 'ceo@corp.test'`).Scan(&n); err != nil || n != 1 {
			t.Fatalf("accounts with the email: %d %v", n, err)
		}
		if got := f.auditCounts(`count(*) FILTER (WHERE event = 'oidc_link_pending')||':'||count(*) FILTER (WHERE event = 'oidc_link_refused' AND NOT success)`, "1:3"); got != "1:3" {
			t.Fatalf("audit pending:refused = %s", got)
		}
	})

	t.Run("the owner confirms once with the password and is signed in", func(t *testing.T) {
		f := newFirstLinkFixture(t)
		u := f.create("owner", "owner@corp.test", true, false, true)
		_, _, cookie := f.signIn("owner-sub", "Owner@corp.test")
		rec := f.call(http.MethodGet, cookie, nil)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"requiresPassword":true`) || !strings.Contains(rec.Body.String(), `"requiresTfa":false`) || !strings.Contains(rec.Body.String(), `"username":"owner"`) {
			t.Fatalf("pending: %d %s", rec.Code, rec.Body.String())
		}
		if rec := f.call(http.MethodPost, cookie, map[string]string{"password": ""}); rec.Code != http.StatusBadRequest {
			t.Fatalf("empty password: %d", rec.Code)
		}
		if rec := f.call(http.MethodPost, cookie, map[string]string{"password": "wrong"}); rec.Code != http.StatusUnauthorized {
			t.Fatalf("wrong password: %d", rec.Code)
		}
		rec = f.call(http.MethodPost, cookie, map[string]string{"password": hardeningPassword})
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"redirect":"/?oidc=success"`) {
			t.Fatalf("confirm: %d %s", rec.Code, rec.Body.String())
		}
		if !hasCookie(rec, "token") || !hasCookie(rec, "refresh_token") {
			t.Errorf("no session cookies: %v", rec.Result().Cookies())
		}
		after := f.reload(u)
		if after.OidcSub == nil || *after.OidcSub != "owner-sub" || after.OidcProvider == nil || *after.OidcProvider != testIssuer || after.Role != "admin" {
			t.Fatalf("after confirm: sub=%v provider=%v role=%s", after.OidcSub, after.OidcProvider, after.Role)
		}
		if rec := f.call(http.MethodPost, cookie, map[string]string{"password": hardeningPassword}); rec.Code != http.StatusGone {
			t.Fatalf("replayed confirm: %d", rec.Code)
		}
		if got, failURL, _ := f.signIn("owner-sub", "owner@corp.test"); got == nil || got.ID != u.ID || failURL != "" {
			t.Fatalf("next SSO sign-in: %v %q", got, failURL)
		}
		if got := f.auditCounts(`count(*) FILTER (WHERE event = 'oidc_link_confirmed')::text`, "1"); got != "1" {
			t.Errorf("confirmed audit rows: %s", got)
		}
	})

	t.Run("two-factor accounts also need the code", func(t *testing.T) {
		f := newFirstLinkFixture(t)
		u := f.create("tfa", "tfa@corp.test", true, true, true)
		_, _, cookie := f.signIn("tfa-sub", "tfa@corp.test")
		if rec := f.call(http.MethodGet, cookie, nil); !strings.Contains(rec.Body.String(), `"requiresTfa":true`) {
			t.Fatalf("pending: %s", rec.Body.String())
		}
		if rec := f.call(http.MethodPost, cookie, map[string]string{"password": hardeningPassword}); rec.Code != http.StatusUnauthorized {
			t.Fatalf("no code: %d", rec.Code)
		}
		if rec := f.call(http.MethodPost, cookie, map[string]string{"password": hardeningPassword, "token": "000000"}); rec.Code != http.StatusUnauthorized {
			t.Fatalf("wrong code: %d", rec.Code)
		}
		if f.reload(u).OidcSub != nil {
			t.Fatal("linked without the code")
		}
		if rec := f.call(http.MethodPost, cookie, map[string]string{"password": hardeningPassword, "token": f.code()}); rec.Code != http.StatusOK {
			t.Fatalf("right code: %d %s", rec.Code, rec.Body.String())
		}
		if f.reload(u).OidcSub == nil {
			t.Fatal("not linked")
		}
	})

	t.Run("a two-factor account without a password confirms with the code", func(t *testing.T) {
		f := newFirstLinkFixture(t)
		u := f.create("tfaonly", "tfaonly@corp.test", false, true, true)
		_, _, cookie := f.signIn("tfaonly-sub", "tfaonly@corp.test")
		if rec := f.call(http.MethodGet, cookie, nil); !strings.Contains(rec.Body.String(), `"requiresPassword":false`) {
			t.Fatalf("pending: %s", rec.Body.String())
		}
		if rec := f.call(http.MethodPost, cookie, map[string]string{"token": f.code()}); rec.Code != http.StatusOK {
			t.Fatalf("confirm: %d %s", rec.Code, rec.Body.String())
		}
		if f.reload(u).OidcSub == nil {
			t.Fatal("not linked")
		}
	})

	t.Run("the pending sign-in expires", func(t *testing.T) {
		f := newFirstLinkFixture(t)
		u := f.create("slow", "slow@corp.test", true, false, true)
		_, _, cookie := f.signIn("slow-sub", "slow@corp.test")
		f.mr.FastForward(oidcPendingLinkTTL + time.Second)
		if rec := f.call(http.MethodGet, cookie, nil); rec.Code != http.StatusGone {
			t.Fatalf("expired GET: %d", rec.Code)
		}
		if rec := f.call(http.MethodPost, cookie, map[string]string{"password": hardeningPassword}); rec.Code != http.StatusGone {
			t.Fatalf("expired POST: %d", rec.Code)
		}
		if f.reload(u).OidcSub != nil {
			t.Fatal("linked after expiry")
		}
	})

	t.Run("no cookie, a changed email or a disabled account do not link", func(t *testing.T) {
		f := newFirstLinkFixture(t)
		if rec := f.call(http.MethodGet, nil, nil); rec.Code != http.StatusGone {
			t.Fatalf("no cookie: %d", rec.Code)
		}
		moved := f.create("moved", "moved@corp.test", true, false, true)
		_, _, cookie := f.signIn("moved-sub", "moved@corp.test")
		if _, err := f.d.Exec(f.ctx, `UPDATE users SET email = 'elsewhere@corp.test' WHERE id = $1`, moved.ID); err != nil {
			t.Fatal(err)
		}
		if rec := f.call(http.MethodPost, cookie, map[string]string{"password": hardeningPassword}); rec.Code != http.StatusGone {
			t.Fatalf("changed email: %d", rec.Code)
		}
		off := f.create("off", "off@corp.test", true, false, true)
		_, _, cookie = f.signIn("off-sub", "off@corp.test")
		if _, err := f.d.Exec(f.ctx, `UPDATE users SET is_active = false WHERE id = $1`, off.ID); err != nil {
			t.Fatal(err)
		}
		if rec := f.call(http.MethodPost, cookie, map[string]string{"password": hardeningPassword}); rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "disabled") {
			t.Fatalf("disabled: %d %s", rec.Code, rec.Body.String())
		}
		for _, u := range []*models.User{moved, off} {
			if f.reload(u).OidcSub != nil {
				t.Fatalf("%s linked", u.Username)
			}
		}
	})

	t.Run("an identity already linked elsewhere is not linked twice", func(t *testing.T) {
		f := newFirstLinkFixture(t)
		u := f.create("dup", "dup@corp.test", true, false, true)
		_, _, cookie := f.signIn("dup-sub", "dup@corp.test")
		other := &models.User{Username: "dupother", Email: "dupother@corp.test", Role: "user", IsActive: true}
		if err := f.users.CreateOidcUser(f.ctx, other, "dup-sub", testIssuer, nil); err != nil {
			t.Fatal(err)
		}
		if rec := f.call(http.MethodPost, cookie, map[string]string{"password": hardeningPassword}); rec.Code != http.StatusConflict {
			t.Fatalf("sub taken: %d %s", rec.Code, rec.Body.String())
		}
		if f.reload(u).OidcSub != nil {
			t.Fatal("linked")
		}
	})

	t.Run("an admin unlink lets the next SSO sign-in relink once within 24 hours", func(t *testing.T) {
		f := newFirstLinkFixture(t)
		hash := hardeningHash()
		verified := store.EmailSetBySSOVerified
		u := &models.User{Username: "moved", Email: "moved@corp.test", Role: "user", IsActive: true, PasswordHash: &hash, EmailSetBy: &verified}
		if err := f.users.CreateOidcUser(f.ctx, u, "old-idp-sub", testIssuer, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := f.d.Exec(f.ctx, `UPDATE users SET password_hash = $2 WHERE id = $1`, u.ID, hash); err != nil {
			t.Fatal(err)
		}
		until, err := f.users.ClearOidcLinkRevoking(f.ctx, u.ID, store.AccessRevocation{})
		if err != nil {
			t.Fatal(err)
		}
		if d := time.Until(until); d < 23*time.Hour || d > 25*time.Hour {
			t.Fatalf("allowance ends in %v, want about 24h", d)
		}
		got, failURL, cookie := f.signIn("new-idp-sub", "moved@corp.test")
		if got == nil || got.ID != u.ID || failURL != oidcRelinkUsedMarker || cookie != nil {
			t.Fatalf("relink within the allowance: %v %q %v", got, failURL, cookie)
		}
		after := f.reload(u)
		if after.OidcSub == nil || *after.OidcSub != "new-idp-sub" {
			t.Fatalf("not relinked: %v", after.OidcSub)
		}
		var left string
		if err := f.d.RawQueryRow(f.ctx, `SELECT coalesce(oidc_relink_allowed_until::text, '')||'|'||coalesce(oidc_relink_email, '') FROM users WHERE id = $1`, u.ID).Scan(&left); err != nil || left != "|" {
			t.Fatalf("allowance not consumed: %q %v", left, err)
		}
		if _, err := f.users.ClearOidcLinkRevoking(f.ctx, u.ID, store.AccessRevocation{}); err != nil {
			t.Fatal(err)
		}
		if _, err := f.d.Exec(f.ctx, `UPDATE users SET oidc_relink_allowed_until = (NOW() AT TIME ZONE 'UTC') - interval '1 minute' WHERE id = $1`, u.ID); err != nil {
			t.Fatal(err)
		}
		if got, failURL, cookie := f.signIn("third-sub", "moved@corp.test"); got == nil || failURL != oidcConfirmLinkPath || cookie == nil {
			t.Fatalf("expired allowance should fall back to confirmation: %v %q", got, failURL)
		}
		if f.reload(u).OidcSub != nil {
			t.Fatal("linked with an expired allowance")
		}
	})

	t.Run("the allowance does not follow an email change", func(t *testing.T) {
		f := newFirstLinkFixture(t)
		hash := hardeningHash()
		verified := store.EmailSetBySSOVerified
		u := &models.User{Username: "renamer", Email: "renamer@corp.test", Role: "user", IsActive: true, PasswordHash: &hash, EmailSetBy: &verified}
		if err := f.users.CreateOidcUser(f.ctx, u, "renamer-sub", testIssuer, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := f.d.Exec(f.ctx, `UPDATE users SET password_hash = $2 WHERE id = $1`, u.ID, hash); err != nil {
			t.Fatal(err)
		}
		if _, err := f.users.ClearOidcLinkRevoking(f.ctx, u.ID, store.AccessRevocation{}); err != nil {
			t.Fatal(err)
		}
		if rec := putProfile(&AuthHandler{users: f.users, cfg: &config.Config{}}, u.ID, map[string]any{"email": "victim@corp.test"}); rec.Code != http.StatusOK {
			t.Fatalf("profile email change: %d %s", rec.Code, rec.Body.String())
		}
		if got, failURL, _ := f.signIn("victim-sub", "victim@corp.test"); got == nil || failURL != oidcConfirmLinkPath {
			t.Fatalf("a changed email must not use the allowance: %v %q", got, failURL)
		}
		if f.reload(u).OidcSub != nil {
			t.Fatal("victim's identity linked to the renamed account")
		}
	})

	t.Run("an unverified email never uses the allowance, even when unverified emails are trusted", func(t *testing.T) {
		f := newFirstLinkFixture(t)
		f.oh.entries[""].resolved.TrustUnverifiedEmail = true
		u := f.create("unv", "unv@corp.test", true, false, true)
		if _, err := f.d.Exec(f.ctx, `UPDATE users SET email_set_by = 'sso_verified' WHERE id = $1`, u.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := f.users.ClearOidcLinkRevoking(f.ctx, u.ID, store.AccessRevocation{}); err != nil {
			t.Fatal(err)
		}
		info := f.info("unv-sub", "unv@corp.test")
		info.EmailVerified = false
		if got, failURL := f.oh.resolveOidcUser(f.ctx, info); got == nil || failURL != oidcConfirmLinkPath {
			t.Fatalf("unverified claim: %v %q", got, failURL)
		}
		if f.reload(u).OidcSub != nil {
			t.Fatal("linked by an unverified claim")
		}
		if got, failURL, _ := f.signIn("unv-verified-sub", "unv@corp.test"); got == nil || failURL != oidcRelinkUsedMarker {
			t.Fatalf("the verified claim still uses the allowance: %v %q", got, failURL)
		}
	})

	t.Run("deactivating the account removes the allowance", func(t *testing.T) {
		f := newFirstLinkFixture(t)
		boss := &models.User{Username: "boss", Email: "boss@corp.test", Role: "superadmin", IsActive: true}
		if err := f.users.Create(f.ctx, boss); err != nil {
			t.Fatal(err)
		}
		u := f.create("leaver", "leaver@corp.test", true, false, true)
		if _, err := f.users.ClearOidcLinkRevoking(f.ctx, u.ID, store.AccessRevocation{}); err != nil {
			t.Fatal(err)
		}
		uh := &UsersHandler{users: f.users, sessions: store.NewSessionsStore(f.d), permissions: store.NewPermissionsStore(f.d)}
		req := httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{"is_active":false}`))
		rc := chi.NewRouteContext()
		rc.URLParams.Add("userId", u.ID)
		c := context.WithValue(context.WithValue(context.WithValue(req.Context(), chi.RouteCtxKey, rc), middleware.UserRoleKey, "superadmin"), middleware.UserIDKey, boss.ID)
		c = context.WithValue(c, middleware.SessionIDKey, liveSession(t, c, f.d, boss.ID))
		rec := httptest.NewRecorder()
		uh.Update(rec, req.WithContext(c))
		if rec.Code != http.StatusOK {
			t.Fatalf("deactivate: %d %s", rec.Code, rec.Body.String())
		}
		var left string
		if err := f.d.RawQueryRow(f.ctx, `SELECT coalesce(oidc_relink_allowed_until::text, '') FROM users WHERE id = $1`, u.ID).Scan(&left); err != nil || left != "" {
			t.Fatalf("allowance after deactivation: %q %v", left, err)
		}
	})

	t.Run("confirming with the password clears an allowance", func(t *testing.T) {
		f := newFirstLinkFixture(t)
		u := f.create("both", "both@corp.test", true, false, true)
		if _, err := f.d.Exec(f.ctx, `UPDATE users SET oidc_relink_allowed_until = (NOW() AT TIME ZONE 'UTC') - interval '1 minute', oidc_relink_email = email WHERE id = $1`, u.ID); err != nil {
			t.Fatal(err)
		}
		_, _, cookie := f.signIn("both-sub", "both@corp.test")
		if rec := f.call(http.MethodPost, cookie, map[string]string{"password": hardeningPassword}); rec.Code != http.StatusOK {
			t.Fatalf("confirm: %d %s", rec.Code, rec.Body.String())
		}
		var left string
		if err := f.d.RawQueryRow(f.ctx, `SELECT coalesce(oidc_relink_allowed_until::text, '') FROM users WHERE id = $1`, u.ID).Scan(&left); err != nil || left != "" {
			t.Fatalf("allowance left after linking: %q %v", left, err)
		}
	})

	t.Run("accounts without their own credential, linked accounts and new emails are unchanged", func(t *testing.T) {
		f := newFirstLinkFixture(t)
		nocred := f.create("nocred", "nocred@corp.test", false, false, true)
		if got, failURL, _ := f.signIn("nocred-sub", "nocred@corp.test"); got == nil || got.ID != nocred.ID || failURL != "" {
			t.Fatalf("no credential: %v %q", got, failURL)
		}
		if after := f.reload(nocred); after.OidcSub == nil || *after.OidcSub != "nocred-sub" {
			t.Fatalf("no credential not linked: %v", after.OidcSub)
		}
		hash := hardeningHash()
		linked := &models.User{Username: "linked", Email: "linked@corp.test", Role: "user", IsActive: true, PasswordHash: &hash}
		if err := f.users.CreateOidcUser(f.ctx, linked, "linked-sub", testIssuer, nil); err != nil {
			t.Fatal(err)
		}
		if got, failURL, _ := f.signIn("linked-sub", "linked@corp.test"); got == nil || got.ID != linked.ID || failURL != "" {
			t.Fatalf("linked: %v %q", got, failURL)
		}
		if got, failURL, _ := f.signIn("fresh-sub", "fresh@corp.test"); got == nil || failURL != "" || got.Email != "fresh@corp.test" {
			t.Fatalf("auto-create: %v %q", got, failURL)
		}
	})
}

func TestHasOwnCredential(t *testing.T) {
	hash := "x"
	for _, tc := range []struct {
		name string
		u    models.User
		want bool
	}{
		{"password", models.User{PasswordHash: &hash}, true},
		{"two-factor", models.User{TfaEnabled: true}, true},
		{"neither", models.User{}, false},
	} {
		if got := hasOwnCredential(&tc.u); got != tc.want {
			t.Errorf("%s: %v", tc.name, got)
		}
	}
}
