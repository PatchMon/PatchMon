package accountlink

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/accountlink/accountlinktest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func (f *fixture) joinByCode(userID string) (cookie string) {
	f.t.Helper()
	f.s.cfg.Joining = true
	setBy := store.EmailSetByAdmin
	r := JoinRequest{UserID: userID, SessionID: "s", Email: "ana@example.com", EmailSetBy: &setBy}
	if _, err := f.s.StartEnrolment(f.a, r); err != nil {
		f.t.Fatal(err)
	}
	j, err := f.s.ConfirmEnrolment(f.a, r, accountlinktest.RightCode)
	if err != nil {
		f.t.Fatal(err)
	}
	return j.Browser
}

func TestAPortalSignInAfterACode(t *testing.T) {
	for _, saved := range []bool{true, false} {
		f := newTicketFixture(t)
		byCodeProof := f.joinByCode("u1")
		signIn := func(current string) (string, error) {
			cookie, key, err := f.s.ProveAtSignIn(f.a, "u1", testContact, current)
			if err != nil || key == "" {
				t.Fatalf("key %q, %v", key, err)
			}
			f.wantBrowser("while the link is being saved", f.a, "u1", cookie, current != "")
			parts := strings.Split(cookie, proofSeparator)
			f.wantBrowser("the new key on the old link", f.a, "u1", parts[len(parts)-1], false)
			return cookie, f.s.Link(f.a, LinkRequest{UserID: "u1", Contact: testContact, BrowserKey: key, Uses: bothUses, Assertion: "jwt"})
		}
		if !saved {
			f.portal.Refuse("/oauth/token", http.StatusForbidden, "access_denied", 2)
			stranger, err := signIn("")
			if err == nil {
				t.Fatal("linked")
			}
			f.wantBrowser("a browser that was not known", f.a, "u1", stranger, false)
			once, err := signIn(byCodeProof)
			if err == nil {
				t.Fatal("linked")
			}
			f.wantBrowser("the link failed", f.a, "u1", once, true)
			twice, err := signIn(once)
			if err != nil {
				t.Fatal(err)
			}
			if n := strings.Count(twice, proofSeparator); n != 1 {
				t.Errorf("the cookie grows: %d separators", n)
			}
			f.wantBrowser("the next sign-in", f.a, "u1", twice, true)
			f.wantBrowser("the sign-in that failed", f.a, "u1", once, false)
			continue
		}
		cookie, err := signIn(byCodeProof)
		if err != nil {
			t.Fatal(err)
		}
		f.wantBrowser("saved", f.a, "u1", cookie, true)
		f.wantBrowser("the old key on the new link", f.a, "u1", byCodeProof, false)
		kept, key, err := f.s.ProveAtSignIn(f.a, "u1", testContact, cookie)
		if err != nil || key != "" || strings.Contains(kept, proofSeparator) {
			t.Errorf("a later sign-in: key %q, cookie %q, %v", key, kept, err)
		}
		f.wantBrowser("a later sign-in", f.a, "u1", kept, true)
		f.edit(f.a, func(c *memContext) { c.links["u1"].BrowserKey = "another" })
		f.wantBrowser("every browser forgotten", f.a, "u1", cookie, false)
	}

	f := newTicketFixture(t)
	proof := f.joinByCode("u1")
	cookie, key, err := f.s.ProveAtSignIn(f.a, "u1", testContact, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.s.Link(f.a, LinkRequest{UserID: "u1", Contact: testContact, BrowserKey: key, Uses: bothUses, Assertion: "jwt"}); err != nil {
		t.Fatal(err)
	}
	f.wantBrowser("not known before, link saved", f.a, "u1", cookie, true)
	f.wantBrowser("three proofs", f.a, "u1", proof+proofSeparator+cookie+proofSeparator+cookie, false)
	f.wantBrowser("a proof of another link next to nothing", f.a, "u1", proof+proofSeparator, false)

	f = newTicketFixture(t)
	f.link(f.a, "u1")
	if cookie, _, err := f.s.ProveAtSignIn(f.a, "u1", "contact:2", f.proof(f.a, "u1")); err != nil || strings.Contains(cookie, proofSeparator) {
		t.Errorf("a link made by the portal keeps its old proof: %v", err)
	}
}

func TestCleaningUpAStartOutlivesItsTime(t *testing.T) {
	f := newTicketFixture(t)
	f.s.cfg.Joining = true
	ctx, cancel := context.WithCancel(f.a)
	f.edit(f.a, func(c *memContext) { c.saveErr = context.DeadlineExceeded })
	f.st.duringSave = cancel
	if _, err := f.s.startEnrolment(ctx, JoinRequest{UserID: "u1", SessionID: "s", Email: "ana@example.com"}); err == nil {
		t.Fatal("saved")
	}
	if rows, err := f.st.DueRevocations(f.a, 5); err != nil || len(rows) != 1 || rows[0].EnrolmentID == "" {
		t.Errorf("%+v, %v", rows, err)
	}
}
