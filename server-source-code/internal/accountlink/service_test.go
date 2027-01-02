package accountlink

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/PatchMon/PatchMon/server-source-code/internal/accountlink/accountlinktest"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestFirstLinkRegistersThenShowsBilling(t *testing.T) {
	f := newFixture(t)
	f.link(f.a, "u1")
	v, err := f.s.Billing(f.a, f.who(f.a, "u1"), 1)
	if err != nil || v.Stale || len(v.Invoices) != 1 || v.AsOf.IsZero() {
		t.Fatalf("billing %+v, %v", v, err)
	}
	if n := f.portal.Count("/servers"); n != 1 {
		t.Errorf("registrations = %d", n)
	}
	if f.auditCount(f.a, eventServerConnected) != 1 || f.auditCount(f.a, eventUserLinked) != 1 {
		t.Error("audits missing")
	}
	if _, err := f.s.Billing(f.a, f.who(f.a, "u1"), 1); err != nil || f.portal.Count("/billing") != 1 {
		t.Errorf("a fresh page was read again: %d calls, %v", f.portal.Count("/billing"), err)
	}
	f.advance(11 * time.Second)
	if _, err := f.s.Billing(f.a, f.who(f.a, "u1"), 1); err != nil || f.portal.Count("/billing") != 2 {
		t.Errorf("a card just added stays unseen: %d calls, %v", f.portal.Count("/billing"), err)
	}
}

func TestFiftyCallsMakeOneRefresh(t *testing.T) {
	f := newFixture(t)
	f.link(f.a, "u1")
	f.advance(9*time.Minute + 30*time.Second)
	before := f.portal.Count("/oauth/token")
	var wg sync.WaitGroup
	for i := range 50 {
		wg.Go(func() {
			if _, err := f.s.Billing(f.a, f.who(f.a, "u1"), i%5+1); err != nil {
				t.Error(err)
			}
		})
	}
	accountlinktest.Wait(t, "all calls", &wg)
	if n := f.portal.Count("/oauth/token") - before; n != 1 {
		t.Errorf("refreshes = %d", n)
	}
}

func TestRefreshRecoversWhenTheAnswerWasNotSaved(t *testing.T) {
	f := newFixture(t)
	f.link(f.a, "u1")
	f.advance(time.Hour)
	f.edit(f.a, func(c *memContext) { c.saveErr = errors.New("database restarted") })
	if _, err := f.s.Billing(f.a, f.who(f.a, "u1"), 1); err == nil {
		t.Fatal("no error")
	}
	f.edit(f.a, func(c *memContext) { c.saveErr = nil })
	if _, err := f.s.Billing(f.a, f.who(f.a, "u1"), 1); err != nil {
		t.Fatalf("the old refresh token did not recover the link: %v", err)
	}
}

func TestRowDeletedDuringRefreshRevokesTheNewGrant(t *testing.T) {
	f := newFixture(t)
	f.link(f.a, "u1")
	id := f.row(f.a, "u1").GrantID
	f.advance(time.Hour)
	release := f.portal.Hold("/oauth/token")
	defer release()
	done := make(chan error, 1)
	go func() { _, err := f.s.Billing(f.a, f.who(f.a, "u1"), 1); done <- err }()
	waitFor(t, func() bool { return f.portal.Count("/oauth/token") == 2 })
	f.edit(f.a, func(c *memContext) { delete(c.links, "u1") })
	release()
	if err := accountlinktest.Receive(t, "the call", done); !errors.Is(err, ErrNotLinked) {
		t.Errorf("err = %v", err)
	}
	if !f.portal.Ended(id) {
		t.Error("the new grant is still live")
	}
}

