package accountlink

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/accountlink/accountlinktest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func (f *fixture) connect(ctx context.Context, userID, contact, cookie string) string {
	f.t.Helper()
	v, err := f.s.Connect(ctx, LinkRequest{UserID: userID, Contact: contact, Uses: bothUses, SessionID: "s", Assertion: "jwt"}, cookie)
	if err != nil {
		f.t.Fatal(err)
	}
	return v
}

func (f *fixture) wantBrowser(what string, ctx context.Context, userID, cookie string, known bool) {
	f.t.Helper()
	if _, err := f.s.CheckBrowser(ctx, userID, cookie); (err == nil) != known || (!known && !errors.Is(err, ErrBrowserUnknown)) {
		f.t.Errorf("%s: %v, want known %v", what, err, known)
	}
}

func TestBrowserProofIsCheckedInEveryPart(t *testing.T) {
	f := newTicketFixture(t)
	good := f.connect(f.a, "u1", testContact, "")
	f.connect(f.a, "u2", "contact:2", "")
	f.connect(f.b, "u1", testContact, "")
	key := f.row(f.a, "u1").BrowserKey
	made := func(user, contact, key string) string {
		v, err := f.s.proveBrowser(f.a, user, contact, key)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	flip := func(s string) string {
		last := "0"
		if strings.HasSuffix(s, "0") {
			last = "1"
		}
		return s[:len(s)-1] + last
	}
	f.wantBrowser("the proof itself", f.a, "u1", good, true)
	f.wantBrowser("the same parts", f.a, "u1", made("u1", testContact, key), true)
	for name, cookie := range map[string]string{
		"none": "", "garbage": "x", "altered": flip(good), "cut off": good[:len(good)-2], "another user": made("u2", testContact, key), "another contact": made("u1", "contact:2", key),
		"another key": made("u1", testContact, "k"), "no key": made("u1", testContact, ""), "a sealed token": f.row(f.a, "u1").AccessTokenEnc,
	} {
		f.wantBrowser(name, f.a, "u1", cookie, false)
	}
	f.wantBrowser("copied to another user", f.a, "u2", good, false)
	f.edit(f.b, func(c *memContext) { c.links["u1"].BrowserKey = key })
	f.wantBrowser("copied to another context with the same key", f.b, "u1", good, false)
}

func TestBrowserProofEndsAfter180DaysWhateverItsUse(t *testing.T) {
	f := newTicketFixture(t)
	cookie := f.connect(f.a, "u1", testContact, "")
	st, err := f.s.Status(f.a, Viewer{UserID: "u1", Uses: bothUses, Browser: cookie})
	if err != nil || st.Me.BrowserUntil == nil {
		t.Fatalf("%+v, %v", st.Me, err)
	}
	until := *st.Me.BrowserUntil
	f.advance(BrowserProofFor - time.Minute)
	f.wantBrowser("the last minute", f.a, "u1", cookie, true)
	if st, err := f.s.Status(f.a, Viewer{UserID: "u1", Uses: bothUses, Browser: cookie}); err != nil || st.Me.BrowserUntil == nil || !st.Me.BrowserUntil.Equal(until) {
		t.Errorf("use moved the end: %+v, %v", st.Me, err)
	}
	f.advance(2 * time.Minute)
	f.wantBrowser("after 180 days", f.a, "u1", cookie, false)

	late := newTicketFixture(t)
	late.connect(late.a, "u1", testContact, "")
	late.advance(time.Hour)
	future := late.proof(late.a, "u1")
	late.advance(-time.Hour)
	late.wantBrowser("issued in the future", late.a, "u1", future, false)
}

func TestConnectingAgainOnlyMarksTheBrowser(t *testing.T) {
	f := newTicketFixture(t)
	first := f.connect(f.a, "u1", testContact, "")
	before, calls := *f.row(f.a, "u1"), f.portal.Total()
	second := f.connect(f.a, "u1", testContact, "")
	f.wantBrowser("first browser", f.a, "u1", first, true)
	f.wantBrowser("second browser", f.a, "u1", second, true)
	after := *f.row(f.a, "u1")
	if f.portal.Total() != calls || after.GrantID != before.GrantID || after.RefreshTokenEnc != before.RefreshTokenEnc || after.BrowserKey != before.BrowserKey {
		t.Errorf("%d calls, link %+v", f.portal.Total()-calls, after)
	}
	if f.auditCount(f.a, eventBrowserProved) != 1 {
		t.Error("not in the audit log")
	}
	if _, err := f.s.Billing(f.a, f.who(f.a, "u1"), 1); err != nil {
		t.Error(err)
	}
}

func TestOneConnectFromAnUnknownBrowserAddsTheMissingScopes(t *testing.T) {
	f := newTicketFixture(t)
	first, err := f.s.Connect(f.a, LinkRequest{UserID: "u1", Contact: testContact, Uses: Uses{Billing: true}, Assertion: "jwt"}, "")
	if err != nil {
		t.Fatal(err)
	}
	key := f.row(f.a, "u1").BrowserKey
	second := f.connect(f.a, "u1", testContact, "")
	if l := f.row(f.a, "u1"); f.portal.Count("/oauth/token") != 2 || strings.Join(l.Scopes, " ") != "plan billing tickets" || l.BrowserKey != key {
		t.Errorf("link %+v", l)
	}
	f.wantBrowser("the browser from before", f.a, "u1", first, true)
	f.wantBrowser("the new browser", f.a, "u1", second, true)
}

func TestAPortalThatIsAwayDoesNotKeepABrowserUnknown(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		code   string
		known  bool
		marks  bool
	}{
		"away, unknown browser":    {503, "temporarily_unavailable", false, true},
		"away, known browser":      {503, "temporarily_unavailable", true, false},
		"refused, unknown browser": {403, "access_denied", false, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newTicketFixture(t)
			first, err := f.s.Connect(f.a, LinkRequest{UserID: "u1", Contact: testContact, Uses: Uses{Billing: true}, Assertion: "jwt"}, "")
			if err != nil {
				t.Fatal(err)
			}
			if !tc.known {
				first = ""
			}
			f.portal.Refuse("/oauth/token", tc.status, tc.code, -1)
			proof, err := f.s.Connect(f.a, LinkRequest{UserID: "u1", Contact: testContact, Uses: bothUses, Assertion: "jwt"}, first)
			if (err == nil) != tc.marks || (proof != "") != tc.marks {
				t.Fatalf("proof %q, %v", proof, err)
			}
			if tc.marks {
				f.wantBrowser(name, f.a, "u1", proof, true)
			}
		})
	}
}

