package accountlink

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/accountlink/accountlinktest"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestSwitchedOffAtThePortalReplacesAnOlderAnswer(t *testing.T) {
	f := newFixture(t)
	if r, err := f.s.Unavailable(f.a); r != "" || err != nil {
		t.Fatalf("%q %v", r, err)
	}
	f.portal.Refuse("/meta", http.StatusServiceUnavailable, codeLinkDisabled, 1)
	f.advance(metaFresh)
	f.s.portalMeta(f.a)
	off := func() bool { r, _ := f.s.Unavailable(f.a); return r == ReasonPortalOff }
	waitFor(t, off)
	calls := f.portal.Count("/meta")
	f.advance(metaFresh - time.Minute)
	if !off() || f.portal.Count("/meta") != calls {
		t.Error("the answer was not kept for 15 minutes")
	}
	f.advance(time.Minute)
	waitFor(t, func() bool { return !off() })
}

func TestRefusedRefreshAfterARejectedTokenEndsTheLink(t *testing.T) {
	f := newFixture(t)
	f.link(f.a, "u1")
	if _, err := f.s.Billing(f.a, f.who(f.a, "u1"), 1); err != nil {
		t.Fatal(err)
	}
	f.advance(6 * time.Minute)
	f.portal.Refuse("/billing", http.StatusUnauthorized, codeInvalidToken, -1)
	f.portal.Refuse("/oauth/token", http.StatusForbidden, codeAccessDenied, -1)
	for range 2 {
		if v, err := f.s.Billing(f.a, f.who(f.a, "u1"), 1); !errors.Is(err, ErrReconnect) {
			t.Fatalf("view %+v, err %v", v, err)
		}
	}
	l := f.row(f.a, "u1")
	if l.Status != store.AccountLinkReconnect || l.RefreshTokenEnc != "" {
		t.Errorf("row %+v", l)
	}
	if c := readCache[Billing](f.a, f.s, "install-"+hostA, billingSlot(l.GrantID, 1)); c != nil {
		t.Error("old figures were kept")
	}
}

func TestRefusedProofDuringARefreshKeepsTheLink(t *testing.T) {
	f := newFixture(t)
	f.link(f.a, "u1")
	f.advance(time.Hour)
	f.portal.Refuse("/oauth/token", http.StatusForbidden, codeProofRequired, 1)
	f.portal.Refuse("/server/prove", http.StatusForbidden, codeAccessDenied, 1)
	if _, err := f.s.Billing(f.a, f.who(f.a, "u1"), 1); err == nil || errors.Is(err, ErrReconnect) {
		t.Errorf("err = %v", err)
	}
	if f.row(f.a, "u1").Status != store.AccountLinkLinked {
		t.Error("the link ended")
	}
}

func TestRetryAfterIsHonouredPerGrant(t *testing.T) {
	for _, tc := range []struct{ path, code string }{{"/billing", codeRateLimited}, {"/oauth/token", codeRateLimited}, {"/billing", codeTemporarilyUnavail}} {
		t.Run(tc.path+" "+tc.code, func(t *testing.T) {
			f := newFixture(t)
			f.link(f.a, "u1")
			f.link(f.a, "u2")
			f.advance(time.Hour)
			f.portal.AskToWait(120)
			f.portal.Refuse(tc.path, http.StatusServiceUnavailable, tc.code, 1)
			if tc.code == codeRateLimited {
				f.portal.Refuse(tc.path, http.StatusTooManyRequests, tc.code, 1)
			}
			var ae *APIError
			for range 3 {
				if _, err := f.s.Billing(f.a, f.who(f.a, "u1"), 1); !errors.As(err, &ae) || ae.Code != tc.code || ae.RetryAfter < 100*time.Second {
					t.Fatalf("err = %#v", err)
				}
			}
			tokens, reads := f.portal.Count("/oauth/token"), f.portal.Count("/billing")
			_, _ = f.s.Billing(f.a, f.who(f.a, "u1"), 2)
			if f.portal.Count("/oauth/token") != tokens || f.portal.Count("/billing") != reads {
				t.Error("asked again too early")
			}
			if _, err := f.s.Billing(f.a, f.who(f.a, "u2"), 1); err != nil {
				t.Errorf("another person had to wait: %v", err)
			}
			f.advance(2 * time.Minute)
			if _, err := f.s.Billing(f.a, f.who(f.a, "u1"), 1); err != nil {
				t.Errorf("after the wait: %v", err)
			}
		})
	}
}

