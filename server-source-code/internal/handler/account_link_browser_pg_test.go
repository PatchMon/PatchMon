package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"

	"github.com/PatchMon/PatchMon/server-source-code/internal/accountlink"
	"github.com/PatchMon/PatchMon/server-source-code/internal/accountlink/accountlinktest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func (f *linkPGFixture) browserCheck(userID string, c *http.Cookie) error {
	if c == nil {
		return errors.New("no browser cookie")
	}
	_, err := f.links.CheckBrowser(f.ctx, userID, c.Value)
	return err
}

// connectAgain links the user as contact:1 whatever happened to the account, and returns the new proof.
func (f *linkPGFixture) connectAgain(userID string) string {
	f.t.Helper()
	f.exec(`UPDATE users SET is_active = true, tfa_enrolment_required = false WHERE id = $1`, userID)
	u := f.reload(userID)
	proof, err := f.links.Connect(f.ctx, accountlink.LinkRequest{UserID: u.ID, SessionID: f.session(u.ID), Email: u.Email, PortalSubject: u.PortalSubject,
		Contact: "contact:1", Assertion: "jwt", Uses: accountlink.Uses{Billing: true}}, "")
	if err != nil {
		f.t.Fatal(err)
	}
	return proof
}

func TestAccountChangesForgetEveryBrowser(t *testing.T) {
	changes := func(f *linkPGFixture, u *models.User) map[string]func() error {
		m := accountChanges(f, u)
		delete(m, "deleted")
		m["SSO linked"] = func() error {
			_, err := f.d.Exec(f.ctx, `UPDATE users SET oidc_sub = 'sso-2', oidc_provider = 'oidc' WHERE id = $1`, u.ID)
			return err
		}
		m["Discord linked"] = func() error { return f.users.UpdateDiscordLink(f.ctx, u.ID, "d-1", "ana", nil) }
		return m
	}
	probe := newLinkPGFixture(t)
	for name := range changes(probe, probe.boss) {
		t.Run(name, func(t *testing.T) {
			f := newLinkPGFixture(t)
			u := f.linkable(name)
			first := accountlinktest.Receive(t, "the connection", f.connect(u))
			cookie := browserCookieIn(first, f.ctx, u.ID)
			if err := f.browserCheck(u.ID, cookie); err != nil {
				t.Fatalf("connect: %v", err)
			}
			if err := changes(f, u)[name](); err != nil {
				t.Fatal(err)
			}
			if err := f.browserCheck(u.ID, cookie); !errors.Is(err, accountlink.ErrNotLinked) {
				t.Errorf("after the change: %v", err)
			}
			proof := f.connectAgain(u.ID)
			if err := f.browserCheck(u.ID, cookie); !errors.Is(err, accountlink.ErrBrowserUnknown) {
				t.Errorf("the old browser after connecting again: %v", err)
			}
			if _, err := f.links.CheckBrowser(f.ctx, u.ID, proof); err != nil {
				t.Errorf("the new browser: %v", err)
			}
		})
	}
}

func TestOwnPasswordChangeKeepsTheBrowserKnown(t *testing.T) {
	f := newLinkPGFixture(t)
	u := f.linkable("")
	cookie := browserCookieIn(accountlinktest.Receive(t, "the connection", f.connect(u)), f.ctx, u.ID)
	if err := f.users.UpdatePasswordRevoking(f.ctx, u.ID, "hash", store.AccessRevocation{Sessions: true, MCP: store.MCPAuditEntry{Detail: "password_changed"}}); err != nil {
		t.Fatal(err)
	}
	if err := f.browserCheck(u.ID, cookie); err != nil {
		t.Error(err)
	}
}

func TestPortalSignInMarksTheBrowser(t *testing.T) {
	f := newLinkPGFixture(t)
	u := f.linkable("")
	first, _ := f.signInWith("contact:1", u.Email)
	eventually(t, "linked", func() bool { return f.link(u.ID) != nil })
	exchanges := f.portal.Count("/oauth/token")
	second, _ := f.signInWith("contact:1", u.Email)
	for name, rec := range map[string]*httptest.ResponseRecorder{"first": first, "second": second} {
		if !signedIn(rec) {
			t.Fatalf("%s sign-in: %d %s", name, rec.Code, rec.Body)
		}
		if err := f.browserCheck(u.ID, browserCookieIn(rec, f.ctx, u.ID)); err != nil {
			t.Errorf("%s browser: %v", name, err)
		}
	}
	if f.portal.Count("/oauth/token") != exchanges {
		t.Error("the second sign-in exchanged again")
	}
	stranger := httptest.NewRecorder()
	f.h.Billing(stranger, httptest.NewRequest(http.MethodGet, "/", nil).WithContext(as(f.ctx, u.ID, "s")))
	wantCode(t, stranger, http.StatusForbidden, "browser_unknown")
}