func TestAnEndedLinkIsRenewed(t *testing.T) {
	f := newTicketFixture(t)
	first := f.connect(f.a, "u1", testContact, "")
	f.edit(f.a, func(c *memContext) {
		c.links["u1"].Status, c.links["u1"].AccountLinkTokens = store.AccountLinkReconnect, store.AccountLinkTokens{}
	})
	f.connect(f.a, "u1", testContact, "")
	if f.portal.Count("/oauth/token") != 2 || f.row(f.a, "u1").Status != store.AccountLinkLinked {
		t.Error("an ended link was not renewed")
	}
	f.wantBrowser("after the same contact came back", f.a, "u1", first, true)
}

func TestAvailableIsWhatThePortalOffers(t *testing.T) {
	f := newFixture(t)
	want := func(what, list string) {
		t.Helper()
		st, err := f.s.Status(f.a, Viewer{UserID: "u1", Uses: Uses{Support: true}})
		if err != nil || asJSON(t, st.Me.Available) != list {
			t.Errorf("%s: %s, want %s, %v", what, asJSON(t, st.Me.Available), list, err)
		}
	}
	f.portal.Refuse("/meta", 500, "server_error", 1)
	want("the portal has not answered yet", `[]`)
	f.advance(metaRetry)
	want("tickets are switched off", `["billing"]`)
	f.portal.SetMeta(metaWithTickets)
	want("before the next look", `["billing"]`)
	f.advance(metaFresh)
	waitFor(t, func() bool {
		st, err := f.s.Status(f.a, Viewer{UserID: "u1", Uses: Uses{Support: true}})
		return err == nil && asJSON(t, st.Me.Available) == `["billing","tickets"]`
	})
}