func TestOutboxHonoursRetryAfter(t *testing.T) {
	for _, path := range []string{"/server", "/oauth/revoke"} {
		f := newFixture(t)
		f.link(f.a, "u1")
		if err := f.st.DeleteLink(f.a, "u1"); err != nil {
			t.Fatal(err)
		}
		f.portal.AskToWait(7200)
		f.portal.Refuse(path, http.StatusTooManyRequests, codeRateLimited, 1)
		if err := f.s.Outbox(f.a); err != nil {
			t.Fatal(err)
		}
		if d := f.st.ctxs[hostA].retryAt.Sub(f.s.now()); d < 119*time.Minute || d > 121*time.Minute {
			t.Errorf("%s: next attempt in %v", path, d)
		}
	}
}

func TestAContextThatNeverRegisteredIsNotACopy(t *testing.T) {
	f := newFixture(t)
	f.edit(f.a, func(c *memContext) { c.server.ClusterID = "old" })
	st, err := f.status(f.a, Viewer{UserID: "u1", Uses: Uses{Billing: true}})
	if err != nil || st.Server.Status == store.AccountLinkCopied || !st.Me.CanConnect {
		t.Errorf("status %+v, %v", st, err)
	}
	f.link(f.a, "u1")
}

func TestOneContextTimingOutLeavesTheOthersWorking(t *testing.T) {
	f := newFixture(t)
	f.s.client.guard.count = func() int { return 2 }
	f.link(f.a, "u1")
	f.link(f.b, "u1")
	f.s.client.http.Timeout = 60 * time.Millisecond
	slow := f.portal.AccessToken(f.row(f.a, "u1").GrantID)
	f.portal.Stall(func(r *http.Request) bool { return strings.HasSuffix(r.Header.Get("Authorization"), slow) })
	for range breakerFailures + 3 {
		if _, err := f.s.Billing(f.a, f.who(f.a, "u1"), 1); err == nil {
			t.Fatal("A got an answer")
		}
	}
	if n := f.portal.Count("/billing"); n != breakerFailures {
		t.Errorf("A made %d calls", n)
	}
	f.s.client.http.Timeout = callTimeout
	for page := range 3 {
		if _, err := f.s.Billing(f.b, f.who(f.b, "u1"), page+1); err != nil {
			t.Errorf("B: %v", err)
		}
	}
}

func TestAnotherPortalsCredentialIsNeverSent(t *testing.T) {
	f := newFixture(t)
	f.link(f.a, "u1")
	f.link(f.a, "u2")
	if _, err := f.s.Billing(f.a, f.who(f.a, "u1"), 1); err != nil {
		t.Fatal(err)
	}
	if err := f.st.DeleteLink(f.a, "u2"); err != nil {
		t.Fatal(err)
	}
	f.edit(f.a, func(c *memContext) { c.server.PortalOrigin = "https://old-portal.example.test" })
	calls := f.portal.Total()
	if _, err := f.s.Billing(f.a, f.who(f.a, "u1"), 1); !errors.Is(err, ErrReconnect) {
		t.Errorf("billing: %v", err)
	}
	if err := f.s.Outbox(f.a); err != nil || f.portal.Total() != calls {
		t.Errorf("err %v, %d calls", err, f.portal.Total()-calls)
	}
	f.lic.blocked = "no_licence"
	st, err := f.status(f.a, Viewer{UserID: "u1", Uses: Uses{Billing: true}})
	if err != nil || st.Server.Status != store.AccountLinkReconnect || st.Me.Status != store.AccountLinkReconnect || f.portal.Total() != calls {
		t.Errorf("status %+v, %v, %d calls", st, err, f.portal.Total()-calls)
	}
	f.lic.blocked = ""
	if _, err := f.s.Sweep(f.a); err != nil {
		t.Fatal(err)
	}
	if f.portal.Count("/servers") != 2 || f.portal.Count("/server/prove") != 0 || f.portal.Count("/oauth/revoke") != 0 || f.s.OutboxDue(f.a) {
		t.Error("the sweep must only register with the configured portal")
	}
}

