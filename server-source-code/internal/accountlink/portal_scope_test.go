package accountlink

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/accountlink/accountlinktest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const metaWithPortalLinks = `{"enabled":true,"contract":1,"scopes":["plan","billing","tickets","portal_link"],"screens":["invoices"]}`

// newScopeFixture has u1 linked before portal links were switched on, and the browser they linked in.
func newScopeFixture(t *testing.T) (f *fixture, first string) {
	t.Helper()
	f = newTicketFixture(t)
	first = f.connect(f.a, "u1", testContact, "")
	f.s.cfg.PortalLinks = true
	f.offer(metaWithPortalLinks)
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

func TestConnectMarksNothingWhenTheNewLinkIsNotSaved(t *testing.T) {
	for _, cause := range []error{store.ErrAccountLinkSession, store.ErrAccountLinkUserChanged, store.ErrAccountLinkChanged, errors.New("no database")} {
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
		cookie, key, err := f.s.ProveAtSignIn(f.a, "u1", testContact, "")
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

func (f *fixture) offer(meta string) {
	f.portal.SetMeta(meta)
	f.s.recheckMeta()
	f.s.meta.known = false
}

func (f *fixture) needs(what string, want bool) {
	f.t.Helper()
	if got, err := f.s.NeedsLink(f.a, "u1", bothUses); err != nil || got != want {
		f.t.Errorf("%s: needs a link %v, want %v, %v", what, got, want, err)
	}
}

func TestPortalLinksThatAreNotOfferedCauseNoExchange(t *testing.T) {
	for name, meta := range map[string]string{
		"scope not listed": `{"enabled":true,"contract":1,"scopes":["plan","billing","tickets"],"screens":["invoices"]}`,
		"no screens":       `{"enabled":true,"contract":1,"scopes":["plan","billing","tickets","portal_link"],"screens":[]}`,
		"screens missing":  `{"enabled":true,"contract":1,"scopes":["plan","billing","tickets","portal_link"]}`,
	} {
		f, first := newScopeFixture(t)
		f.offer(meta)
		calls := f.portal.Count("/oauth/token")
		for range 2 {
			f.connect(f.a, "u1", testContact, "")
			f.connect(f.a, "u1", testContact, first)
			f.needs(name, false)
		}
		if n := f.portal.Count("/oauth/token") - calls; n != 0 {
			t.Errorf("%s: %d token calls", name, n)
		}
	}
}

func TestSignedInButtonsNeedScreensNotOnlyTheScope(t *testing.T) {
	f, _ := newScopeFixture(t)
	f.connect(f.a, "u1", testContact, "")
	shown := func() string {
		st, err := f.status(f.a, Viewer{UserID: "u1", Uses: bothUses})
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(st.Me.Scopes, " ")
	}
	if got := shown(); got != "plan billing tickets portal_link" {
		t.Errorf("switched on: %q", got)
	}
	f.offer(`{"enabled":true,"contract":1,"scopes":["plan","billing","tickets","portal_link"],"screens":[]}`)
	if got := shown(); got != "plan billing tickets" {
		t.Errorf("switched off at the portal: %q", got)
	}
}

func TestAScopeThePortalDoesNotGiveIsNotAskedForAgain(t *testing.T) {
	for name, given := range map[string]string{"no billing role": "plan tickets portal_link", "joined by code": "plan tickets"} {
		t.Run(name, func(t *testing.T) {
			f := newTicketFixture(t)
			f.s.cfg.PortalLinks = true
			f.offer(metaWithPortalLinks)
			f.portal.GrantScope(given)
			first := f.connect(f.a, "u1", testContact, "")
			grant, calls := f.row(f.a, "u1").GrantID, f.portal.Count("/oauth/token")
			for range 3 {
				f.needs("sign-in", false)
				if err := f.s.Link(f.a, portalScopeRequest(testContact)); err != nil {
					t.Fatal(err)
				}
				f.wantBrowser("another browser", f.a, "u1", f.connect(f.a, "u1", testContact, ""), true)
			}
			if n := f.portal.Count("/oauth/token") - calls; n != 0 || f.row(f.a, "u1").GrantID != grant {
				t.Errorf("%d token calls, grant %s, was %s", n, f.row(f.a, "u1").GrantID, grant)
			}

			f.portal.GrantScope("")
			f.connect(f.a, "u1", testContact, first)
			if got := strings.Join(f.row(f.a, "u1").Scopes, " "); got != "plan billing tickets portal_link" {
				t.Errorf("after pressing Connect for it: %q", got)
			}
			f.needs("everything held", false)
		})
	}
}

func TestADeclinedScopeIsTriedAgainAfterAMonthAndANewOneAtOnce(t *testing.T) {
	f := newTicketFixture(t)
	f.portal.GrantScope("plan tickets")
	f.connect(f.a, "u1", testContact, "")
	f.needs("just declined", false)
	f.s.cfg.PortalLinks = true
	f.offer(metaWithPortalLinks)
	f.needs("a scope offered since", true)
	if err := f.s.Link(f.a, portalScopeRequest(testContact)); err != nil {
		t.Fatal(err)
	}
	f.needs("both declined", false)
	f.advance(declinedPortalLinkFor - time.Hour)
	f.needs("23 hours later", false)
	f.advance(2 * time.Hour)
	f.needs("portal links, a day later", true)
	f.s.cfg.PortalLinks = false
	f.needs("billing, a day later", false)
	f.advance(declinedFor - declinedPortalLinkFor - 2*time.Hour)
	f.needs("billing, just before a month", false)
	f.advance(2 * time.Hour)
	f.needs("billing, a month later", true)
}

func TestOnlyWhatWasDeclinedIsRemembered(t *testing.T) {
	f := newTicketFixture(t)
	f.portal.GrantScope("plan tickets")
	f.connect(f.a, "u1", testContact, "")
	f.needs("billing was declined", false)
	f.edit(f.a, func(c *memContext) { c.links["u1"].Scopes = []string{ScopePlan} })
	f.needs("tickets were given, and withdrawn since", true)
}

func TestADeclinedScopeBelongsToOneGrantInOneContext(t *testing.T) {
	f := newTicketFixture(t)
	f.portal.GrantScope("plan tickets")
	f.connect(f.a, "u1", testContact, "")
	declined := *f.row(f.a, "u1")
	needs := func(ctx context.Context, user string) bool {
		t.Helper()
		got, err := f.s.NeedsLink(ctx, user, bothUses)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	f.portal.GrantScope("")
	f.connect(f.a, "u2", "contact:2", "")
	f.connect(f.b, "u1", testContact, "")
	for _, c := range []struct {
		ctx  context.Context
		user string
	}{{f.a, "u2"}, {f.b, "u1"}} {
		f.edit(c.ctx, func(m *memContext) { m.links[c.user].Scopes = []string{ScopePlan, ScopeTickets} })
	}
	f.edit(f.b, func(m *memContext) { m.links["u1"].GrantID = declined.GrantID })
	if needs(f.a, "u1") || !needs(f.a, "u2") || !needs(f.b, "u1") {
		t.Errorf("declined %v, another user %v, another context %v", needs(f.a, "u1"), needs(f.a, "u2"), needs(f.b, "u1"))
	}
}

func TestAKnownBrowserDoesNotAskForADeclinedPortalLink(t *testing.T) {
	f, first := newScopeFixture(t)
	f.portal.GrantScope("plan billing tickets")
	f.connect(f.a, "u1", testContact, "")
	calls := f.portal.Count("/oauth/token")
	f.connect(f.a, "u1", testContact, first)
	if n := f.portal.Count("/oauth/token") - calls; n != 0 {
		t.Errorf("%d token calls", n)
	}
}

func TestMalformedScreensMeanNoPortalLinksAndNothingElse(t *testing.T) {
	for _, screens := range []string{`"invoices"`, `{"invoices":true}`, `7`, `null`, `[1,2]`, `[["invoices"]]`, `true`} {
		f := newTicketFixture(t)
		f.s.cfg.PortalLinks = true
		f.offer(`{"enabled":true,"contract":1,"scopes":["plan","billing","tickets","portal_link"],"screens":` + screens + `}`)
		f.connect(f.a, "u1", testContact, "")
		if got := strings.Join(f.row(f.a, "u1").Scopes, " "); got != "plan billing tickets" {
			t.Errorf("%s: scopes %q", screens, got)
		}
		st, err := f.status(f.a, Viewer{UserID: "u1", Uses: bothUses})
		if err != nil || !st.Available || strings.Join(st.Me.Available, " ") != "billing tickets" {
			t.Errorf("%s: %+v, %v", screens, st, err)
		}
		if _, err := f.s.Billing(f.a, f.who(f.a, "u1"), 1); err != nil {
			t.Errorf("%s: %v", screens, err)
		}
	}
}

func TestASignInWhoseNewLinkIsNotSaved(t *testing.T) {
	f, first := newScopeFixture(t)
	cookie, _, err := f.s.ProveAtSignIn(f.a, "u1", testContact, "")
	if err != nil {
		t.Fatal(err)
	}
	f.edit(f.a, func(c *memContext) { c.saveErr = errors.New("no database") })
	if err := f.s.Link(f.a, portalScopeRequest(testContact)); !errors.Is(err, errNotSaved) {
		t.Fatal(err)
	}
	f.edit(f.a, func(c *memContext) { c.saveErr = nil; c.links["u1"].AccessExpiresAt = time.Time{} })
	if _, err := f.s.Billing(f.a, f.who(f.a, "u1"), 1); !errors.Is(err, ErrReconnect) {
		t.Errorf("the ended grant: %v", err)
	}
	f.connect(f.a, "u1", testContact, "")
	f.wantBrowser("this sign-in", f.a, "u1", cookie, true)
	f.wantBrowser("the first browser", f.a, "u1", first, true)
}

func TestALinkSwitchedOffAtThePortalIsNotAskedAgain(t *testing.T) {
	f, _ := newScopeFixture(t)
	f.portal.Refuse("/oauth/token", 503, "link_disabled", -1)
	f.needs("before", true)
	if err := f.s.Link(f.a, portalScopeRequest(testContact)); !errors.Is(err, ErrDisabled) {
		t.Fatal(err)
	}
	f.needs("switched off", false)
	if reason, err := f.s.Unavailable(f.a); reason != ReasonPortalOff || err != nil {
		t.Errorf("reason %q, %v", reason, err)
	}
}