func TestProcessThatLostTheRaceRevokesNothing(t *testing.T) {
	f := newFixture(t)
	f.link(f.a, "u1")
	id := f.row(f.a, "u1").GrantID
	f.advance(time.Hour)
	release := f.portal.Hold("/oauth/token")
	defer release()
	done := make(chan error, 1)
	go func() { _, err := f.s.Billing(f.a, f.who(f.a, "u1"), 1); done <- err }()
	waitFor(t, func() bool { return f.portal.Count("/oauth/token") == 2 })
	other, err := f.s.sealTokens("install-"+hostA, "u1", tokenAnswer{AccessToken: "pmla1_other", RefreshToken: "pmlr1_other", ExpiresIn: 600, RefreshExpiresIn: 5184000, Scope: "plan billing"})
	if err != nil {
		t.Fatal(err)
	}
	f.edit(f.a, func(c *memContext) { c.links["u1"].AccountLinkTokens = other })
	f.portal.AddGrant("gr_other", id, "pmla1_other", "pmlr1_other")
	release()
	if err := accountlinktest.Receive(t, "the call", done); err != nil {
		t.Errorf("err = %v", err)
	}
	if f.portal.Ended(id) || f.portal.Count("/oauth/revoke") != 0 {
		t.Error("the live grant was revoked")
	}
}

func TestRefreshAnswerAfterTheRowChanged(t *testing.T) {
	for name, tc := range map[string]struct {
		change  func(*store.AccountLinkUser)
		revokes int
	}{
		"another grant":                {func(l *store.AccountLinkUser) { l.GrantID = "gr_new" }, 1},
		"same grant, another token":    {func(l *store.AccountLinkUser) { l.RefreshTokenEnc = "x" }, 0},
		"same grant, marked reconnect": {func(l *store.AccountLinkUser) { l.Status, l.RefreshTokenEnc = store.AccountLinkReconnect, "" }, 0},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.link(f.a, "u1")
			id := f.row(f.a, "u1").GrantID
			f.advance(time.Hour)
			release := f.portal.Hold("/oauth/token")
			defer release()
			done := make(chan struct{})
			go func() { defer close(done); _, _ = f.s.Billing(f.a, f.who(f.a, "u1"), 1) }()
			waitFor(t, func() bool { return f.portal.Count("/oauth/token") == 2 })
			f.edit(f.a, func(c *memContext) { tc.change(c.links["u1"]) })
			release()
			accountlinktest.Receive(t, "the call", done)
			if n := f.portal.Count("/oauth/revoke"); n != tc.revokes || f.portal.Ended(id) != (tc.revokes == 1) {
				t.Errorf("revokes = %d, ended %v", n, f.portal.Ended(id))
			}
		})
	}
}

func TestSecondProcessWaitsForTheRedisLock(t *testing.T) {
	f := newFixture(t)
	f.link(f.a, "u1")
	f.advance(time.Hour)
	rdb := redis.NewClient(&redis.Options{Addr: f.redis.Addr()})
	defer func() { _ = rdb.Close() }()
	second := f.process(rdb)
	second.now = f.s.now
	var wg sync.WaitGroup
	for _, s := range []*Service{f.s, second} {
		wg.Go(func() {
			if _, err := s.Billing(f.a, f.who(f.a, "u1"), 1); err != nil {
				t.Error(err)
			}
		})
	}
	accountlinktest.Wait(t, "all calls", &wg)
	if n := f.portal.Count("/oauth/token"); n != 2 {
		t.Errorf("token calls = %d, want the exchange and one refresh", n)
	}
}

func TestRedisDownMeansNoRefresh(t *testing.T) {
	f := newFixture(t)
	f.link(f.a, "u1")
	f.advance(time.Hour)
	before := f.portal.Count("/oauth/token")
	f.redis.Close()
	if _, err := f.s.Billing(f.a, f.who(f.a, "u1"), 1); !errors.Is(err, ErrUnavailable) {
		t.Errorf("err = %v", err)
	}
	if f.portal.Count("/oauth/token") != before {
		t.Error("refreshed without the lock")
	}
}

