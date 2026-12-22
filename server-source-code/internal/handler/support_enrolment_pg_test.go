package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/accountlink"
	"github.com/PatchMon/PatchMon/server-source-code/internal/accountlink/accountlinktest"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func newJoinPGFixture(t *testing.T) *linkPGFixture {
	t.Helper()
	f := newLinkPGFixture(t)
	f.portal.SetMeta(`{"enabled":true,"contract":1,"scopes":["plan","billing","tickets"]}`)
	resolver, rr := &hostctx.DBResolver{Default: f.d}, &hostctx.RedisResolver{Default: f.redis()}
	audit := store.NewAuditLogsStore(resolver)
	f.links = accountlink.NewService(accountlink.Config{Enabled: true, Joining: true, MultiContext: true, HandoffReady: true, PortalOrigin: f.portal.URL(), ProductVersion: "2.2.0", HTTP: f.portal.Client()},
		f.store, f.proofs, audit, f.enc, rr, nil)
	f.h = NewAccountLinkHandler(f.links, f.ph, store.NewPortalHandoffStore(rr), store.NewUsersStore(resolver), store.NewSessionsStore(resolver), store.NewPermissionsStore(resolver), audit, true, nil)
	f.ph.WithAccountLink(f.h)
	return f
}

func (f *linkPGFixture) joinCall(h http.HandlerFunc, u *models.User, sessionID, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)).WithContext(as(f.ctx, u.ID, sessionID)))
	return rec
}

const typedCode = `{"code":"` + accountlinktest.RightCode + `"}`

func (f *linkPGFixture) setBy(u *models.User, value string) {
	f.t.Helper()
	f.exec(`UPDATE users SET email_set_by = $2 WHERE id = $1`, u.ID, value)
}

func TestAccountChangeWhileACodeIsCheckedSavesNothing(t *testing.T) {
	probe := newJoinPGFixture(t)
	for name := range accountChanges(probe, probe.boss) {
		t.Run(name, func(t *testing.T) {
			f := newJoinPGFixture(t)
			u := f.linkable(name)
			f.setBy(u, store.EmailSetByAdmin)
			session := f.session(u.ID)
			if rec := f.joinCall(f.h.StartEnrolment, u, session, ""); rec.Code != http.StatusAccepted {
				t.Fatalf("start: %d %s", rec.Code, rec.Body)
			}
			release := f.portal.Hold("/enrolments/confirm")
			defer release()
			done := make(chan *httptest.ResponseRecorder, 1)
			go func() { done <- f.joinCall(f.h.ConfirmEnrolment, u, session, typedCode) }()
			eventually(t, "confirm started", func() bool { return f.portal.Count("/enrolments/confirm") == 1 })
			if err := accountChanges(f, u)[name](); err != nil {
				t.Fatal(err)
			}
			release()
			if rec := accountlinktest.Receive(t, "confirm", done); (rec.Code != http.StatusUnauthorized && rec.Code != http.StatusConflict) || len(rec.Result().Cookies()) != 0 {
				t.Errorf("confirm: %d %s", rec.Code, rec.Body)
			}
			if f.link(u.ID) != nil || f.portal.LiveGrants() != 0 {
				t.Errorf("linked %v, %d live grants", f.link(u.ID) != nil, f.portal.LiveGrants())
			}
		})
	}
}

func TestATechieJoinsAndTheirOwnAddressWaits(t *testing.T) {
	f := newJoinPGFixture(t)
	u := f.create("sam", "sam@example.test", true, false, true)
	f.setBy(u, store.EmailSetByAdmin)
	session := f.session(u.ID)
	if err := f.users.UpdateProfile(f.ctx, u.ID, store.ProfileChanges{Email: &u.Email, SetFirstName: true}); err != nil {
		t.Fatal(err)
	}
	join := func(want int) {
		t.Helper()
		if rec := f.joinCall(f.h.StartEnrolment, u, session, ""); rec.Code != http.StatusAccepted {
			t.Fatalf("start: %d %s", rec.Code, rec.Body)
		}
		rec := f.joinCall(f.h.ConfirmEnrolment, u, session, typedCode)
		if rec.Code != want {
			t.Fatalf("confirm: %d %s, want %d", rec.Code, rec.Body, want)
		}
		if want != http.StatusOK {
			return
		}
		c := browserCookieIn(rec, f.ctx, u.ID)
		if c == nil {
			t.Fatal("no browser cookie")
		}
		if err := f.browserCheck(u.ID, c); err != nil {
			t.Errorf("the browser is not known: %v", err)
		}
	}
	join(http.StatusOK)
	first := f.link(u.ID)
	if got := strings.Join(first.Scopes, " "); got != "plan tickets" {
		t.Errorf("scopes %q", got)
	}
	join(http.StatusOK)
	if again := f.link(u.ID); again.GrantID == first.GrantID || again.BrowserKey != first.BrowserKey {
		t.Errorf("a new browser: grant %s then %s, same key %v", first.GrantID, again.GrantID, again.BrowserKey == first.BrowserKey)
	}

	email := "sam.lee@example.test"
	if err := f.users.UpdateProfile(f.ctx, u.ID, store.ProfileChanges{Email: &email}); err != nil {
		t.Fatal(err)
	}
	join(http.StatusAccepted)
	f.exec(`DELETE FROM users WHERE id = $1`, u.ID)
	if err := f.links.Outbox(f.ctx); err != nil {
		t.Fatal(err)
	}
	for _, e := range f.portal.Enrolments() {
		if e.Status == "awaiting_owner" || e.Status == "code_sent" {
			t.Errorf("still open: %+v", e)
		}
	}
	if found := f.storedAnywhere(accountlinktest.RightCode); len(found) != 0 {
		t.Errorf("the code is stored in %v", found)
	}
}

