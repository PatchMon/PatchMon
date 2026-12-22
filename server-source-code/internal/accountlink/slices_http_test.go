package accountlink_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/accountlink"
)

const openRequest = `{"screen":"raise_request"}`

// newBothSite has joining with a code and signed-in portal links switched on, here and at the portal.
func newBothSite(t *testing.T) *site {
	s := newJoinSite(t)
	s.LogTo(&s.logs)
	s.SwitchPortalLinks(true)
	s.Portal.SetMeta(withLinks)
	return s
}

func (s *site) needs(what, user string, want bool) {
	s.t.Helper()
	if got, err := s.Service.NeedsLink(s.A, user, accountlink.Uses{Billing: true, Support: true}); err != nil || got != want {
		s.t.Errorf("%s: needs a link %v, want %v, %v", what, got, want, err)
	}
}

func TestALinkMadeByCodeNeverHoldsPortalLinks(t *testing.T) {
	s := newBothSite(t)
	s.Portal.GrantScope("plan billing tickets portal_link")
	b := s.browser()
	b.join(hostA, "sam")
	check := func(what string) {
		t.Helper()
		if got := s.Scopes(s.A, "sam"); got != "plan tickets" {
			t.Errorf("%s: stored %q", what, got)
		}
		if body := b.do(hostA, "sam", http.MethodGet, "/status", nil).Body.String(); !strings.Contains(body, `"scopes":["plan","tickets"]`) || strings.Contains(body, "portal_link") {
			t.Errorf("%s: %s", what, body)
		}
		wantRefusal(t, what, b.open(hostA, "sam", openRequest), http.StatusConflict, "insufficient_scope")
	}
	check("joined")
	s.Advance(20 * time.Minute)
	b.tickets("after a refresh", hostA, "sam", 200, "T-2652-0007")
	check("after a refresh")
	if n := s.Portal.Count("/portal-links"); n != 0 {
		t.Errorf("%d calls for a portal link", n)
	}
}

func TestAPortalSignInReplacesALinkMadeByCode(t *testing.T) {
	uses := accountlink.Uses{Billing: true, Support: true}
	for name, tc := range map[string]struct {
		links bool
		want  string
	}{"both switches": {true, "plan billing tickets portal_link"}, "joining alone": {false, "plan billing tickets"}} {
		t.Run(name, func(t *testing.T) {
			s := newBothSite(t)
			s.SwitchPortalLinks(tc.links)
			b := s.browser()
			b.join(hostA, "sam")
			signIn := func() (string, error) {
				t.Helper()
				cookie := s.Proof(s.A, "sam")
				proof, key, err := s.Service.ProveAtSignIn(s.A, "sam", "contact:9", cookie.Value)
				if err != nil {
					t.Fatal(err)
				}
				return proof, s.Service.Link(s.A, accountlink.LinkRequest{UserID: "sam", Contact: "contact:9", BrowserKey: key, Uses: uses, Assertion: "jwt"})
			}
			s.needs("joined by code", "sam", true)

			s.Portal.Refuse("/oauth/token", http.StatusBadRequest, "invalid_scope", 1)
			proof, err := signIn()
			if err == nil {
				t.Fatal("linked")
			}
			if _, err := s.Service.CheckBrowser(s.A, "sam", proof); err != nil || s.Scopes(s.A, "sam") != "plan tickets" {
				t.Errorf("after a sign-in that linked nothing: %v, %q", err, s.Scopes(s.A, "sam"))
			}
			s.needs("still joined by code", "sam", true)

			if proof, err = signIn(); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Service.CheckBrowser(s.A, "sam", proof); err != nil || s.Scopes(s.A, "sam") != tc.want {
				t.Errorf("after the sign-in: %v, %q, want %q", err, s.Scopes(s.A, "sam"), tc.want)
			}
			s.needs("signed in through the portal", "sam", false)
		})
	}
}