func TestTwoBrowsersConnectingAtTheSameMoment(t *testing.T) {
	for name, linked := range map[string]bool{"first link": false, "already linked": true} {
		t.Run(name, func(t *testing.T) {
			f := newTicketFixture(t)
			want := 1
			if linked {
				f.connect(f.a, "u1", testContact, "")
			}
			release := f.portal.Hold("/oauth/token")
			defer release()
			type result struct {
				proof string
				err   error
			}
			done := make(chan result, 2)
			for range 2 {
				go func() {
					v, err := f.s.Connect(f.a, LinkRequest{UserID: "u1", Contact: testContact, Uses: bothUses, SessionID: "s", Assertion: "jwt"}, "")
					done <- result{v, err}
				}()
			}
			waitFor(t, func() bool { return f.portal.Count("/oauth/token") == want })
			time.Sleep(200 * time.Millisecond)
			release()
			for range 2 {
				r := accountlinktest.Receive(t, "the connection", done)
				if r.err != nil {
					t.Fatal(r.err)
				}
				f.wantBrowser(name, f.a, "u1", r.proof, true)
			}
			if n := f.portal.Count("/oauth/token"); n != want || f.portal.LiveGrants() != 1 {
				t.Errorf("%d token calls, %d live grants", n, f.portal.LiveGrants())
			}
		})
	}
}

func TestAnotherContactForgetsEveryBrowser(t *testing.T) {
	f := newTicketFixture(t)
	first := f.connect(f.a, "u1", testContact, "")
	second := f.connect(f.a, "u1", "contact:2", first)
	f.wantBrowser("the first contact's browser", f.a, "u1", first, false)
	f.wantBrowser("the second contact's browser", f.a, "u1", second, true)
	third := f.connect(f.a, "u1", testContact, first)
	f.wantBrowser("the first contact's old proof", f.a, "u1", first, false)
	f.wantBrowser("the first contact's new proof", f.a, "u1", third, true)
}

func TestLinksFromBeforeTheMigrationKnowNoBrowser(t *testing.T) {
	f := newTicketFixture(t)
	f.link(f.a, "u1")
	f.edit(f.a, func(c *memContext) { c.links["u1"].ContactSubject = "" })
	key := f.row(f.a, "u1").BrowserKey
	blank, err := f.s.proveBrowser(f.a, "u1", "", key)
	if err != nil {
		t.Fatal(err)
	}
	f.wantBrowser("no contact", f.a, "u1", blank, false)
	cookie := f.connect(f.a, "u1", testContact, "")
	f.wantBrowser("connected", f.a, "u1", cookie, true)
	if f.row(f.a, "u1").BrowserKey == key {
		t.Error("the key of an unknown contact was kept")
	}
}

func TestProveAtSignIn(t *testing.T) {
	f := newTicketFixture(t)
	req := LinkRequest{UserID: "u1", Contact: testContact, Uses: bothUses, Assertion: "jwt"}
	lost, key, err := f.s.ProveAtSignIn(f.a, "u1", testContact, "")
	if err != nil || key == "" {
		t.Fatalf("key %q, %v", key, err)
	}
	if _, err := f.s.CheckBrowser(f.a, "u1", lost); !errors.Is(err, ErrNotLinked) {
		t.Errorf("before the link is saved: %v", err)
	}
	f.edit(f.a, func(c *memContext) { c.saveErr = store.ErrAccountLinkSession })
	req.BrowserKey = key
	if err := f.s.Link(f.a, req); err == nil {
		t.Fatal("saved")
	}
	f.edit(f.a, func(c *memContext) { c.saveErr = nil })
	f.connect(f.a, "u1", testContact, lost)
	f.wantBrowser("a proof whose link was never saved", f.a, "u1", lost, false)

	f.edit(f.a, func(c *memContext) { clear(c.links) })
	cookie, key, err := f.s.ProveAtSignIn(f.a, "u1", testContact, "")
	if err != nil {
		t.Fatal(err)
	}
	req.BrowserKey = key
	if err := f.s.Link(f.a, req); err != nil {
		t.Fatal(err)
	}
	f.wantBrowser("the first sign-in", f.a, "u1", cookie, true)
	calls := f.portal.Total()
	again, key, err := f.s.ProveAtSignIn(f.a, "u1", testContact, "")
	if err != nil || key != "" || f.portal.Total() != calls {
		t.Errorf("key %q, %v, %d calls", key, err, f.portal.Total()-calls)
	}
	f.wantBrowser("the next sign-in", f.a, "u1", again, true)
	f.wantBrowser("the first browser", f.a, "u1", cookie, true)
	other, _, err := f.s.ProveAtSignIn(f.a, "u1", "contact:2", "")
	if err != nil {
		t.Fatal(err)
	}
	f.wantBrowser("another contact", f.a, "u1", other, false)
}

