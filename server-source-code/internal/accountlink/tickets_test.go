package accountlink

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/accountlink/accountlinktest"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const metaWithTickets = `{"enabled":true,"contract":1,"scopes":["plan","billing","tickets"]}`

func newTicketFixture(t *testing.T) *fixture {
	f := newFixture(t)
	f.portal.SetMeta(metaWithTickets)
	f.portal.SetSupport(readNow(f, accountlinktest.FreeCover))
	f.portal.SetTickets(readNow(f, `{"tickets":[`+accountlinktest.OneTicket+`],"page":1,"per_page":20,"total":3,"support":`+accountlinktest.PaidCover+`}`))
	return f
}

const coverRead = "2026-12-21T23:30:00Z"

// readNow makes a cover from the examples one the portal has just read.
func readNow(f *fixture, body string) string {
	return strings.ReplaceAll(body, coverRead, f.now().Format(time.RFC3339))
}

func (f *fixture) now() time.Time { return f.s.now().UTC().Truncate(time.Second) }

func asJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestCoverForAnybodyInTheContext(t *testing.T) {
	f := newTicketFixture(t)
	v, err := f.s.Cover(f.a)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"unknown":false,"plan":"cloud_free","included":true,"best_effort":true,"unlimited":false,"allowed":6,"used":8,"over":2,"period_start":"2026-03-14","period_end":"2027-03-13","joins_open":true,"as_of":"` + f.now().Format(time.RFC3339) + `","stale":false}`
	if got := asJSON(t, v); got != want {
		t.Errorf("cover\n%s\nwant\n%s", got, want)
	}
	calls := f.portal.Count("/server")
	if again, err := f.s.Cover(f.a); err != nil || asJSON(t, again) != want || f.portal.Count("/server") != calls {
		t.Errorf("a fresh cover was read again: %v", err)
	}
	f.advance(6 * time.Minute)
	f.portal.Refuse("/server", http.StatusBadGateway, "", -1)
	if again, err := f.s.Cover(f.a); err != nil || !again.Stale || again.Used != 8 {
		t.Errorf("last known: %+v, %v", again, err)
	}
	f.s.client.guard = newBreakers(nil)
	f.advance(23*time.Hour + 58*time.Minute)
	if again, err := f.s.Cover(f.a); err == nil {
		t.Errorf("a cover older than a day was shown: %+v", again)
	}
}

func TestUnlimitedCoverHasNoAllowance(t *testing.T) {
	f := newTicketFixture(t)
	f.portal.SetSupport(readNow(f, accountlinktest.PaidCover))
	v, err := f.s.Cover(f.a)
	if err != nil || !strings.Contains(asJSON(t, v), `"unlimited":true,"allowed":null,"used":9,"over":null`) {
		t.Errorf("%s, %v", asJSON(t, v), err)
	}
}

func TestUnknownCoverStaysUnknown(t *testing.T) {
	for _, body := range []string{`{"unknown":true}`, ``} {
		f := newTicketFixture(t)
		if _, err := f.s.Cover(f.a); err != nil {
			t.Fatal(err)
		}
		f.advance(6 * time.Minute)
		f.portal.SetSupport(body)
		v, err := f.s.Cover(f.a)
		if err != nil || !v.Unknown || v.Cover != nil || strings.Contains(asJSON(t, v), "included") {
			t.Errorf("%q: %s, %v", body, asJSON(t, v), err)
		}
		f.advance(coverRetry + time.Second)
		f.portal.Refuse("/server", http.StatusBadGateway, "", -1)
		if v, err := f.s.Cover(f.a); err != nil || v.Unknown || !v.Stale {
			t.Errorf("the last known cover was lost: %+v, %v", v, err)
		}
	}
}

func TestScopesFollowPermissionsAndTheOfferedList(t *testing.T) {
	for name, tc := range map[string]struct {
		uses  Uses
		meta  string
		want  []string
		offer bool
	}{
		"billing only":                    {Uses{Billing: true}, metaWithTickets, []string{"plan", "billing"}, true},
		"support only":                    {Uses{Support: true}, metaWithTickets, []string{"plan", "tickets"}, true},
		"both":                            {bothUses, metaWithTickets, []string{"plan", "billing", "tickets"}, true},
		"both, tickets not offered":       {bothUses, `{"enabled":true,"contract":1,"scopes":["plan","billing"]}`, []string{"plan", "billing"}, true},
		"support only, nothing to gain":   {Uses{Support: true}, `{"enabled":true,"contract":1,"scopes":["plan","billing"]}`, nil, false},
		"portal has a scope nobody wants": {bothUses, `{"enabled":true,"contract":1,"scopes":["plan","billing","tickets","portal_link"]}`, []string{"plan", "billing", "tickets"}, true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newTicketFixture(t)
			f.portal.SetMeta(tc.meta)
			if need, err := f.s.NeedsLink(f.a, "u1", tc.uses); err != nil || need != tc.offer {
				t.Errorf("needs link %v, %v", need, err)
			}
			st, err := f.status(f.a, Viewer{UserID: "u1", Uses: tc.uses})
			if err != nil || st.Me.CanConnect != tc.offer {
				t.Errorf("can_connect %v, %v", st.Me.CanConnect, err)
			}
			err = f.s.Link(f.a, LinkRequest{UserID: "u1", Contact: testContact, Uses: tc.uses, SessionID: "s", Assertion: "jwt"})
			if !tc.offer {
				if err == nil || f.portal.Count("/oauth/token") != 0 {
					t.Errorf("exchanged for nothing: %v", err)
				}
				return
			}
			if err != nil || !slices.Equal(f.row(f.a, "u1").Scopes, tc.want) {
				t.Errorf("scopes %v, %v", f.row(f.a, "u1").Scopes, err)
			}
			if need, _ := f.s.NeedsLink(f.a, "u1", tc.uses); need {
				t.Error("still needs a link")
			}
		})
	}
}

func TestAnOldLinkNeedsConnectForTickets(t *testing.T) {
	f := newFixture(t)
	f.link(f.a, "u1")
	f.portal.SetMeta(metaWithTickets)
	f.advance(metaFresh)
	f.s.portalMeta(f.a)
	waitFor(t, func() bool {
		st, err := f.status(f.a, Viewer{UserID: "u1", Uses: bothUses})
		return err == nil && st.Me.CanConnect
	})
	if st, _ := f.status(f.a, Viewer{UserID: "u1", Uses: Uses{Billing: true}}); st.Me.CanConnect {
		t.Error("a billing user was asked to connect for tickets")
	}
	if _, err := f.s.Tickets(f.a, f.who(f.a, "u1"), TicketQuery{}); !errors.Is(err, ErrNeedsScope) || f.portal.Count("/tickets") != 0 {
		t.Errorf("err %v, %d calls", err, f.portal.Count("/tickets"))
	}
	if _, err := f.s.Billing(f.a, f.who(f.a, "u1"), 1); err != nil {
		t.Errorf("the old link lost billing: %v", err)
	}
	f.link(f.a, "u1")
	if _, err := f.s.Tickets(f.a, f.who(f.a, "u1"), TicketQuery{}); err != nil {
		t.Error(err)
	}
}

func TestOnePermissionNeverReachesTheOther(t *testing.T) {
	f := newTicketFixture(t)
	if err := f.s.Link(f.a, LinkRequest{UserID: "sup", Contact: testContact, Uses: Uses{Support: true}, Assertion: "jwt"}); err != nil {
		t.Fatal(err)
	}
	if err := f.s.Link(f.a, LinkRequest{UserID: "bill", Contact: testContact, Uses: Uses{Billing: true}, Assertion: "jwt"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.Billing(f.a, f.who(f.a, "sup"), 1); !errors.Is(err, ErrNeedsScope) {
		t.Errorf("billing: %v", err)
	}
	if _, err := f.s.Tickets(f.a, f.who(f.a, "bill"), TicketQuery{}); !errors.Is(err, ErrNeedsScope) {
		t.Errorf("tickets: %v", err)
	}
	if f.portal.Count("/billing")+f.portal.Count("/tickets") != 0 {
		t.Error("the portal was asked")
	}
}

func TestTicketListAndDetail(t *testing.T) {
	f := newTicketFixture(t)
	f.link(f.a, "u1")
	list, err := f.s.Tickets(f.a, f.who(f.a, "u1"), TicketQuery{State: "open", Page: 1, PerPage: 20})
	if err != nil {
		t.Fatal(err)
	}
	const ticket = `{"reference":"T-2652-0007","subject":"Host will not patch","status":"open","created_at":"2026-12-21T10:00:00Z","updated_at":"2026-12-21T11:00:00Z","can_reply":true}`
	want := fmt.Sprintf(`{"tickets":[%[1]s],"page":1,"per_page":20,"total":3,"support":{"unknown":false,"plan":"cloud_paid","included":true,"best_effort":false,"unlimited":true,"allowed":null,"used":9,"over":null,"period_start":"2026-03-14","period_end":"2027-03-13","joins_open":true,"as_of":%[2]s,"stale":false},"as_of":%[2]s,"stale":false}`, ticket, asJSON(t, list.AsOf))
	if got := asJSON(t, list); got != want {
		t.Errorf("list\n%s\nwant\n%s", got, want)
	}
	d, err := f.s.Ticket(f.a, f.who(f.a, "u1"), "T-2652-0007")
	if err != nil {
		t.Fatal(err)
	}
	want = `{"ticket":` + ticket + `,"messages":[{"id":"991","from":"you","author":"Ana Ruiz","text":"Hello","sent_at":"2026-12-21T10:00:00Z","attachments":[{"id":"77","name":"log.txt","size":5}]}]}`
	if got := asJSON(t, d); got != want {
		t.Errorf("detail\n%s\nwant\n%s", got, want)
	}
	if v, err := f.s.Cover(f.a); err != nil || v.Plan != "cloud_paid" {
		t.Errorf("the list's cover was not kept: %+v, %v", v, err)
	}
}

func TestTicketListCache(t *testing.T) {
	f := newTicketFixture(t)
	f.link(f.a, "u1")
	q := TicketQuery{State: "open", Page: 1, PerPage: 20}
	read := func() *TicketList {
		t.Helper()
		l, err := f.s.Tickets(f.a, f.who(f.a, "u1"), q)
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	first := read()
	read()
	if n := f.portal.Count("/tickets"); n != 1 {
		t.Errorf("reads = %d", n)
	}
	f.advance(2 * time.Minute)
	f.portal.Refuse("/tickets", http.StatusServiceUnavailable, codeTemporarilyUnavail, -1)
	if l := read(); !l.Stale || !l.AsOf.Equal(first.AsOf) || !l.Support.Stale {
		t.Errorf("last known list %+v", l)
	}
	if _, err := f.s.Tickets(f.a, f.who(f.a, "u1"), TicketQuery{State: "all", Page: 1, PerPage: 20}); err == nil {
		t.Error("the open list was shown for all")
	}
	f.advance(time.Hour)
	if _, err := f.s.Tickets(f.a, f.who(f.a, "u1"), q); err == nil {
		t.Error("a list older than an hour was shown")
	}
	for _, k := range f.redis.Keys() {
		if strings.Contains(f.redis.Dump(), "Host will not patch") {
			t.Fatalf("ticket text is readable in Redis, keys include %s", k)
		}
	}
}

func TestTicketsAfterTheLinkEnded(t *testing.T) {
	f := newTicketFixture(t)
	f.link(f.a, "u1")
	if _, err := f.s.Tickets(f.a, f.who(f.a, "u1"), TicketQuery{}); err != nil {
		t.Fatal(err)
	}
	f.portal.EndGrants()
	f.advance(2 * time.Minute)
	for range 2 {
		if l, err := f.s.Tickets(f.a, f.who(f.a, "u1"), TicketQuery{}); !errors.Is(err, ErrReconnect) {
			t.Fatalf("list %+v, %v", l, err)
		}
	}
	if f.row(f.a, "u1").Status != store.AccountLinkReconnect {
		t.Error("the link is still shown as live")
	}
}

func TestInsufficientScopeTakesOnlyTicketsOff(t *testing.T) {
	f := newTicketFixture(t)
	f.link(f.a, "u1")
	f.portal.Refuse("/tickets", http.StatusForbidden, codeInsufficientScope, 1)
	if _, err := f.s.Tickets(f.a, f.who(f.a, "u1"), TicketQuery{}); !errors.Is(err, ErrNeedsScope) {
		t.Fatalf("err = %v", err)
	}
	if got := f.row(f.a, "u1").Scopes; !slices.Equal(got, []string{"plan", "billing"}) {
		t.Errorf("scopes %v", got)
	}
	if _, err := f.s.Billing(f.a, f.who(f.a, "u1"), 1); err != nil {
		t.Errorf("billing: %v", err)
	}
}

func TestHostileReferencesNeverBuildAnAddress(t *testing.T) {
	f := newTicketFixture(t)
	f.link(f.a, "u1")
	calls := f.portal.Total()
	for _, ref := range []string{"", "T-1", "T-12345", "../billing", "T-2652-0007/../../billing", "T-2652-0007?x=1", "T-2652-0007%2f..", "t-2652-0007", "T-2652-0007\n", " T-2652-0007", "T-٢٦٥٢-0007", "T-" + strings.Repeat("1", 40)} {
		if ValidTicketReference(ref) {
			t.Errorf("%q is accepted", ref)
		}
		if _, err := f.s.Ticket(f.a, f.who(f.a, "u1"), ref); !hasCode(err, codeNotFound) {
			t.Errorf("%q: %v", ref, err)
		}
		if p, err := ticketPath(ref, "/replies"); err == nil {
			t.Errorf("%q built %s", ref, p)
		}
	}
	for _, id := range []string{"", "x", "1/2", "-1", "1 ", "１", "1\n", strings.Repeat("9", 19)} {
		if ValidAttachmentID(id) {
			t.Errorf("attachment %q is accepted", id)
		}
	}
	if !ValidTicketReference("T-2652-0007") || !ValidTicketReference("T-123456") || !ValidAttachmentID("77") || !ValidAttachmentID(strings.Repeat("9", 18)) {
		t.Error("a real value is refused")
	}
	if f.portal.Total() != calls {
		t.Error("the portal was called")
	}
}

func TestTicketsOfOneContextAreUselessInAnother(t *testing.T) {
	f := newTicketFixture(t)
	f.link(f.a, "u1")
	if _, err := f.s.Tickets(f.a, f.who(f.a, "u1"), TicketQuery{}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.Tickets(f.b, f.who(f.b, "u1"), TicketQuery{}); !errors.Is(err, ErrNotLinked) {
		t.Errorf("B: %v", err)
	}
	l := f.row(f.a, "u1")
	srv, err := f.st.Server(f.a)
	if err != nil {
		t.Fatal(err)
	}
	list := cacheSlot{key: keyTickets + l.GrantID, field: "open|20|1", row: grantRow(l.GrantID), kind: kindTickets, keep: ticketsStale}
	if readCache[TicketList](f.a, f.s, "install-"+hostA, list) == nil || readCache[CoverView](f.a, f.s, "install-"+hostA, coverSlot(srv.ClientID)) == nil {
		t.Fatal("nothing cached in A")
	}
	for _, s := range []cacheSlot{list, coverSlot(srv.ClientID)} {
		f.redis.HSet(hostctx.TenantKey(f.b, s.key), s.field, f.redis.HGet(hostctx.TenantKey(f.a, s.key), s.field))
	}
	if readCache[TicketList](f.b, f.s, "install-"+hostB, list) != nil || readCache[CoverView](f.b, f.s, "install-"+hostB, coverSlot(srv.ClientID)) != nil {
		t.Error("a value copied from A opened in B")
	}
	moved := list
	moved.field = "all|20|1"
	f.redis.HSet(hostctx.TenantKey(f.a, moved.key), moved.field, f.redis.HGet(hostctx.TenantKey(f.a, list.key), list.field))
	if readCache[TicketList](f.a, f.s, "install-"+hostA, moved) != nil {
		t.Error("one list opened as another")
	}
}

func TestLosingPermissions(t *testing.T) {
	f := newTicketFixture(t)
	f.link(f.a, "u1")
	id := f.row(f.a, "u1").GrantID
	if _, err := f.s.Tickets(f.a, f.who(f.a, "u1"), TicketQuery{}); err != nil {
		t.Fatal(err)
	}
	for name, uses := range map[string]Uses{"support gone": {Billing: true}, "billing gone": {Support: true}} {
		st, err := f.status(f.a, Viewer{UserID: "u1", Uses: uses})
		if err != nil || st.Me.Status != store.AccountLinkLinked || st.Me.CanConnect || f.row(f.a, "u1") == nil {
			t.Errorf("%s: %+v, %v", name, st.Me, err)
		}
	}
	st, err := f.status(f.a, Viewer{UserID: "u1"})
	if err != nil || st.Me.Status != store.AccountLinkNone || st.Me.CanConnect || f.row(f.a, "u1") != nil {
		t.Errorf("both gone: %+v, %v", st.Me, err)
	}
	if _, err := f.s.Tickets(f.a, f.who(f.a, "u1"), TicketQuery{}); !errors.Is(err, ErrNotLinked) {
		t.Errorf("cached tickets were shown after the link ended: %v", err)
	}
	if err := f.s.Outbox(f.a); err != nil || !f.portal.Ended(id) {
		t.Errorf("the grant was not revoked: %v", err)
	}
}

func TestCompanySuspendedEndsTheLinkFromTickets(t *testing.T) {
	f := newTicketFixture(t)
	f.link(f.a, "u1")
	f.portal.Refuse("/tickets", http.StatusUnauthorized, codeInvalidToken, -1)
	f.portal.Refuse("/oauth/token", http.StatusForbidden, codeAccessDenied, -1)
	if _, err := f.s.Tickets(f.a, f.who(f.a, "u1"), TicketQuery{}); !errors.Is(err, ErrReconnect) || f.row(f.a, "u1").Status != store.AccountLinkReconnect {
		t.Errorf("err = %v", err)
	}
}

func TestTransferSlotsPerProcess(t *testing.T) {
	var s transferSlots
	for i := range transfersPerPod {
		if err := s.take(fmt.Sprint("h", i/transfersPerHost), fmt.Sprint(i)); err != nil {
			t.Fatalf("slot %d refused: %v", i, err)
		}
	}
	if err := s.take("another", "x"); !errors.Is(err, errNoTransferSlot) {
		t.Errorf("more than the process limit: %v", err)
	}
	if err := s.take("h0", "0"); !errors.Is(err, ErrTransferInProgress) {
		t.Errorf("the same user when all slots are taken: %v", err)
	}
	s.give("h0", "0")
	if s.take("another", "x") != nil || s.take("h1", "x") == nil {
		t.Error("wrong slots after one came back")
	}
	for i := range transfersPerPod {
		h, u := fmt.Sprint("h", i/transfersPerHost), fmt.Sprint(i)
		if i == 0 {
			h, u = "another", "x"
		}
		s.give(h, u)
	}
	if s.total != 0 || len(s.hosts)+len(s.users) != 0 {
		t.Errorf("left over: %d, %v", s.total, s.hosts)
	}
}

func TestMissingScopesInStatus(t *testing.T) {
	for name, tc := range map[string]struct {
		uses    Uses
		offered string
		held    []string
		want    string
	}{
		"not linked":                      {bothUses, "plan billing tickets", nil, `["billing","tickets"]`},
		"linked before tickets":           {bothUses, "plan billing tickets", []string{"plan", "billing"}, `["tickets"]`},
		"no billing role, tickets not on": {bothUses, "plan billing", []string{"plan"}, `["billing"]`},
		"has everything":                  {bothUses, "plan billing tickets", []string{"plan", "billing", "tickets"}, `[]`},
		"not permitted":                   {Uses{Support: true}, "plan billing tickets", []string{"plan", "tickets"}, `[]`},
		"nothing offered":                 {bothUses, "plan", nil, `[]`},
		"no permission":                   {Uses{}, "plan billing tickets", nil, `[]`},
	} {
		t.Run(name, func(t *testing.T) {
			f := newTicketFixture(t)
			f.portal.SetMeta(`{"enabled":true,"contract":1,"scopes":["` + strings.ReplaceAll(tc.offered, " ", `","`) + `"]}`)
			if tc.held != nil {
				f.portal.GrantScope(strings.Join(tc.held, " "))
				f.link(f.a, "u1")
			}
			st, err := f.status(f.a, Viewer{UserID: "u1", Uses: tc.uses})
			if err != nil || asJSON(t, st.Me.Missing) != tc.want || st.Me.CanConnect != (tc.want != `[]`) {
				t.Errorf("missing %s, can_connect %v, %v", asJSON(t, st.Me.Missing), st.Me.CanConnect, err)
			}
		})
	}
	f := newTicketFixture(t)
	f.link(f.a, "u1")
	f.portal.EndGrants()
	f.advance(2 * time.Minute)
	_, _ = f.s.Tickets(f.a, f.who(f.a, "u1"), TicketQuery{})
	if st, _ := f.status(f.a, Viewer{UserID: "u1", Uses: bothUses}); st.Me.Status != store.AccountLinkReconnect || asJSON(t, st.Me.Missing) != `["billing","tickets"]` {
		t.Errorf("ended link: %+v", st.Me)
	}
	f.s.cfg.WeakKey = "short"
	if st, _ := f.status(f.a, Viewer{UserID: "u1", Uses: bothUses}); asJSON(t, st.Me.Missing) != `[]` || st.Me.CanConnect {
		t.Errorf("unavailable: %+v", st.Me)
	}
}

func TestConnectingAgainReplacesTheGrant(t *testing.T) {
	f := newFixture(t)
	f.link(f.a, "u1")
	old := f.row(f.a, "u1").GrantID
	f.portal.SetMeta(metaWithTickets)
	f.advance(metaFresh)
	f.s.portalMeta(f.a)
	var st Status
	waitFor(t, func() bool {
		st, _ = f.status(f.a, Viewer{UserID: "u1", Uses: bothUses})
		return st.Me.CanConnect
	})
	if st.Me.Status != store.AccountLinkLinked || asJSON(t, st.Me.Missing) != `["tickets"]` || f.portal.Ended(old) {
		t.Errorf("before: %+v", st.Me)
	}
	f.link(f.a, "u1")
	if !f.portal.Ended(old) || f.portal.LiveGrants() != 1 || f.row(f.a, "u1").GrantID == old {
		t.Errorf("old grant ended %v, live grants %d", f.portal.Ended(old), f.portal.LiveGrants())
	}
	if st, _ = f.status(f.a, Viewer{UserID: "u1", Uses: bothUses}); st.Me.CanConnect || len(st.Me.Missing) != 0 {
		t.Errorf("after: %+v", st.Me)
	}
}

func TestGainingBillingLater(t *testing.T) {
	f := newTicketFixture(t)
	if err := f.s.Link(f.a, LinkRequest{UserID: "u1", Contact: testContact, Uses: Uses{Support: true}, Assertion: "jwt"}); err != nil {
		t.Fatal(err)
	}
	st, err := f.status(f.a, Viewer{UserID: "u1", Uses: bothUses})
	if err != nil || !st.Me.CanConnect || asJSON(t, st.Me.Missing) != `["billing"]` {
		t.Errorf("%+v, %v", st.Me, err)
	}
	if _, err := f.s.Tickets(f.a, f.who(f.a, "u1"), TicketQuery{}); err != nil {
		t.Errorf("the old grant stopped working: %v", err)
	}
	if _, err := f.s.Billing(f.a, f.who(f.a, "u1"), 1); !errors.Is(err, ErrNeedsScope) {
		t.Errorf("billing before connecting again: %v", err)
	}
	f.link(f.a, "u1")
	if _, err := f.s.Billing(f.a, f.who(f.a, "u1"), 1); err != nil {
		t.Error(err)
	}
}

func TestStateIsAlwaysSent(t *testing.T) {
	f := newTicketFixture(t)
	f.link(f.a, "u1")
	for _, state := range []string{"", "open", "all"} {
		if _, err := f.s.Tickets(f.a, f.who(f.a, "u1"), TicketQuery{State: state, Page: 2}); err != nil {
			t.Fatal(err)
		}
	}
	if got := strings.Join(f.portal.Queries(), " "); got != "page=2&per_page=20&state=open page=2&per_page=20&state=all" {
		t.Errorf("queries %s", got)
	}
	for _, state := range []string{"closed", "OPEN", "open&x=1"} {
		if _, err := f.s.Tickets(f.a, f.who(f.a, "u1"), TicketQuery{State: state}); !hasCode(err, codeInvalidRequest) {
			t.Errorf("%q: %v", state, err)
		}
	}
	if len(f.portal.Queries()) != 2 {
		t.Error("another state was sent")
	}
}

func TestAListReadDuringASendIsNotKept(t *testing.T) {
	f := newTicketFixture(t)
	f.link(f.a, "u1")
	release := f.portal.Hold("/tickets")
	defer release()
	first := make(chan struct{})
	go func() { defer close(first); _, _ = f.s.Tickets(f.a, f.who(f.a, "u1"), TicketQuery{}) }()
	waitFor(t, func() bool { return f.portal.Count("/tickets") == 1 })
	f.s.ticketsChanged(f.a, f.row(f.a, "u1").GrantID)
	second := make(chan struct{})
	go func() { defer close(second); _, _ = f.s.Tickets(f.a, f.who(f.a, "u1"), TicketQuery{}) }()
	waitFor(t, func() bool { return f.portal.Count("/tickets") == 2 })
	release()
	accountlinktest.Receive(t, "the call", first)
	accountlinktest.Receive(t, "the call", second)
	if _, err := f.s.Tickets(f.a, f.who(f.a, "u1"), TicketQuery{}); err != nil || f.portal.Count("/tickets") != 2 {
		t.Errorf("the newer list was not kept: %d reads, %v", f.portal.Count("/tickets"), err)
	}
}

func TestACoverIsNeverShownBeyondADayAfterThePortalReadIt(t *testing.T) {
	f := newTicketFixture(t)
	old := f.now().Add(-23 * time.Hour)
	f.portal.SetSupport(strings.ReplaceAll(accountlinktest.FreeCover, coverRead, old.Format(time.RFC3339)))
	if v, err := f.s.Cover(f.a); err != nil || v.Unknown || !v.AsOf.Equal(old) {
		t.Fatalf("%+v, %v", v, err)
	}
	f.advance(50 * time.Minute)
	f.portal.Refuse("/server", http.StatusServiceUnavailable, codeTemporarilyUnavail, -1)
	if v, err := f.s.Cover(f.a); err != nil || !v.Stale {
		t.Errorf("%+v, %v", v, err)
	}
	f.advance(15 * time.Minute)
	if v, err := f.s.Cover(f.a); err == nil {
		t.Errorf("shown 24 hours after it was read: %+v", v)
	}
}

func TestAnUnknownCoverIsKeptForAMinute(t *testing.T) {
	f := newTicketFixture(t)
	f.portal.SetSupport(`{"unknown":true}`)
	for range 5 {
		if v, err := f.s.Cover(f.a); err != nil || !v.Unknown {
			t.Fatalf("%+v, %v", v, err)
		}
	}
	if n := f.portal.Count("/server"); n != 1 {
		t.Errorf("asked %d times", n)
	}
	f.advance(coverRetry + time.Second)
	f.portal.SetSupport(readNow(f, accountlinktest.FreeCover))
	if v, err := f.s.Cover(f.a); err != nil || v.Unknown {
		t.Errorf("%+v, %v", v, err)
	}
}

func TestAPlanWithoutSupport(t *testing.T) {
	f := newTicketFixture(t)
	f.portal.SetSupport(readNow(f, `{"plan":"community","included":false,"best_effort":false,"unlimited":false,"allowed":0,"used":2,"over":2,"period_start":null,"period_end":null,"joins_open":false,"as_of":"`+coverRead+`"}`))
	v, err := f.s.Cover(f.a)
	if err != nil || !strings.Contains(asJSON(t, v), `"unknown":false,"plan":"community","included":false,"best_effort":false,"unlimited":false,"allowed":0,"used":2,"over":2,"period_start":null,"period_end":null`) {
		t.Errorf("%s, %v", asJSON(t, v), err)
	}
	f.link(f.a, "u1")
	f.advance(time.Hour)
	if _, err := f.s.Ticket(f.a, f.who(f.a, "u1"), "T-2652-0007"); err != nil {
		t.Errorf("reading after the plan ended: %v", err)
	}
	if again := readCache[CoverView](f.a, f.s, "install-"+hostA, coverSlot(f.row(f.a, "u1").ClientID)); again == nil || again.Value.Unknown {
		t.Error("a token refresh, which has no support block, dropped the cover")
	}
}
