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

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	"github.com/PatchMon/PatchMon/server-source-code/internal/auth/oidc"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func (f *portalFixture) auditWithReason(event, reason string) int {
	f.t.Helper()
	var n int
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if err := f.d.RawQueryRow(f.ctx, `SELECT count(*) FROM audit_logs WHERE event = $1 AND details LIKE $2`, event, `%"reason":"`+reason+`"%`).Scan(&n); err != nil {
			f.t.Fatal(err)
		}
		if n > 0 {
			break
		}
	}
	return n
}

func (f *portalFixture) auditNow(event string) int {
	f.t.Helper()
	var n int
	if err := f.d.RawQueryRow(f.ctx, `SELECT count(*) FROM audit_logs WHERE event = $1`, event).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func (f *portalFixture) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.d.Exec(f.ctx, sql, args...); err != nil {
		f.t.Fatal(err)
	}
}

func TestPortalHandoffNeverTakesOverAnOIDCOrDiscordAccount(t *testing.T) {
	cases := []struct {
		name     string
		bind     string
		password bool
	}{
		{"OIDC subject, no password", `UPDATE users SET oidc_sub = 'idp|alice', oidc_provider = 'https://idp.example.test' WHERE id = $1`, false},
		{"OIDC provider only", `UPDATE users SET oidc_provider = 'https://idp.example.test' WHERE id = $1`, false},
		{"Discord", `UPDATE users SET discord_id = '424242' WHERE id = $1`, false},
		{"OIDC with a password", `UPDATE users SET oidc_sub = 'idp|alice', oidc_provider = 'https://idp.example.test' WHERE id = $1`, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newPortalFixture(t)
			u := f.create("alice", "alice@corp.test", tc.password, false, true)
			f.exec(tc.bind, u.ID)
			sub := portalSub("500", "alice@corp.test")
			rec := f.handoff(f.claims(sub, "alice@corp.test", ""))
			if rec.Code != http.StatusForbidden || hasCookie(rec, "token") || pendingCookie(rec) != nil {
				t.Fatalf("%d %s", rec.Code, rec.Body.String())
			}
			if f.reload(u.ID).PortalSubject != nil {
				t.Fatal("bound")
			}
			if f.auditWithReason(auditEventPortalLoginRefused, "bound_to_other_sign_in") != 1 {
				t.Fatal("refusal not audited")
			}
			if ok, err := f.users.LinkPortalWithoutCredential(f.ctx, u.ID, sub, nil); ok || err != nil {
				t.Fatalf("store bound without credential: %v %v", ok, err)
			}
			if ok, err := f.users.LinkPortalIfUnlinked(f.ctx, u.ID, sub, nil); ok || err != nil {
				t.Fatalf("store bound: %v %v", ok, err)
			}
		})
	}

	t.Run("a pending confirmation goes stale once the account gets an OIDC binding", func(t *testing.T) {
		f := newPortalFixture(t)
		u := f.create("owner", "owner@example.test", true, false, true)
		rec := f.handoff(f.claims(portalSub("501", "owner@example.test"), "owner@example.test", ""))
		pending := pendingCookie(rec)
		if pending == nil {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
		f.exec(`UPDATE users SET oidc_sub = 'idp|owner', oidc_provider = 'https://idp.example.test' WHERE id = $1`, u.ID)
		b, _ := json.Marshal(map[string]string{"password": hardeningPassword})
		req := httptest.NewRequest(http.MethodPost, oidcPendingLinkPath, bytes.NewReader(b)).WithContext(f.ctx)
		req.AddCookie(pending)
		out := httptest.NewRecorder()
		f.oh.ConfirmPendingLink(out, req)
		if out.Code != http.StatusGone || f.reload(u.ID).PortalSubject != nil {
			t.Fatalf("%d %s", out.Code, out.Body.String())
		}
	})
}