func TestLastKnownFiguresWhenThePortalIsDown(t *testing.T) {
	f := newFixture(t)
	f.link(f.a, "u1")
	first, err := f.s.Billing(f.a, f.who(f.a, "u1"), 1)
	if err != nil {
		t.Fatal(err)
	}
	f.advance(6 * time.Minute)
	f.portal.Refuse("/billing", http.StatusServiceUnavailable, codeTemporarilyUnavail, -1)
	v, err := f.s.Billing(f.a, f.who(f.a, "u1"), 1)
	if err != nil || !v.Stale || !v.AsOf.Equal(first.AsOf) {
		t.Fatalf("view %+v, err %v", v, err)
	}
	f.advance(24 * time.Hour)
	if _, err := f.s.Billing(f.a, f.who(f.a, "u1"), 1); err == nil {
		t.Error("figures older than a day were shown")
	}
}

func TestBillingRoleLostDropsTheCache(t *testing.T) {
	f := newFixture(t)
	f.link(f.a, "u1")
	if _, err := f.s.Billing(f.a, f.who(f.a, "u1"), 1); err != nil {
		t.Fatal(err)
	}
	f.advance(6 * time.Minute)
	f.portal.Refuse("/billing", http.StatusForbidden, codeBillingRole, 1)
	if _, err := f.s.Billing(f.a, f.who(f.a, "u1"), 1); !errors.Is(err, ErrBillingRole) {
		t.Fatalf("err = %v", err)
	}
	f.portal.Refuse("/billing", http.StatusBadGateway, "", -1)
	if v, err := f.s.Billing(f.a, f.who(f.a, "u1"), 1); err == nil {
		t.Errorf("old figures shown after the role was lost: %+v", v)
	}
}

func TestEndedGrantAsksToReconnect(t *testing.T) {
	f := newFixture(t)
	f.link(f.a, "u1")
	if _, err := f.s.Billing(f.a, f.who(f.a, "u1"), 1); err != nil {
		t.Fatal(err)
	}
	f.portal.EndGrants()
	f.advance(6 * time.Minute)
	for range 2 {
		if _, err := f.s.Billing(f.a, f.who(f.a, "u1"), 1); !errors.Is(err, ErrReconnect) {
			t.Fatalf("err = %v", err)
		}
	}
	if l := f.row(f.a, "u1"); l.Status != store.AccountLinkReconnect || l.RefreshTokenEnc != "" {
		t.Errorf("row %+v", l)
	}
	st, err := f.status(f.a, Viewer{UserID: "u1", Uses: Uses{Billing: true}})
	if err != nil || st.Me.Status != "reconnect" || !st.Me.CanConnect {
		t.Errorf("status %+v, %v", st, err)
	}
}

func TestProofRequiredProvesOnceAndRepeats(t *testing.T) {
	f := newFixture(t)
	f.link(f.a, "u1")
	f.portal.Refuse("/billing", http.StatusForbidden, codeProofRequired, 1)
	if _, err := f.s.Billing(f.a, f.who(f.a, "u1"), 1); err != nil {
		t.Fatal(err)
	}
	if f.portal.Count("/server/prove") != 1 || f.portal.Count("/billing") != 2 {
		t.Errorf("prove %d, billing %d", f.portal.Count("/server/prove"), f.portal.Count("/billing"))
	}
}

func TestProveNotFoundKeepsTheLink(t *testing.T) {
	f := newFixture(t)
	f.link(f.a, "u1")
	f.portal.Refuse("/server/prove", http.StatusNotFound, codeNotFound, 1)
	again, err := f.s.Sweep(f.a)
	if err != nil || again != time.Hour {
		t.Errorf("again %v, err %v", again, err)
	}
	if f.portal.Count("/servers") != 1 || f.row(f.a, "u1").Status != store.AccountLinkLinked {
		t.Error("the link did not survive a licence on its way")
	}
	f.advance(time.Hour)
	if again, err := f.s.Sweep(f.a); err != nil || again != 0 {
		t.Errorf("again %v, err %v", again, err)
	}
}