func TestFailedFirstLinkLeavesTheBrowserUnknown(t *testing.T) {
	f := newLinkPGFixture(t)
	u := f.linkable("")
	f.portal.Refuse("/oauth/token", http.StatusForbidden, "access_denied", 1)
	rec, _ := f.signInWith("contact:1", u.Email)
	if !signedIn(rec) {
		t.Fatalf("sign-in: %d %s", rec.Code, rec.Body)
	}
	cookie := browserCookieIn(rec, f.ctx, u.ID)
	eventually(t, "refused", func() bool { return f.portal.Count("/oauth/token") == 1 })
	if err := f.browserCheck(u.ID, cookie); !errors.Is(err, accountlink.ErrNotLinked) {
		t.Errorf("without a link: %v", err)
	}
	proof := f.connectAgain(u.ID)
	if err := f.browserCheck(u.ID, cookie); !errors.Is(err, accountlink.ErrBrowserUnknown) {
		t.Errorf("after another browser connected: %v", err)
	}
	if _, err := f.links.CheckBrowser(f.ctx, u.ID, proof); err != nil {
		t.Error(err)
	}
}

func TestPortalSignInIsUnchangedWhileTheLinkIsOff(t *testing.T) {
	f := newLinkPGFixture(t)
	u := f.linkable("")
	answer := func() (string, []string) {
		rec, _ := f.signInWith("contact:1", u.Email)
		var names []string
		for _, c := range rec.Result().Cookies() {
			names = append(names, c.Name)
		}
		return rec.Body.String(), names
	}
	f.h.links = accountlink.NewService(accountlink.Config{MultiContext: true, HandoffReady: true}, f.store, f.proofs, nil, f.enc, nil, nil)
	offBody, offCookies := answer()
	f.ph.WithAccountLink(nil)
	body, cookies := answer()
	if offBody != body || strings.Join(offCookies, " ") != strings.Join(cookies, " ") {
		t.Errorf("off: %s %v\nwithout the handler: %s %v", offBody, offCookies, body, cookies)
	}
	if f.link(u.ID) != nil {
		t.Error("linked while off")
	}
}

func TestTwoFactorAfterThePortalLeavesTheBrowserUnknown(t *testing.T) {
	f := newLinkPGFixture(t)
	u := f.create("ana", "ana@example.test", true, true, true)
	f.bind(u, "contact:1")
	if rec := accountlinktest.Receive(t, "the connection", f.connect(u)); rec.Code != http.StatusOK {
		t.Fatalf("connect: %d %s", rec.Code, rec.Body)
	}
	billing := func(proof *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/", nil).WithContext(as(f.ctx, u.ID, "s"))
		if proof != nil {
			r.AddCookie(proof)
		}
		rec := httptest.NewRecorder()
		f.h.Billing(rec, r)
		return rec
	}

	first, _ := f.signInWith("contact:1", u.Email)
	var asked struct {
		RequiresTfa bool   `json:"requiresTfa"`
		Ticket      string `json:"tfaTicket"`
	}
	if err := json.Unmarshal(first.Body.Bytes(), &asked); err != nil || !asked.RequiresTfa || asked.Ticket == "" {
		t.Fatalf("sign-in: %d %s", first.Code, first.Body)
	}
	if browserCookieIn(first, f.ctx, u.ID) != nil {
		t.Error("marked before 2FA")
	}
	code, err := totp.GenerateCode(f.secret, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(VerifyTfaRequest{Token: code, TfaTicket: asked.Ticket})
	second := httptest.NewRecorder()
	f.auth.VerifyTfa(second, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(string(body))).WithContext(f.ctx))
	if second.Code != http.StatusOK || !hasCookie(second, "token") {
		t.Fatalf("2FA: %d %s", second.Code, second.Body)
	}
	wantCode(t, billing(browserCookieIn(second, f.ctx, u.ID)), http.StatusForbidden, "browser_unknown")

	third := accountlinktest.Receive(t, "the connection", f.connect(u))
	if rec := billing(browserCookieIn(third, f.ctx, u.ID)); rec.Code != http.StatusOK {
		t.Errorf("after Connect: %d %s", rec.Code, rec.Body)
	}
}

func TestConnectingAsAnotherContactForgetsEveryBrowser(t *testing.T) {
	f := newLinkPGFixture(t)
	u := f.create("ana", "ana@example.test", true, false, true)
	connect := func(contact string) string {
		t.Helper()
		proof, err := f.links.Connect(f.ctx, accountlink.LinkRequest{UserID: u.ID, SessionID: f.session(u.ID), Email: u.Email,
			Contact: contact, Assertion: "jwt", Uses: accountlink.Uses{Billing: true}}, "")
		if err != nil {
			t.Fatal(err)
		}
		return proof
	}
	first := connect("contact:1")
	second := connect("contact:2")
	if _, err := f.links.CheckBrowser(f.ctx, u.ID, first); !errors.Is(err, accountlink.ErrBrowserUnknown) {
		t.Errorf("the first contact's browser: %v", err)
	}
	if _, err := f.links.CheckBrowser(f.ctx, u.ID, second); err != nil {
		t.Errorf("the second contact's browser: %v", err)
	}
}