func TestSSOEmailMatchNeverTakesOverAPortalAccount(t *testing.T) {
	for _, password := range []bool{false, true} {
		f := newPortalFixture(t)
		u := f.create("portal", "carol@example.test", password, false, true)
		f.bind(u, portalSub("510", "carol@example.test"))
		oh := &OidcHandler{cfg: &config.Config{}, users: f.users, auth: f.auth, entries: map[string]*oidcContextEntry{"": {
			resolved: &config.ResolvedOidcConfig{IssuerURL: testIssuer, DefaultRole: "user"}, client: &oidc.Client{}, configuredValid: true, expiresAt: time.Now().Add(time.Hour)}}}
		got, failURL := oh.resolveOidcUser(context.Background(), &oidc.UserInfo{Issuer: testIssuer, Sub: "idp|carol", Email: "carol@example.test", EmailVerified: true})
		if got != nil || !strings.Contains(failURL, "Unable+to+sign+in") {
			t.Fatalf("password=%v: got %v %q", password, got, failURL)
		}
		after := f.reload(u.ID)
		if after.OidcSub != nil || after.PortalSubject == nil {
			t.Fatalf("password=%v: oidc_sub %v portal %v", password, after.OidcSub, after.PortalSubject)
		}
	}
	sub := "contact:1"
	for _, tc := range []struct {
		name string
		u    models.User
		want bool
	}{
		{"plain", models.User{}, true},
		{"portal", models.User{PortalSubject: &sub}, false},
		{"password", models.User{PasswordHash: strPtr("x")}, false},
		{"oidc", models.User{OidcSub: strPtr("idp|x")}, false},
	} {
		if got := discordMayAdopt(&tc.u); got != tc.want {
			t.Errorf("discord %s: %v", tc.name, got)
		}
	}
}