// The cookie of a sign-in after a code holds two proofs, and Connect has to read it when the portal cannot give the portal link scope.
func TestConnectWithTwoProofsWhenTheExchangeFails(t *testing.T) {
	uses := accountlink.Uses{Billing: true, Support: true}
	s := newBothSite(t)
	s.SwitchPortalLinks(false)
	s.browser().join(hostA, "sam")
	two, key, err := s.Service.ProveAtSignIn(s.A, "sam", "contact:9", s.Proof(s.A, "sam").Value)
	if err != nil {
		t.Fatal(err)
	}
	req := accountlink.LinkRequest{UserID: "sam", Contact: "contact:9", BrowserKey: key, Uses: uses, Assertion: "jwt"}
	if err := s.Service.Link(s.A, req); err != nil {
		t.Fatal(err)
	}
	s.SwitchPortalLinks(true)
	s.Portal.Refuse("/oauth/token", http.StatusBadRequest, "invalid_scope", -1)
	calls := s.Portal.Count("/oauth/token")
	proof, err := s.Service.Connect(s.A, req, two)
	if err != nil || s.Portal.Count("/oauth/token") != calls+1 {
		t.Fatalf("%v, %d calls", err, s.Portal.Count("/oauth/token")-calls)
	}
	for name, cookie := range map[string]string{"before": two, "after": proof} {
		if _, err := s.Service.CheckBrowser(s.A, "sam", cookie); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestAFailedConnectLeavesALinkMadeByCodeAlone(t *testing.T) {
	s := newBothSite(t)
	b := s.browser()
	b.join(hostA, "sam")
	assertion := b.assertion(hostA, "sam", "contact:9")
	s.Portal.Refuse("/oauth/token", http.StatusBadRequest, "invalid_scope", -1)
	if rec := b.complete(hostA, "sam", assertion); rec.Code == http.StatusOK {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
	b.tickets("the browser with the code", hostA, "sam", 200, "T-2652-0007")
	s.browser().tickets("another browser", hostA, "sam", 403, "browser_unknown")
	if got := s.Scopes(s.A, "sam"); got != "plan tickets" {
		t.Errorf("scopes %q", got)
	}
}

func TestConnectAfterACodeBringsPortalLinks(t *testing.T) {
	s := newBothSite(t)
	b := s.browser()
	b.join(hostA, "sam")
	b.connect(hostA, "sam", "contact:9")
	b.billing("billing", hostA, "sam", 200, "INV-1042")
	if rec := b.open(hostA, "sam", openRequest); rec.Code != http.StatusOK {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
	s.needs("connected", "sam", false)
}

func TestEachSwitchAlone(t *testing.T) {
	t.Run("joining", func(t *testing.T) {
		s := newBothSite(t)
		s.SwitchPortalLinks(false)
		b := s.browser()
		b.join(hostA, "sam")
		b.tickets("tickets", hostA, "sam", 200, "T-2652-0007")
		wantRefusal(t, "portal link", b.open(hostA, "sam", openRequest), http.StatusNotFound, "not_found")
		b.connect(hostA, "ana", "contact:1")
		if got := s.Scopes(s.A, "ana"); got != "plan billing tickets" {
			t.Errorf("scopes %q", got)
		}
	})
	t.Run("portal links", func(t *testing.T) {
		s := newLinkSite(t)
		b := s.browser()
		for _, path := range []string{"/enrolment", "/enrolment/resend", "/enrolment/confirm"} {
			b.expect(path, b.post(hostA, "ana", path, `{"code":"123456"}`), 404, "not_found")
		}
		b.connect(hostA, "ana", "contact:1")
		if rec := b.open(hostA, "ana", openRequest); rec.Code != http.StatusOK {
			t.Errorf("%d %s", rec.Code, rec.Body)
		}
		if body := b.do(hostA, "ana", http.MethodGet, "/status", nil).Body.String(); strings.Contains(body, "enrol") || !strings.Contains(body, "portal_link") {
			t.Errorf("status %s", body)
		}
	})
}