func TestInvalidClientRegistersAgainOnce(t *testing.T) {
	f := newFixture(t)
	f.link(f.a, "u1")
	f.portal.ForgetServers()
	f.advance(time.Hour)
	if _, err := f.s.Billing(f.a, f.who(f.a, "u1"), 1); !errors.Is(err, ErrReconnect) {
		t.Fatalf("err = %v", err)
	}
	if n := f.portal.Count("/servers"); n != 2 {
		t.Fatalf("registrations = %d", n)
	}
	f.portal.ForgetServers()
	for range 3 {
		if err := f.s.Link(f.a, LinkRequest{UserID: "u1", Contact: testContact, Uses: bothUses, Assertion: "jwt"}); err == nil {
			t.Fatal("linked without a server")
		}
	}
	if n := f.portal.Count("/servers"); n != 2 {
		t.Errorf("registrations = %d: it must stop until the sweep", n)
	}
	st, err := f.status(f.a, Viewer{UserID: "u1", Uses: Uses{Billing: true}})
	if err != nil || st.Server.Status != "reconnect" {
		t.Errorf("status %+v, %v", st, err)
	}
	if _, err := f.s.Sweep(f.a); err != nil {
		t.Fatal(err)
	}
	if n := f.portal.Count("/servers"); n != 3 {
		t.Errorf("registrations = %d after the sweep", n)
	}
}

func TestOutbox(t *testing.T) {
	f := newFixture(t)
	f.link(f.a, "u1")
	id := f.row(f.a, "u1").GrantID
	if f.s.OutboxDue(f.a) {
		t.Error("due without rows")
	}
	if err := f.st.DeleteLink(f.a, "u1"); err != nil {
		t.Fatal(err)
	}
	f.portal.Refuse("/server", http.StatusBadGateway, "", 1)
	if err := f.s.Outbox(f.a); err != nil {
		t.Fatal(err)
	}
	if f.portal.Count("/oauth/revoke") != 0 || !f.s.OutboxDue(f.a) {
		t.Error("something was sent or lost without a live server link")
	}
	f.edit(f.a, func(c *memContext) { f.st.queue(c, "pml_old", "u2", "x") })
	if err := f.s.Outbox(f.a); err != nil {
		t.Fatal(err)
	}
	if !f.portal.Ended(id) || f.portal.Count("/oauth/revoke") != 1 || f.s.OutboxDue(f.a) {
		t.Errorf("ended %v, revokes %d, due %v", f.portal.Ended(id), f.portal.Count("/oauth/revoke"), f.s.OutboxDue(f.a))
	}
}

func TestOutboxDelay(t *testing.T) {
	for n, want := range map[int]time.Duration{0: time.Minute, 1: 2 * time.Minute, 8: 256 * time.Minute, 9: 6 * time.Hour, 500: 6 * time.Hour} {
		if got := outboxDelay(n); got != want {
			t.Errorf("%d: %v, want %v", n, got, want)
		}
	}
}

func TestCopiedServerCallsNothing(t *testing.T) {
	f := newFixture(t)
	f.link(f.a, "u1")
	f.link(f.a, "u2")
	if err := f.st.DeleteLink(f.a, "u2"); err != nil {
		t.Fatal(err)
	}
	f.lic.cluster = ""
	if _, err := f.s.Billing(f.a, f.who(f.a, "u1"), 1); err != nil {
		t.Fatalf("an unreadable identifier was taken for a copy: %v", err)
	}
	f.lic.cluster = "222"
	calls, proofs := f.portal.Total(), f.lic.asked()
	if err := f.s.Outbox(f.a); err != nil {
		t.Error(err)
	}
	if _, err := f.s.Sweep(f.a); err != nil {
		t.Error(err)
	}
	if _, err := f.s.Billing(f.a, f.who(f.a, "u1"), 1); !errors.Is(err, ErrCopied) {
		t.Errorf("billing: %v", err)
	}
	if err := f.s.Link(f.a, LinkRequest{UserID: "u1", Contact: testContact, Uses: bothUses, Assertion: "jwt"}); !errors.Is(err, ErrCopied) {
		t.Errorf("link: %v", err)
	}
	st, err := f.status(f.a, Viewer{UserID: "u1", Uses: Uses{Billing: true}})
	if err != nil || st.Server.Status != "copied" || st.Me.CanConnect {
		t.Errorf("status %+v, %v", st, err)
	}
	if f.portal.Total() != calls || f.lic.asked() != proofs {
		t.Errorf("a copy made %d calls", f.portal.Total()-calls)
	}
	if f.row(f.a, "u1") != nil || f.s.OutboxDue(f.a) || f.auditCount(f.a, eventServerCopied) != 1 {
		t.Error("copied tokens were kept")
	}
}