func TestPortalRelinkWindowAfterAnUnlink(t *testing.T) {
	f := newPortalFixture(t)
	h := &UsersHandler{users: f.users, permissions: store.NewPermissionsStore(f.d), audit: store.NewAuditLogsStore(f.d)}
	super := f.create("super", "super@example.test", true, false, true)
	f.exec(`UPDATE users SET role = 'superadmin' WHERE id = $1`, super.ID)
	unlink := func(id string) *httptest.ResponseRecorder {
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("userId", id)
		ctx := context.WithValue(context.WithValue(f.ctx, chi.RouteCtxKey, rctx), middleware.UserIDKey, super.ID)
		rec := httptest.NewRecorder()
		h.UnlinkPortal(rec, httptest.NewRequest(http.MethodPost, "/", nil).WithContext(ctx))
		return rec
	}
	expire := func(id string) {
		f.exec(`UPDATE users SET portal_relink_allowed_until = (NOW() AT TIME ZONE 'UTC') - interval '1 minute' WHERE id = $1`, id)
	}

	u := f.create("dave", "dave@example.test", false, false, true)
	f.bind(u, portalSub("520", "dave@example.test"))
	rec := unlink(u.ID)
	var body map[string]string
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	until, err := time.Parse(time.RFC3339, body["relink_allowed_until"])
	if rec.Code != http.StatusOK || err != nil || time.Until(until) < 23*time.Hour || time.Until(until) > 25*time.Hour {
		t.Fatalf("unlink: %d %s", rec.Code, rec.Body.String())
	}
	if resp := userToAdminResponse(f.reload(u.ID)); resp["portal_linked"] != false || resp["portal_relink_allowed_until"] == nil {
		t.Fatalf("admin response: %v", resp)
	}

	expire(u.ID)
	newSub := portalSub("521", "dave@example.test")
	if rec := f.handoff(f.claims(newSub, "dave@example.test", "")); rec.Code != http.StatusForbidden || hasCookie(rec, "token") {
		t.Fatalf("after the window: %d %s", rec.Code, rec.Body.String())
	}
	if f.auditWithReason(auditEventPortalLoginRefused, "relink_window_expired") != 1 {
		t.Fatal("expired window not audited")
	}
	if ok, _ := f.users.LinkPortalWithoutCredential(f.ctx, u.ID, newSub, nil); ok {
		t.Fatal("store bound after the window")
	}

	kept, err := store.NewSessionsStore(f.d).Create(f.ctx, u.ID, uuid.NewString(), uuid.NewString(), "127.0.0.1", "test", "", "", time.Now().Add(time.Hour), false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if rec := unlink(u.ID); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "reopened") {
		t.Fatalf("unlink again reopens the window: %d %s", rec.Code, rec.Body.String())
	}
	if st, err := store.NewSessionsStore(f.d).GetAuthState(f.ctx, kept.ID, u.ID); err != nil || st == nil {
		t.Fatalf("reopening revoked a session: %v", err)
	}
	if f.auditNow(auditEventUserPortalReopened) != 1 {
		t.Fatal("reopen not audited as its own event")
	}
	if rec := f.handoff(f.claims(newSub, "dave@example.test", "")); !signedIn(rec) {
		t.Fatalf("inside the reopened window: %d %s", rec.Code, rec.Body.String())
	}
	after := f.reload(u.ID)
	if after.PortalSubject == nil || *after.PortalSubject != newSub || after.PortalRelinkUntil != nil || after.PortalRelinkEmail != nil {
		t.Fatalf("binding %v, window %v %v", after.PortalSubject, after.PortalRelinkUntil, after.PortalRelinkEmail)
	}

	t.Run("the window belongs to the email the account had at the unlink", func(t *testing.T) {
		v := f.create("erin", "erin@example.test", false, false, true)
		f.bind(v, portalSub("530", "erin@example.test"))
		if rec := unlink(v.ID); rec.Code != http.StatusOK {
			t.Fatalf("unlink: %d", rec.Code)
		}
		f.exec(`UPDATE users SET email = 'mallory@example.test' WHERE id = $1`, v.ID)
		if rec := f.handoff(f.claims(portalSub("531", "mallory@example.test"), "mallory@example.test", "")); rec.Code != http.StatusForbidden || hasCookie(rec, "token") {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
		if f.reload(v.ID).PortalSubject != nil {
			t.Fatal("bound under a changed email")
		}
	})

	t.Run("a never-linked account is not affected", func(t *testing.T) {
		w := f.create("frank", "frank@example.test", false, false, true)
		if rec := f.handoff(f.claims(portalSub("540", "frank@example.test"), "frank@example.test", "")); !signedIn(rec) {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
		if f.reload(w.ID).PortalSubject == nil {
			t.Fatal("not bound")
		}
	})
}

func TestFirstPasswordForAPortalOnlyAccount(t *testing.T) {
	f := newPortalFixture(t)
	put := func(u *models.User, sessionID string, body map[string]string) *httptest.ResponseRecorder {
		b, _ := json.Marshal(body)
		ctx := context.WithValue(context.WithValue(f.ctx, middleware.UserIDKey, u.ID), middleware.TokenIssuedAtKey, time.Now().Unix())
		if sessionID != "" {
			ctx = context.WithValue(ctx, middleware.SessionIDKey, sessionID)
		}
		rec := httptest.NewRecorder()
		f.auth.ChangePassword(rec, httptest.NewRequest(http.MethodPut, "/api/v1/auth/change-password", bytes.NewReader(b)).WithContext(ctx))
		return rec
	}
	owner := f.create("owner", "owner@example.test", false, false, true)
	f.bind(owner, portalSub("550", "owner@example.test"))
	if userToResponse(f.reload(owner.ID), nil)["can_set_first_password"] != true {
		t.Fatal("flag false for a portal-only account")
	}
	if rec := put(owner, "", map[string]string{"newPassword": hardeningPassword}); rec.Code != http.StatusForbidden {
		t.Fatalf("without a session: %d %s", rec.Code, rec.Body.String())
	}
	if rec := put(owner, "sess-1", map[string]string{"newPassword": "short"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("policy: %d %s", rec.Code, rec.Body.String())
	}
	sessions := store.NewSessionsStore(f.d)
	keep, err := sessions.Create(f.ctx, owner.ID, uuid.NewString(), uuid.NewString(), "127.0.0.1", "test", "", "", time.Now().Add(time.Hour), false, nil)
	if err != nil {
		t.Fatal(err)
	}
	other, err := sessions.Create(f.ctx, owner.ID, uuid.NewString(), uuid.NewString(), "127.0.0.1", "test", "", "", time.Now().Add(time.Hour), false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if rec := put(owner, keep.ID, map[string]string{"newPassword": hardeningPassword}); rec.Code != http.StatusOK {
		t.Fatalf("first password: %d %s", rec.Code, rec.Body.String())
	}
	if st, err := sessions.GetAuthState(f.ctx, keep.ID, owner.ID); err != nil || st == nil {
		t.Fatalf("current session ended: %v", err)
	}
	if st, err := sessions.GetAuthState(f.ctx, other.ID, owner.ID); err == nil && st != nil {
		t.Fatal("other session survived")
	}
	after := f.reload(owner.ID)
	if after.PasswordHash == nil || bcrypt.CompareHashAndPassword([]byte(*after.PasswordHash), []byte(hardeningPassword)) != nil {
		t.Fatal("password not stored")
	}
	if f.auditNow(auditEventFirstPasswordSet) != 1 {
		t.Fatal("not audited")
	}
	if userToResponse(after, nil)["can_set_first_password"] != false {
		t.Fatal("flag still true")
	}
	if rec := put(after, "sess-1", map[string]string{"newPassword": "Another-Horse-9!"}); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Current password is required") {
		t.Fatalf("second set without the current password: %d %s", rec.Code, rec.Body.String())
	}
	if err := f.users.SetFirstPasswordRevoking(f.ctx, owner.ID, keep.ID, time.Now(), "x", store.AccessRevocation{}, store.AuditEntry{Event: auditEventFirstPasswordSet}); err != store.ErrPasswordAlreadySet {
		t.Fatalf("store second set: %v", err)
	}

	for _, tc := range []struct{ username, bind string }{
		{"oidcuser", `UPDATE users SET oidc_sub = 'idp|g', oidc_provider = 'https://idp.example.test' WHERE id = $1`},
		{"discorduser", `UPDATE users SET discord_id = '777' WHERE id = $1`},
	} {
		u := f.create(tc.username, tc.username+"@example.test", false, false, true)
		f.exec(tc.bind, u.ID)
		if userToResponse(f.reload(u.ID), nil)["can_set_first_password"] != false {
			t.Fatal("flag true for an SSO account")
		}
		if rec := put(u, "sess-2", map[string]string{"newPassword": hardeningPassword}); rec.Code != http.StatusBadRequest || f.reload(u.ID).PasswordHash != nil {
			t.Fatalf("SSO account: %d %s", rec.Code, rec.Body.String())
		}
	}
}

func TestPortalSwitchKeepsAWayInForASuperadmin(t *testing.T) {
	f := newPortalFixture(t)
	c := f.claims(portalSub("560", "solo@example.test"), "solo@example.test", "")
	c.Owner = true
	if rec := f.handoff(c); !signedIn(rec) {
		t.Fatalf("owner: %d", rec.Code)
	}
	owner, err := f.users.GetByPortalSubject(f.ctx, portalSub("560", "solo@example.test"))
	if err != nil {
		t.Fatal(err)
	}
	put := func(enabled bool) *httptest.ResponseRecorder {
		ctx := context.WithValue(context.WithValue(f.ctx, middleware.UserIDKey, owner.ID), middleware.UserRoleKey, "superadmin")
		body := `{"portal_signin_enabled":false}`
		if enabled {
			body = `{"portal_signin_enabled":true}`
		}
		rec := httptest.NewRecorder()
		f.ph.UpdateSettings(rec, httptest.NewRequest(http.MethodPut, "/api/v1/auth/portal/settings", strings.NewReader(body)).WithContext(ctx))
		return rec
	}
	enabled := func() bool {
		s, err := f.ph.settings.GetFirst(f.ctx)
		if err != nil {
			t.Fatal(err)
		}
		return s.PortalSigninEnabled
	}
	if rec := put(false); rec.Code != http.StatusConflict || !enabled() {
		t.Fatalf("only superadmin has no other way in: %d %s", rec.Code, rec.Body.String())
	}
	inactive := f.create("old", "old@example.test", true, false, false)
	f.exec(`UPDATE users SET role = 'superadmin' WHERE id = $1`, inactive.ID)
	if rec := put(false); rec.Code != http.StatusConflict || !enabled() {
		t.Fatalf("an inactive superadmin with a password does not count: %d", rec.Code)
	}
	sso := f.create("sso", "sso@example.test", false, false, true)
	f.exec(`UPDATE users SET role = 'superadmin', oidc_sub = 'idp|s', oidc_provider = 'https://idp.example.test' WHERE id = $1`, sso.ID)
	if rec := put(false); rec.Code != http.StatusConflict || !enabled() {
		t.Fatalf("an SSO binding counts only while SSO is usable: %d", rec.Code)
	}
	f.ssoOn(false)
	f.auth.audit = nil
	if rec := put(false); rec.Code != http.StatusOK || enabled() {
		t.Fatalf("another superadmin signs in with SSO: %d %s", rec.Code, rec.Body.String())
	}
	if f.auditNow(auditEventPortalSettingChanged) != 1 {
		t.Fatal("change not audited in the same transaction")
	}
	if rec := put(true); rec.Code != http.StatusOK || !enabled() {
		t.Fatalf("turning it back on: %d", rec.Code)
	}
}

func TestPortalLinkAuditIsWrittenWithTheBinding(t *testing.T) {
	f := newPortalFixture(t)
	u := f.create("gina", "gina@example.test", false, false, true)
	f.auth.audit = nil
	if rec := f.handoff(f.claims(portalSub("570", "gina@example.test"), "gina@example.test", "")); !signedIn(rec) {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	var n int
	if err := f.d.RawQueryRow(f.ctx, `SELECT count(*) FROM audit_logs WHERE event = $1 AND target_user_id = $2`, auditEventPortalLinked, u.ID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("portal_link_created rows right after the response: %d %v", n, err)
	}
}

func TestPortalCallbackWithoutRedisIsUnavailable(t *testing.T) {
	f := newPortalFixture(t)
	cookie := f.login(f.ctx)
	f.ph.handoff = store.NewPortalHandoffStore(&hostctx.RedisResolver{})
	rec := f.callback(f.ctx, cookie, f.sign(f.claims("contact:1", "x@example.test", cookie.Value)))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
}

func TestSSOEmailLinksRecheckThePortalBindingInSQL(t *testing.T) {
	f := newPortalFixture(t)
	bound := f.create("bound", "bound@example.test", false, false, true)
	f.bind(bound, portalSub("590", "bound@example.test"))
	plain := f.create("plain", "plain@example.test", false, false, true)
	withPassword := f.create("pw", "pw@example.test", true, false, true)

	if ok, err := f.users.LinkOidcByEmail(f.ctx, bound.ID, "idp|b", testIssuer, nil); ok || err != nil {
		t.Fatalf("OIDC email link on a portal account: %v %v", ok, err)
	}
	if ok, err := f.users.LinkOidcIfUnlinked(f.ctx, bound.ID, "idp|b", testIssuer, nil); ok || err != nil {
		t.Fatalf("OIDC confirmed link on a portal account: %v %v", ok, err)
	}
	f.exec(`UPDATE users SET oidc_relink_allowed_until = (NOW() AT TIME ZONE 'UTC') + interval '1 hour', oidc_relink_email = email WHERE id = $1`, bound.ID)
	if ok, err := f.users.LinkOidcByRelinkAllowance(f.ctx, bound.ID, "idp|b", testIssuer, "bound@example.test", nil); ok || err != nil {
		t.Fatalf("OIDC relink allowance on a portal account: %v %v", ok, err)
	}
	for _, u := range []*models.User{bound, withPassword} {
		if ok, err := f.users.AdoptDiscordByEmail(f.ctx, u.ID, "d-"+u.Username, u.Username, nil); ok || err != nil {
			t.Fatalf("Discord adoption of %s: %v %v", u.Username, ok, err)
		}
	}
	if ok, err := f.users.LinkOidcByEmail(f.ctx, plain.ID, "idp|p", testIssuer, nil); !ok || err != nil {
		t.Fatalf("OIDC email link on a plain account: %v %v", ok, err)
	}
	other := f.create("other", "other@example.test", false, false, true)
	if ok, err := f.users.AdoptDiscordByEmail(f.ctx, other.ID, "d-other", "other", nil); !ok || err != nil {
		t.Fatalf("Discord adoption of a plain account: %v %v", ok, err)
	}
	if after := f.reload(bound.ID); after.OidcSub != nil || after.DiscordID != nil {
		t.Fatalf("portal account gained %v %v", after.OidcSub, after.DiscordID)
	}
}

func TestOIDCPendingLinkGoesStaleOnAPortalBinding(t *testing.T) {
	f := newPortalFixture(t)
	ctx := context.Background()
	oh := &OidcHandler{cfg: &config.Config{}, users: f.users, auth: f.auth, oidcStore: f.oh.oidcStore, entries: map[string]*oidcContextEntry{"": {
		resolved: &config.ResolvedOidcConfig{IssuerURL: testIssuer, DefaultRole: "user"}, client: &oidc.Client{}, configuredValid: true, expiresAt: time.Now().Add(time.Hour)}}}
	u := f.create("jade", "jade@example.test", true, false, true)
	info := &oidc.UserInfo{Issuer: testIssuer, Sub: "idp|jade", Email: "jade@example.test", EmailVerified: true}
	got, failURL := oh.resolveOidcUser(ctx, info)
	if got == nil || failURL != oidcConfirmLinkPath {
		t.Fatalf("got %v %q", got, failURL)
	}
	rec := httptest.NewRecorder()
	oh.startPendingLink(rec, httptest.NewRequest(http.MethodGet, "/api/v1/auth/oidc/callback", nil).WithContext(ctx), got, info, "")
	var pending *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == oidcPendingLinkCookie && c.Value != "" {
			pending = c
		}
	}
	if pending == nil {
		t.Fatal("no pending-link cookie")
	}
	f.bind(u, portalSub("591", "jade@example.test"))
	req := httptest.NewRequest(http.MethodGet, oidcPendingLinkPath, nil).WithContext(ctx)
	req.AddCookie(pending)
	out := httptest.NewRecorder()
	oh.PendingLink(out, req)
	if out.Code != http.StatusGone {
		t.Fatalf("%d %s", out.Code, out.Body.String())
	}
	if f.reload(u.ID).OidcSub != nil {
		t.Fatal("linked")
	}
}