func TestSSOSaysWhoSetTheEmailOnlyWhenItWasVerified(t *testing.T) {
	for _, verified := range []bool{true, false} {
		want := store.EmailSetBySelf
		if verified {
			want = store.EmailSetBySSOVerified
		}
		f := newFirstLinkFixture(t)
		f.oh.entries[""].resolved.TrustUnverifiedEmail = true
		info := f.info("new-sub", "new@corp.test")
		info.EmailVerified = verified
		made, failURL := f.oh.resolveOidcUser(f.ctx, info)
		if made == nil || failURL != "" {
			t.Fatalf("%v %q", made, failURL)
		}
		if got := strVal(f.reload(made).EmailSetBy, ""); got != want {
			t.Errorf("new user, verified %v: %q", verified, got)
		}

		u := f.create("own", "own@corp.test", true, false, true)
		info = f.info("own-sub", "own@corp.test")
		info.EmailVerified = verified
		if got, failURL := f.oh.resolveOidcUser(f.ctx, info); got == nil || failURL != oidcConfirmLinkPath {
			t.Fatalf("%v %q", got, failURL)
		}
		rec := httptest.NewRecorder()
		f.oh.startPendingLink(rec, httptest.NewRequest(http.MethodGet, "/api/v1/auth/oidc/callback", nil), u, info, "")
		_, pending, _ := f.oh.loadPendingLink(withCookies(rec))
		if pending == nil || pending.EmailVerified != verified {
			b, _ := json.Marshal(pending)
			t.Errorf("a link that waits for a confirmation, verified %v: %s", verified, b)
		}
	}
}

func withCookies(rec *httptest.ResponseRecorder) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	for _, c := range rec.Result().Cookies() {
		r.AddCookie(c)
	}
	return r
}

func TestAPortalSignInKeepsABrowserKnownByCode(t *testing.T) {
	for _, saved := range []bool{true, false} {
		f := newJoinPGFixture(t)
		u := f.linkable("")
		f.setBy(u, store.EmailSetByAdmin)
		session := f.session(u.ID)
		if rec := f.joinCall(f.h.StartEnrolment, u, session, ""); rec.Code != http.StatusAccepted {
			t.Fatalf("start: %d %s", rec.Code, rec.Body)
		}
		before := browserCookieIn(f.joinCall(f.h.ConfirmEnrolment, u, session, typedCode), f.ctx, u.ID)
		if err := f.browserCheck(u.ID, before); err != nil {
			t.Fatal(err)
		}
		grant := f.link(u.ID).GrantID
		if !saved {
			f.portal.Refuse("/oauth/token", http.StatusForbidden, "access_denied", 1)
		}
		signIn := httptest.NewRequest(http.MethodPost, "/", nil).WithContext(f.ctx)
		signIn.AddCookie(before)
		rec := httptest.NewRecorder()
		f.h.AfterSignIn(rec, signIn, f.reload(u.ID), session, "contact:1", "jwt")
		after := browserCookieIn(rec, f.ctx, u.ID)
		eventually(t, "the background link", func() bool { return f.portal.Count("/oauth/token") == 1 })
		if saved {
			eventually(t, "saved", func() bool { return f.link(u.ID).GrantID != grant })
		}
		if err := f.browserCheck(u.ID, after); err != nil {
			t.Errorf("link saved %v: %v", saved, err)
		}
		if err := f.browserCheck(u.ID, before); (err == nil) == saved {
			t.Errorf("link saved %v, the cookie from before: %v", saved, err)
		}
	}
}