func TestContextsAreSeparate(t *testing.T) {
	f := newFixture(t)
	f.link(f.a, "u1")
	if _, err := f.s.Billing(f.a, f.who(f.a, "u1"), 1); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.Billing(f.b, f.who(f.b, "u1"), 1); !errors.Is(err, ErrNotLinked) {
		t.Errorf("B read A's link: %v", err)
	}
	grantA := f.row(f.a, "u1").GrantID
	if c := readCache[Billing](f.b, f.s, "install-"+hostB, billingSlot(grantA, 1)); c != nil {
		t.Error("B read A's cache")
	}
	for _, k := range f.redis.Keys() {
		if !strings.HasPrefix(k, "t:"+hostA+":") {
			t.Errorf("key outside A's prefix: %s", k)
		}
	}
	keyA := hostctx.TenantKey(f.a, keyBilling+grantA)
	f.redis.HSet(hostctx.TenantKey(f.b, keyBilling+grantA), "1", f.redis.HGet(keyA, "1"))
	if c := readCache[Billing](f.b, f.s, "install-"+hostB, billingSlot(grantA, 1)); c != nil {
		t.Error("a cached value copied from A opened in B")
	}
	row, srv := *f.row(f.a, "u1"), store.AccountLinkServer{}
	f.edit(f.a, func(c *memContext) { srv = c.server })
	f.edit(f.b, func(c *memContext) { c.links["u1"], c.server = &row, srv })
	calls := f.portal.Count("/billing")
	if _, err := f.s.Billing(f.b, f.who(f.b, "u1"), 1); err == nil {
		t.Error("A's rows worked in B")
	}
	if f.portal.Count("/billing") != calls || f.portal.Count("/oauth/token") != 1 {
		t.Error("A's tokens were sent from B")
	}
	if err := f.redis.Set(hostctx.TenantKey(f.a, keyDisabled), "1"); err != nil {
		t.Fatal(err)
	}
	if r, err := f.s.Unavailable(f.b); err != nil || r == ReasonPortalOff {
		t.Errorf("B took over A's switch: %q %v", r, err)
	}
}

func TestSameUserIDInTwoContextsDoesNotShareWork(t *testing.T) {
	f := newFixture(t)
	f.link(f.a, "u1")
	f.link(f.b, "u1")
	f.advance(time.Hour)
	release := f.portal.Hold("/oauth/token")
	defer release()
	var wg sync.WaitGroup
	for _, ctx := range []context.Context{f.a, f.b} {
		wg.Go(func() { _, _ = f.s.Billing(ctx, f.who(ctx, "u1"), 1) })
	}
	waitFor(t, func() bool { return f.portal.Count("/oauth/token") == 4 })
	release()
	accountlinktest.Wait(t, "all calls", &wg)
}

func TestSavingFailsRevokesTheGrant(t *testing.T) {
	for _, cause := range []error{store.ErrAccountLinkSession, store.ErrAccountLinkUserChanged, errors.New("database down")} {
		f := newFixture(t)
		f.edit(f.a, func(c *memContext) { c.saveErr = cause })
		if err := f.s.Link(f.a, LinkRequest{UserID: "u1", Contact: testContact, Uses: bothUses, Assertion: "jwt"}); !errors.Is(err, cause) {
			t.Errorf("err = %v", err)
		}
		if f.row(f.a, "u1") != nil || f.portal.LiveGrants() != 0 || f.auditCount(f.a, EventUserRefused) != 1 {
			t.Errorf("%v: live grants %d", cause, f.portal.LiveGrants())
		}
	}
	f := newFixture(t)
	f.edit(f.a, func(c *memContext) { c.saveErr = store.ErrAccountLinkSession })
	f.portal.Refuse("/oauth/revoke", http.StatusBadGateway, "", 1)
	if err := f.s.Link(f.a, LinkRequest{UserID: "u1", Contact: testContact, Uses: bothUses, Assertion: "jwt"}); err == nil {
		t.Fatal("no error")
	}
	if !f.s.OutboxDue(f.a) {
		t.Fatal("the grant was not queued")
	}
	if err := f.s.Outbox(f.a); err != nil || f.portal.LiveGrants() != 0 {
		t.Errorf("err %v, live grants %d", err, f.portal.LiveGrants())
	}
}

