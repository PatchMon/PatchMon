package accountlink

import (
	"errors"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/accountlink/accountlinktest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const metaWithPortalLinks = `{"enabled":true,"contract":1,"scopes":["plan","billing","tickets","portal_link"]}`

// newScopeFixture has u1 linked before portal links were switched on, and the browser they linked in.
func newScopeFixture(t *testing.T) (f *fixture, first string) {
	t.Helper()
	f = newTicketFixture(t)
	first = f.connect(f.a, "u1", testContact, "")
	f.s.cfg.PortalLinks = true
	f.portal.SetMeta(metaWithPortalLinks)
	f.s.recheckMeta()
	f.s.meta.known = false
	return f, first
}

func portalScopeRequest(contact string) LinkRequest {
	return LinkRequest{UserID: "u1", Contact: contact, Uses: bothUses, SessionID: "s", Assertion: "jwt"}
}

var exchangeAnswers = map[string]struct {
	status int
	code   string
	marks  bool
}{
	"link disabled":  {503, "link_disabled", true},
	"invalid scope":  {400, "invalid_scope", true},
	"proof required": {403, "proof_required", true},
	"server pending": {403, "server_pending", true},
	"rate limited":   {429, "rate_limited", true},
	"busy":           {503, "temporarily_unavailable", true},
	"broken":         {500, "server_error", true},
	"not known":      {400, "something_new", true},
	"access denied":  {403, "access_denied", false},
	"invalid grant":  {400, "invalid_grant", false},
	// The credential is dropped, which ends the link itself.
	"invalid client": {401, "invalid_client", false},
}

func TestConnectForThePortalLinkScopeAlone(t *testing.T) {
	for name, tc := range exchangeAnswers {
		for _, known := range []bool{false, true} {
			t.Run(name, func(t *testing.T) {
				f, first := newScopeFixture(t)
				before := *f.row(f.a, "u1")
				calls := f.portal.Count("/oauth/token")
				f.portal.Refuse("/oauth/token", tc.status, tc.code, -1)
				cookie := ""
				if known {
					cookie = first
				}
				proof, err := f.s.Connect(f.a, portalScopeRequest(testContact), cookie)
				if f.portal.Count("/oauth/token") == calls {
					t.Fatal("nothing was exchanged")
				}
				if (err == nil) != tc.marks || (proof != "") != tc.marks {
					t.Fatalf("proof %q, %v, want marked %v", proof, err, tc.marks)
				}
				if !tc.marks {
					return
				}
				f.wantBrowser("this browser", f.a, "u1", proof, true)
				f.wantBrowser("the first browser", f.a, "u1", first, true)
				if after := *f.row(f.a, "u1"); after.GrantID != before.GrantID || after.RefreshTokenEnc != before.RefreshTokenEnc || after.Status != store.AccountLinkLinked {
					t.Errorf("the link changed: %+v", after)
				}
			})
		}
	}
}

func TestAMissingFeatureStillReportsTheRefusal(t *testing.T) {
	for name, tc := range exchangeAnswers {
		f := newTicketFixture(t)
		if _, err := f.s.Connect(f.a, LinkRequest{UserID: "u1", Contact: testContact, Uses: Uses{Billing: true}, Assertion: "jwt"}, ""); err != nil {
			t.Fatal(err)
		}
		f.portal.Refuse("/oauth/token", tc.status, tc.code, -1)
		away := name == "rate limited" || name == "busy" || name == "broken"
		if proof, err := f.s.Connect(f.a, portalScopeRequest(testContact), ""); (err == nil) != away || (proof != "") != away {
			t.Errorf("%s: proof %q, %v", name, proof, err)
		}
	}
}

func TestAFailedExchangeMarksNothingWithoutTheSameLiveLink(t *testing.T) {
	for name, change := range map[string]func(*memContext){
		"gone":              func(c *memContext) { delete(c.links, "u1") },
		"another contact's": func(c *memContext) { c.links["u1"].ContactSubject, c.links["u1"].BrowserKey = "contact:2", "other" },
		"ended": func(c *memContext) {
			c.links["u1"].Status, c.links["u1"].AccountLinkTokens = store.AccountLinkReconnect, store.AccountLinkTokens{}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f, _ := newScopeFixture(t)
			calls := f.portal.Count("/oauth/token")
			f.portal.Refuse("/oauth/token", 503, "link_disabled", -1)
			release := f.portal.Hold("/oauth/token")
			defer release()
			type result struct {
				proof string
				err   error
			}
			done := make(chan result, 1)
			go func() {
				proof, err := f.s.Connect(f.a, portalScopeRequest(testContact), "")
				done <- result{proof, err}
			}()
			waitFor(t, func() bool { return f.portal.Count("/oauth/token") > calls })
			f.edit(f.a, change)
			release()
			if r := accountlinktest.Receive(t, "the connection", done); r.proof != "" || !errors.Is(r.err, ErrDisabled) {
				t.Errorf("proof %q, %v", r.proof, r.err)
			}
		})
	}
}

func TestAnotherContactIsNeverMarkedAfterAFailedExchange(t *testing.T) {
	f, first := newScopeFixture(t)
	f.portal.Refuse("/oauth/token", 503, "link_disabled", -1)
	if proof, err := f.s.Connect(f.a, portalScopeRequest("contact:2"), first); proof != "" || err == nil {
		t.Errorf("proof %q, %v", proof, err)
	}
}

func TestAnEndedSessionIsNeverMarked(t *testing.T) {
	for _, cause := range []error{store.ErrAccountLinkSession, store.ErrAccountLinkUserChanged} {
		f, _ := newScopeFixture(t)
		f.edit(f.a, func(c *memContext) { c.saveErr = cause })
		if proof, err := f.s.Connect(f.a, portalScopeRequest(testContact), ""); proof != "" || !errors.Is(err, cause) {
			t.Errorf("proof %q, %v, want %v", proof, err, cause)
		}
	}
}

func TestSignInIsMarkedWhateverTheExchangeAnswers(t *testing.T) {
	for name, tc := range exchangeAnswers {
		if name == "invalid client" {
			continue
		}
		f, first := newScopeFixture(t)
		f.portal.Refuse("/oauth/token", tc.status, tc.code, -1)
		cookie, key, err := f.s.ProveAtSignIn(f.a, "u1", testContact)
		if err != nil || key != "" {
			t.Fatalf("%s: key %q, %v", name, key, err)
		}
		before := f.row(f.a, "u1").GrantID
		if needed, err := f.s.NeedsLink(f.a, "u1", bothUses); err != nil || !needed {
			t.Fatalf("%s: needed %v, %v", name, needed, err)
		}
		if err := f.s.Link(f.a, portalScopeRequest(testContact)); err == nil {
			t.Fatalf("%s: linked", name)
		}
		f.wantBrowser(name+", this sign-in", f.a, "u1", cookie, true)
		f.wantBrowser(name+", the first browser", f.a, "u1", first, true)
		if l := f.row(f.a, "u1"); l.GrantID != before || l.Status != store.AccountLinkLinked {
			t.Errorf("%s: the link changed: %+v", name, l)
		}
	}
}