func TestSigningInTwiceBeforeTheFirstLinkIsSaved(t *testing.T) {
	f := newTicketFixture(t)
	first, firstKey, err := f.s.ProveAtSignIn(f.a, "u1", testContact, "")
	if err != nil {
		t.Fatal(err)
	}
	second, secondKey, err := f.s.ProveAtSignIn(f.a, "u1", testContact, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{firstKey, secondKey} {
		if err := f.s.Link(f.a, LinkRequest{UserID: "u1", Contact: testContact, BrowserKey: key, Uses: bothUses, Assertion: "jwt"}); err != nil {
			t.Fatal(err)
		}
	}
	if n := f.portal.Count("/oauth/token"); n != 1 {
		t.Errorf("%d token calls", n)
	}
	f.wantBrowser("the sign-in whose link was saved", f.a, "u1", first, true)
	f.wantBrowser("the other sign-in", f.a, "u1", second, false)
	f.wantBrowser("the other sign-in after one Connect", f.a, "u1", f.connect(f.a, "u1", testContact, second), true)
	f.wantBrowser("the first browser still", f.a, "u1", first, true)
}

func TestProveAtSignInNeedsALinkThatCanWork(t *testing.T) {
	for name, edit := range map[string]func(*Service){
		"switched off": func(s *Service) { s.cfg.Enabled = false }, "self-hosted": func(s *Service) { s.cfg.MultiContext = false },
		"weak key": func(s *Service) { s.cfg.WeakKey = "weak" }, "no key": func(s *Service) { s.enc = nil }, "no hand-off": func(s *Service) { s.cfg.HandoffReady = false },
	} {
		f := newTicketFixture(t)
		f.link(f.a, "u1")
		edit(f.s)
		if proof, key, err := f.s.ProveAtSignIn(f.a, "u1", testContact, ""); proof != "" || key != "" || !errors.Is(err, ErrNotLinked) {
			t.Errorf("%s: %q, %q, %v", name, proof, key, err)
		}
	}
}

func TestTheBrowserKeyNeverReachesALog(t *testing.T) {
	calls := map[string]func(*fixture, Person) error{
		"billing": func(f *fixture, who Person) error { _, err := f.s.Billing(f.a, who, 1); return err },
		"tickets": func(f *fixture, who Person) error { _, err := f.s.Tickets(f.a, who, TicketQuery{}); return err },
		"ticket":  func(f *fixture, who Person) error { _, err := f.s.Ticket(f.a, who, "T-2652-0007"); return err },
		"refresh": func(f *fixture, who Person) error { _, err := f.s.token(f.a, who, ""); return err },
		"replace": func(f *fixture, who Person) error {
			_, err := f.s.token(f.a, who, f.portal.AccessToken(f.row(f.a, "u1").GrantID))
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			f := newTicketFixture(t)
			var logs bytes.Buffer
			f.s.log = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
			f.link(f.a, "u1")
			who := f.who(f.a, "u1")
			if name == "refresh" {
				f.edit(f.a, func(c *memContext) { c.links["u1"].AccessExpiresAt = time.Time{} })
			}
			f.s.client = nil
			if err := call(f, who); err == nil {
				t.Fatal("nothing panicked")
			}
			if !strings.Contains(logs.String(), "panicked") || !strings.Contains(logs.String(), "u1") {
				t.Errorf("the panic is not in the log: %s", logs.String())
			}
			if strings.Contains(logs.String(), who.BrowserKey) {
				t.Errorf("the key is in the log: %s", logs.String())
			}
		})
	}
}