func TestBrowserCancelDoesNotCutTheExchange(t *testing.T) {
	f := newFixture(t)
	release := f.portal.Hold("/oauth/token")
	defer release()
	ctx, cancel := context.WithCancel(f.a)
	done := make(chan error, 1)
	go func() {
		done <- f.s.Link(ctx, LinkRequest{UserID: "u1", Contact: testContact, Uses: bothUses, Assertion: "jwt"})
	}()
	waitFor(t, func() bool { return f.portal.Count("/oauth/token") == 1 })
	cancel()
	release()
	if err := accountlinktest.Receive(t, "the call", done); err != nil || f.row(f.a, "u1") == nil {
		t.Errorf("err = %v", err)
	}
}

func TestLinkDisabledPausesOneContext(t *testing.T) {
	f := newFixture(t)
	f.link(f.a, "u1")
	f.link(f.b, "u1")
	f.portal.Refuse("/billing", http.StatusServiceUnavailable, codeLinkDisabled, 1)
	if _, err := f.s.Billing(f.a, f.who(f.a, "u1"), 1); !errors.Is(err, ErrDisabled) {
		t.Fatalf("err = %v", err)
	}
	if r, _ := f.s.Unavailable(f.a); r != ReasonPortalOff {
		t.Errorf("A: %q", r)
	}
	if r, _ := f.s.Unavailable(f.b); r != "" {
		t.Errorf("B: %q", r)
	}
	f.advance(disabledPause)
	if r, _ := f.s.Unavailable(f.a); r != "" {
		t.Errorf("A after the pause: %q", r)
	}
}

func TestUnavailable(t *testing.T) {
	for name, c := range map[string]struct {
		edit func(*fixture)
		want string
	}{
		"off":                        {func(f *fixture) { f.s.cfg.Enabled = false }, ReasonSwitchedOff},
		"self-hosted":                {func(f *fixture) { f.s.cfg.MultiContext = false }, ReasonSelfHostedOff},
		"weak key":                   {func(f *fixture) { f.s.cfg.WeakKey = "short" }, ReasonWeakKey},
		"no hand-off":                {func(f *fixture) { f.s.cfg.HandoffReady = false }, ReasonPortalOff},
		"no licence":                 {func(f *fixture) { f.lic.blocked = license.ProofNoLicence }, ReasonNoLicence},
		"offline licence":            {func(f *fixture) { f.lic.blocked = license.ProofOfflineLicence }, ReasonOfflineLicence},
		"switched off at the portal": {func(f *fixture) { f.portal.Refuse("/meta", http.StatusServiceUnavailable, codeLinkDisabled, -1) }, ReasonPortalOff},
		"unknown contract":           {func(f *fixture) { f.portal.SetMeta(`{"enabled":true,"contract":2}`) }, ReasonPortalOff},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			c.edit(f)
			st, err := f.status(f.a, Viewer{UserID: "u1", Uses: Uses{Billing: true}})
			if err != nil || st.Available || st.Reason == nil || *st.Reason != c.want || st.Me.CanConnect {
				t.Errorf("status %+v, %v", st, err)
			}
			if _, err := f.s.Sweep(f.a); err != nil {
				t.Error(err)
			}
			if err := f.s.Outbox(f.a); err != nil {
				t.Error(err)
			}
			if f.portal.Total() != 0 || f.lic.asked() != 0 {
				t.Error("an outgoing call was made")
			}
		})
	}
}

