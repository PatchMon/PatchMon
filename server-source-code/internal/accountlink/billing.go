package accountlink

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const (
	billingFresh = 10 * time.Second
	billingStale = 24 * time.Hour
	keyBilling   = "acctlink:billing:"
	keyViewed    = "acctlink:viewed:"

	MaxBillingPage = 100
)

type BillingView struct {
	Billing
	AsOf  time.Time `json:"as_of"`
	Stale bool      `json:"stale"`
}

func billingSlot(grantID string, page int) cacheSlot {
	return cacheSlot{key: keyBilling + grantID, field: strconv.Itoa(page), row: grantRow(grantID), kind: kindBilling, keep: billingStale}
}

// Billing returns one page of the user's billing figures, the last known ones when the portal does not answer.
func (s *Service) Billing(ctx context.Context, who Person, page int) (*BillingView, error) {
	page = min(max(page, 1), MaxBillingPage)
	l, install, err := s.linkFor(ctx, who, ScopeBilling)
	if err != nil {
		return nil, err
	}
	slot := billingSlot(l.GrantID, page)
	known := readCache[Billing](ctx, s, install, slot)
	if known != nil && s.now().Sub(known.AsOf) < billingFresh {
		return &BillingView{Billing: known.Value, AsOf: known.AsOf}, nil
	}
	fetched, err := shared(ctx, s, "billing|"+who.work()+"|"+strconv.Itoa(page), waitLimit, func(ctx context.Context) (*cached[Billing], error) {
		unlock, err := s.lock(ctx, keyLockRead+who.UserID)
		if err != nil {
			return nil, err
		}
		defer unlock()
		if c := readCache[Billing](ctx, s, install, slot); c != nil && s.now().Sub(c.AsOf) < billingFresh {
			return c, nil
		}
		return s.fetchBilling(ctx, install, who, page)
	})
	if err == nil {
		return &BillingView{Billing: fetched.Value, AsOf: fetched.AsOf}, nil
	}
	if known != nil && showsLastKnown(err) {
		return &BillingView{Billing: known.Value, AsOf: known.AsOf, Stale: true}, nil
	}
	return nil, err
}

func showsLastKnown(err error) bool {
	var ae *APIError
	if errors.As(err, &ae) {
		return ae.Code == codeTemporarilyUnavail || ae.Code == codeRateLimited || ae.Code == codeProofRequired || ae.Code == codeInvalidAnswer || ae.Code == codeCoverUnknown
	}
	return !errors.Is(err, ErrReconnect) && !errors.Is(err, ErrNotLinked) && !errors.Is(err, ErrNeedsScope) && !errors.Is(err, ErrBillingRole) &&
		!errors.Is(err, ErrDisabled) && !errors.Is(err, ErrBrowserUnknown) && !errors.Is(err, ErrCopied)
}

func (s *Service) fetchBilling(ctx context.Context, install string, who Person, page int) (*cached[Billing], error) {
	b, t, err := asPerson(ctx, s, who, ScopeBilling, func(ctx context.Context, access string) (*Billing, error) {
		return s.client.billing(ctx, access, page)
	})
	if t != nil && hasCode(err, codeBillingRole) {
		s.dropCache(ctx, keyBilling+t.link.GrantID)
		return nil, ErrBillingRole
	}
	if err != nil {
		return nil, err
	}
	b.Page = page
	c := cached[Billing]{AsOf: s.stamp(), Value: *b}
	writeCache(ctx, s, install, billingSlot(t.link.GrantID, page), c)
	return &c, nil
}

func (s *Service) RecordBillingViewed(ctx context.Context, userID, ip, userAgent string) {
	day := s.now().UTC().Format("2006-01-02")
	if s.audit == nil || !s.claim(ctx, keyViewed+day+":"+userID, 25*time.Hour) {
		return
	}
	if err := s.audit.Record(ctx, store.AuditEntry{Event: eventBillingViewed, ActorUserID: userID, IPAddress: ip, UserAgent: userAgent, Success: true}); err != nil {
		s.logWarn(ctx, "account link audit not written", err)
	}
}