func TestSweepAndOutboxWaitWhileTheClusterCannotBeRead(t *testing.T) {
	f := newFixture(t)
	f.link(f.a, "u1")
	if err := f.st.DeleteLink(f.a, "u1"); err != nil {
		t.Fatal(err)
	}
	f.lic.cluster = ""
	logs := &strings.Builder{}
	f.s.log = slog.New(slog.NewTextHandler(logs, nil))
	calls := f.portal.Total()
	if _, err := f.s.Sweep(f.a); err != nil {
		t.Error(err)
	}
	if err := f.s.Outbox(f.a); err != nil {
		t.Error(err)
	}
	if f.portal.Total() != calls || f.st.ctxs[hostA].purged != 0 || !f.s.OutboxDue(f.a) {
		t.Error("work ran although a copy could not be ruled out")
	}
	if n := strings.Count(logs.String(), "level=WARN"); n != 2 || !strings.Contains(logs.String(), hostA) {
		t.Errorf("logs: %s", logs)
	}
	f.lic.cluster = "111"
	if err := f.s.Outbox(f.a); err != nil || f.s.OutboxDue(f.a) {
		t.Errorf("err %v", err)
	}
}

func TestOneBillingFetchAtATimePerUser(t *testing.T) {
	f := newFixture(t)
	f.link(f.a, "u1")
	f.link(f.a, "u2")
	release := f.portal.Hold("/billing")
	defer release()
	var wg sync.WaitGroup
	for page := range 5 {
		wg.Go(func() {
			if _, err := f.s.Billing(f.a, f.who(f.a, "u1"), page+1); err != nil {
				t.Error(err)
			}
		})
	}
	waitFor(t, func() bool { return f.portal.Count("/billing") == 1 })
	wg.Go(func() { _, _ = f.s.Billing(f.a, f.who(f.a, "u2"), 1) })
	waitFor(t, func() bool { return f.portal.Count("/billing") == 2 })
	time.Sleep(3 * lockPoll)
	if n := f.portal.Count("/billing"); n != 2 {
		t.Errorf("%d fetches at once", n)
	}
	release()
	accountlinktest.Wait(t, "all calls", &wg)
	if n := f.portal.Count("/billing"); n != 6 {
		t.Errorf("fetches = %d", n)
	}
}

func TestTokenLifetimesAreClamped(t *testing.T) {
	f := newFixture(t)
	got, err := f.s.sealTokens("install", "u1", tokenAnswer{AccessToken: "a", RefreshToken: "r", ExpiresIn: math.MaxInt64, RefreshExpiresIn: math.MaxInt64})
	if err != nil {
		t.Fatal(err)
	}
	now := f.s.now()
	if d := got.AccessExpiresAt.Sub(now); d <= 0 || d > accessMax {
		t.Errorf("access %v", d)
	}
	if d := got.RefreshExpiresAt.Sub(now); d <= 0 || d > refreshMax {
		t.Errorf("refresh %v", d)
	}
	if lifetime(600, accessMax) != 10*time.Minute || lifetime(-5, accessMax) != 0 {
		t.Error("ordinary values changed")
	}
}

func TestProvingFromBillingWithADeadCredentialAsksToReconnect(t *testing.T) {
	f := newFixture(t)
	f.link(f.a, "u1")
	f.portal.Refuse("/billing", http.StatusForbidden, codeProofRequired, 1)
	f.portal.ForgetServers()
	if _, err := f.s.Billing(f.a, f.who(f.a, "u1"), 1); !errors.Is(err, ErrReconnect) {
		t.Errorf("err = %v", err)
	}
}

func TestOutboxGivesUpAfterFourteenDays(t *testing.T) {
	for _, path := range []string{"/server", "/oauth/revoke"} {
		f := newFixture(t)
		f.link(f.a, "u1")
		if err := f.st.DeleteLink(f.a, "u1"); err != nil {
			t.Fatal(err)
		}
		f.portal.Refuse(path, http.StatusTooManyRequests, codeRateLimited, -1)
		f.advance(outboxGiveUp - time.Hour)
		if err := f.s.Outbox(f.a); err != nil || !f.s.OutboxDue(f.a) {
			t.Fatalf("%s: dropped before 14 days, err %v", path, err)
		}
		f.advance(2 * time.Hour)
		if err := f.s.Outbox(f.a); err != nil || f.s.OutboxDue(f.a) {
			t.Errorf("%s: kept after 14 days, err %v", path, err)
		}
	}
}