func TestLicenceOnItsWayKeepsAnActiveLink(t *testing.T) {
	f := newFixture(t)
	f.link(f.a, "u1")
	f.lic.blocked = license.ProofNoLicence
	if r, err := f.s.Unavailable(f.a); r != "" || err != nil {
		t.Errorf("reason %q, %v", r, err)
	}
	if _, err := f.s.Billing(f.a, f.who(f.a, "u1"), 1); err != nil {
		t.Error(err)
	}
}

func TestStatusShowsOnlyWhatTheViewerMaySee(t *testing.T) {
	f := newFixture(t)
	f.link(f.a, "u1")
	st, err := f.status(f.a, Viewer{UserID: "u1", Uses: Uses{Billing: true}})
	if err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(st)
	want := fmt.Sprintf(`{"available":true,"reason":null,"deployment":"cloud","server":{"status":"active","company":"Company a.example.test"},"me":{"status":"linked","as":"ana@example.com","scopes":["plan","billing"],"missing":[],"can_connect":false,"browser":"known","browser_until":%q,"available":["billing"]},"can_disconnect":false,"portal_url":%q}`, f.now().Add(BrowserProofFor).Format(time.RFC3339), f.portal.URL())
	if string(got) != want {
		t.Errorf("status\n%s\nwant\n%s", got, want)
	}
	other, err := f.status(f.a, Viewer{UserID: "u2", Uses: Uses{Support: true}})
	if err != nil || other.Server.Company != nil || other.Me.Status != "none" || other.Me.As != nil || other.Me.CanConnect {
		t.Errorf("another user's status %+v, %v", other, err)
	}
	if _, err := f.status(f.a, Viewer{UserID: "u1"}); err != nil {
		t.Fatal(err)
	}
	if f.row(f.a, "u1") != nil || !f.s.OutboxDue(f.a) {
		t.Error("a user without either permission kept the link")
	}
}

func TestStatusConnectsTheServerInTheBackground(t *testing.T) {
	f := newFixture(t)
	release := f.portal.Hold("/servers")
	defer release()
	start := time.Now()
	st, err := f.status(f.a, Viewer{UserID: "u1", Uses: Uses{Billing: true}})
	if err != nil || !st.Me.CanConnect || time.Since(start) > 2*time.Second {
		t.Fatalf("status %+v, %v after %v", st, err, time.Since(start))
	}
	waitFor(t, func() bool { return f.portal.Count("/servers") == 1 })
	release()
	waitFor(t, func() bool { srv, _ := f.st.Server(f.a); return srv.Status == store.AccountLinkActive })
}

func TestFailedRegistrationWaitsBeforeTheNextTry(t *testing.T) {
	f := newFixture(t)
	f.portal.Refuse("/servers", http.StatusForbidden, codeAccessDenied, -1)
	for range 5 {
		if err := f.s.Link(f.a, LinkRequest{UserID: "u1", Contact: testContact, Uses: bothUses, Assertion: "jwt"}); err == nil {
			t.Fatal("linked")
		}
	}
	if n := f.portal.Count("/servers"); n != 1 {
		t.Errorf("registrations = %d", n)
	}
	if f.st.ctxs[hostA].errCode != codeAccessDenied {
		t.Errorf("last error %q", f.st.ctxs[hostA].errCode)
	}
	f.advance(refusalPause)
	_ = f.s.Link(f.a, LinkRequest{UserID: "u1", Contact: testContact, Uses: bothUses, Assertion: "jwt"})
	if n := f.portal.Count("/servers"); n != 2 {
		t.Errorf("registrations = %d after the pause", n)
	}
}