func TestAnotherContactsWarmCacheStaysClosed(t *testing.T) {
	f := newTicketFixture(t)
	f.connect(f.a, "u1", testContact, "")
	old := f.who(f.a, "u1")
	f.connect(f.a, "u1", "contact:2", "")
	now := f.who(f.a, "u1")
	for name, call := range map[string]func(Person) error{
		"billing": func(who Person) error { _, err := f.s.Billing(f.a, who, 1); return err },
		"tickets": func(who Person) error { _, err := f.s.Tickets(f.a, who, TicketQuery{}); return err },
	} {
		if err := call(now); err != nil {
			t.Fatal(err)
		}
		calls := f.portal.Total()
		if err := call(now); err != nil || f.portal.Total() != calls {
			t.Fatalf("%s: the cache is not warm: %v", name, err)
		}
		if err := call(old); !errors.Is(err, ErrBrowserUnknown) || f.portal.Total() != calls {
			t.Errorf("%s: %v, %d calls", name, err, f.portal.Total()-calls)
		}
	}
	if err := f.s.StillKnown(f.a, now); err != nil {
		t.Errorf("the present key: %v", err)
	}
	if err := f.s.StillKnown(f.a, old); !errors.Is(err, ErrBrowserUnknown) {
		t.Errorf("an old key: %v", err)
	}
	f.edit(f.a, func(c *memContext) { delete(c.links, "u1") })
	if err := f.s.StillKnown(f.a, now); !errors.Is(err, ErrBrowserUnknown) {
		t.Errorf("a deleted link: %v", err)
	}
}

func TestAnEmptyKeyOwnsNothing(t *testing.T) {
	if (Person{UserID: "u1"}).owns(&store.AccountLinkUser{UserID: "u1"}) {
		t.Error("an empty key matched an empty key")
	}
}

func TestTwoContactsNeverShareACall(t *testing.T) {
	for path, call := range map[string]func(*fixture, Person) error{
		"/tickets":             func(f *fixture, who Person) error { _, err := f.s.Tickets(f.a, who, TicketQuery{}); return err },
		"/tickets/T-2652-0007": func(f *fixture, who Person) error { _, err := f.s.Ticket(f.a, who, "T-2652-0007"); return err },
	} {
		t.Run(path, func(t *testing.T) {
			f := newTicketFixture(t)
			f.connect(f.a, "u1", testContact, "")
			release := f.portal.Hold(path)
			defer release()
			first, second := make(chan error, 1), make(chan error, 1)
			old := f.who(f.a, "u1")
			go func() { first <- call(f, old) }()
			waitFor(t, func() bool { return f.portal.Count(path) == 1 })
			f.connect(f.a, "u1", "contact:2", "")
			now := f.who(f.a, "u1")
			go func() { second <- call(f, now) }()
			waitFor(t, func() bool { return f.portal.Count(path) == 2 })
			release()
			if err := accountlinktest.Receive(t, "the first contact", first); !errors.Is(err, ErrBrowserUnknown) {
				t.Errorf("the first contact: %v", err)
			}
			if err := accountlinktest.Receive(t, "the second contact", second); err != nil {
				t.Errorf("the second contact: %v", err)
			}
		})
	}
}

func TestALinkThatEndsWhileThePortalIsAwayProvesNothing(t *testing.T) {
	f := newTicketFixture(t)
	if _, err := f.s.Connect(f.a, LinkRequest{UserID: "u1", Contact: testContact, Uses: Uses{Billing: true}, Assertion: "jwt"}, ""); err != nil {
		t.Fatal(err)
	}
	calls := f.portal.Count("/oauth/token")
	f.portal.Refuse("/oauth/token", 503, "temporarily_unavailable", -1)
	release := f.portal.Hold("/oauth/token")
	defer release()
	type result struct {
		proof string
		err   error
	}
	done := make(chan result, 1)
	go func() {
		proof, err := f.s.Connect(f.a, LinkRequest{UserID: "u1", Contact: testContact, Uses: bothUses, Assertion: "jwt"}, "")
		done <- result{proof, err}
	}()
	waitFor(t, func() bool { return f.portal.Count("/oauth/token") > calls })
	f.edit(f.a, func(c *memContext) { delete(c.links, "u1") })
	release()
	if r := accountlinktest.Receive(t, "the connection", done); r.proof != "" || r.err == nil {
		t.Errorf("proof %q, %v", r.proof, r.err)
	}
}