func TestServerErrorsForOneContextLeaveTheOthersWorking(t *testing.T) {
	f := newFixture(t)
	f.link(f.a, "u1")
	f.link(f.b, "u1")
	f.portal.Refuse("/billing", http.StatusInternalServerError, "server_error", -1)
	for range breakerFailures + 3 {
		if _, err := f.s.Billing(f.a, f.who(f.a, "u1"), 1); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("err = %v", err)
		}
	}
	if n := f.portal.Count("/billing"); n != breakerFailures {
		t.Errorf("A made %d calls", n)
	}
	f.portal.Refuse("/billing", 0, "", 0)
	if _, err := f.s.Billing(f.b, f.who(f.b, "u1"), 1); err != nil {
		t.Errorf("B: %v", err)
	}
	if _, err := f.s.Billing(f.a, f.who(f.a, "u1"), 1); !errors.Is(err, ErrUnavailable) {
		t.Errorf("A's own breaker is not open: %v", err)
	}
}

func TestLicenceServiceBreakers(t *testing.T) {
	for name, tc := range map[string]struct {
		err    error
		shared bool
	}{"hanging": {license.ErrProofUnavailable, true}, "server errors": {license.ErrProofServerError, false}} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.s.proofs.count = func() int { return 50 }
			f.lic.err = tc.err
			at := func(i int) context.Context {
				return hostctx.WithEntry(context.Background(), &hostctx.Entry{Host: fmt.Sprintf("c%d.example.test", i)})
			}
			for i := range 5 {
				_, _ = f.s.proof(at(i))
			}
			f.lic.err = nil
			_, err := f.s.proof(at(9))
			if stopped := err != nil; stopped != tc.shared || f.lic.asked() == 6 == tc.shared {
				t.Errorf("err %v after %d calls", err, f.lic.asked())
			}
			f.lic.err = tc.err
			f.s.proofs = newBreakers(func() int { return 50 })
			for range 10 {
				_, _ = f.s.proof(at(1))
			}
			f.lic.err = nil
			if _, err := f.s.proof(at(2)); err != nil {
				t.Errorf("one context stopped another: %v", err)
			}
		})
	}
}

func TestInsufficientScopeTakesBillingOffTheLink(t *testing.T) {
	for name, tc := range map[string]struct {
		meta    string
		connect bool
	}{
		"still offered":     {`{"enabled":true,"contract":1,"scopes":["plan","billing"]}`, true},
		"no longer offered": {`{"enabled":true,"contract":1,"scopes":["plan"]}`, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.link(f.a, "u1")
			if _, err := f.s.Billing(f.a, f.who(f.a, "u1"), 1); err != nil {
				t.Fatal(err)
			}
			f.advance(6 * time.Minute)
			f.portal.SetMeta(tc.meta)
			f.portal.Refuse("/billing", http.StatusForbidden, codeInsufficientScope, 1)
			if _, err := f.s.Billing(f.a, f.who(f.a, "u1"), 1); !errors.Is(err, ErrNeedsScope) {
				t.Fatalf("err = %v", err)
			}
			l := f.row(f.a, "u1")
			if l.Status != store.AccountLinkLinked || l.RefreshTokenEnc == "" || !slices.Equal(l.Scopes, []string{ScopePlan}) {
				t.Errorf("row %+v", l)
			}
			if c := readCache[Billing](f.a, f.s, "install-"+hostA, billingSlot(l.GrantID, 1)); c != nil {
				t.Error("old figures were kept")
			}
			status := func() PersonStatus {
				st, err := f.status(f.a, Viewer{UserID: "u1", Uses: Uses{Billing: true}})
				if err != nil || !st.Available {
					t.Fatalf("status %+v, %v", st, err)
				}
				return st.Me
			}
			waitFor(t, func() bool { return status().CanConnect == tc.connect })
			if me := status(); me.Status != store.AccountLinkLinked || !slices.Equal(me.Scopes, []string{ScopePlan}) {
				t.Errorf("me %+v", me)
			}
			calls := f.portal.Count("/billing")
			if _, err := f.s.Billing(f.a, f.who(f.a, "u1"), 1); !errors.Is(err, ErrNeedsScope) || f.portal.Count("/billing") != calls {
				t.Errorf("asked again without the scope: %v", err)
			}

			refreshed := func(scope string) []string {
				f.portal.GrantScope(scope)
				f.advance(time.Hour)
				if _, err := f.s.token(f.a, f.who(f.a, "u1"), ""); err != nil {
					t.Fatal(err)
				}
				return f.row(f.a, "u1").Scopes
			}
			if got := refreshed("plan"); !slices.Equal(got, []string{ScopePlan}) {
				t.Errorf("a refresh brought back %v", got)
			}
			if got := refreshed("plan billing"); !slices.Equal(got, []string{ScopePlan, ScopeBilling}) {
				t.Errorf("a scope the portal returned was not stored: %v", got)
			}
		})
	}
}