func TestHangingLicenceServiceIsBounded(t *testing.T) {
	f := newFixture(t)
	f.lic.hang = make(chan struct{})
	defer func() {
		close(f.lic.hang)
		waitFor(t, func() bool { srv, _ := f.st.Server(f.a); return srv.Status == store.AccountLinkActive })
	}()
	start := time.Now()
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if _, err := f.s.serverLink(f.a, waitLimit); !errors.Is(err, ErrUnavailable) {
				t.Errorf("err = %v", err)
			}
		})
	}
	accountlinktest.Wait(t, "all calls", &wg)
	if d := time.Since(start); d > waitLimit+3*time.Second {
		t.Errorf("waited %v", d)
	}
	if f.lic.asked() != 1 {
		t.Errorf("proofs = %d", f.lic.asked())
	}
}

func TestSecretsStayOutOfLogsAuditsAndErrors(t *testing.T) {
	var logs strings.Builder
	f := newFixture(t)
	f.s.log = slog.New(slog.NewTextHandler(&lockedWriter{w: &logs}, &slog.HandlerOptions{Level: slog.LevelDebug}))
	f.link(f.a, "u1")
	var errs []string
	note := func(err error) {
		if err != nil {
			errs = append(errs, err.Error())
		}
	}
	for _, path := range []string{"/billing", "/oauth/token", "/server/prove", "/server"} {
		for _, status := range []int{400, 401, 403, 404, 500, 503} {
			f.portal.Refuse(path, status, "pmla1_leak", 1)
			f.advance(11 * time.Minute)
			_, err := f.s.Billing(f.a, f.who(f.a, "u1"), 1)
			note(err)
			_, err = f.s.Sweep(f.a)
			note(err)
			note(f.s.Link(f.a, LinkRequest{UserID: "u1", Contact: testContact, Uses: bothUses, Assertion: "eyJassertion"}))
		}
	}
	audits, _ := json.Marshal(f.st.ctxs[hostA].audits)
	all := logs.String() + string(audits) + strings.Join(errs, "\n")
	for _, secret := range []string{"pmla1_1", "pmla1_2", "pmlr1_", "pmls1_", "pmip1_", "eyJassertion", "for engineers"} {
		if strings.Contains(all, secret) {
			t.Errorf("%q found in logs, audits or errors", secret)
		}
	}
	for _, k := range f.redis.Keys() {
		v, _ := f.redis.Get(k)
		if strings.Contains(k+v, "pml") || strings.Contains(v, "eyJ") {
			t.Errorf("redis %s = %s", k, v)
		}
	}
}

type lockedWriter struct {
	mu sync.Mutex
	w  *strings.Builder
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("timed out waiting")
}

func TestTheLinkAfterASignInOutwaitsASlowPortal(t *testing.T) {
	req := LinkRequest{UserID: "u1", Uses: bothUses, SessionID: "s", Email: "u@example.com", Contact: testContact, Assertion: "jwt"}
	slow := func(path string, by time.Duration) *fixture {
		f := newFixture(t)
		time.AfterFunc(by, f.portal.Hold(path))
		return f
	}
	meta, server := slow("/meta", 2*metaWaitLimit+time.Second/2), slow("/servers", waitLimit+time.Second/2)
	page, down := newFixture(t), newFixture(t)
	release := page.portal.Hold("/servers")
	defer release()
	down.portal.Refuse("/meta", http.StatusInternalServerError, "server_error", 1)
	var wg sync.WaitGroup
	wg.Go(func() {
		if needed, err := meta.s.NeedsLink(meta.a, "u1", bothUses); err != nil || !needed {
			t.Errorf("a slow /meta: needed %v, %v", needed, err)
		}
	})
	wg.Go(func() {
		if err := server.s.Link(server.a, req); err != nil || server.row(server.a, "u1") == nil {
			t.Errorf("a slow registration: %v", err)
		}
	})
	wg.Go(func() {
		if _, err := page.s.Connect(page.a, req, ""); !errors.Is(err, ErrUnavailable) {
			t.Errorf("somebody who waits for the answer: %v", err)
		}
	})
	if _, err := down.s.NeedsLink(down.a, "u1", bothUses); !errors.Is(err, ErrUnavailable) {
		t.Errorf("no answer from /meta: %v", err)
	}
	wg.Wait()
}
