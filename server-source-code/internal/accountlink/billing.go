package accountlink

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const (
	billingFresh = 5 * time.Minute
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

type cachedBilling struct {
	AsOf    time.Time `json:"as_of"`
	Billing Billing   `json:"billing"`
}

func (s *Service) dropBilling(ctx context.Context, grantID string) {
	if rdb := s.rdb(ctx); rdb != nil {
		rdb.Del(context.WithoutCancel(ctx), hostctx.TenantKey(ctx, keyBilling+grantID))
	}
}

func (s *Service) cachedBilling(ctx context.Context, install, grantID string, page int) *cachedBilling {
	rdb := s.rdb(ctx)
	if rdb == nil {
		return nil
	}
	v, err := rdb.HGet(ctx, hostctx.TenantKey(ctx, keyBilling+grantID), strconv.Itoa(page)).Result()
	if err != nil {
		return nil
	}
	plain, err := unseal(s.enc, install, grantRow(grantID), kindBilling, v)
	if err != nil {
		return nil
	}
	var c cachedBilling
	if json.Unmarshal([]byte(plain), &c) != nil || c.Billing.Page != page || s.now().Sub(c.AsOf) > billingStale {
		return nil
	}
	return &c
}

func (s *Service) cacheBilling(ctx context.Context, install, grantID string, page int, c cachedBilling) {
	rdb := s.rdb(ctx)
	b, err := json.Marshal(c)
	if err != nil || rdb == nil {
		return
	}
	sealed, err := seal(s.enc, install, grantRow(grantID), kindBilling, string(b))
	if err != nil {
		return
	}
	key := hostctx.TenantKey(ctx, keyBilling+grantID)
	pipe := rdb.TxPipeline()
	pipe.HSet(ctx, key, strconv.Itoa(page), sealed)
	pipe.Expire(ctx, key, billingStale)
	if _, err := pipe.Exec(ctx); err != nil {
		s.logWarn(ctx, "account link billing not cached", err)
	}
}

// Billing returns one page of the user's billing figures, the last known ones when the portal does not answer.
func (s *Service) Billing(ctx context.Context, userID string, page int) (*BillingView, error) {
	page = min(max(page, 1), MaxBillingPage)
	copied, err := s.checkCopied(ctx)
	if err != nil {
		return nil, err
	}
	if copied {
		return nil, ErrCopied
	}
	srv, err := s.store.Server(ctx)
	if err != nil {
		return nil, err
	}
	l, err := s.store.Link(ctx, userID)
	switch {
	case err != nil:
		return nil, err
	case l == nil:
		return nil, ErrNotLinked
	case !s.live(srv, l):
		return nil, ErrReconnect
	case !slices.Contains(l.Scopes, ScopeBilling):
		return nil, ErrNeedsScope
	}
	install, err := s.licence.InstallID(ctx)
	if err != nil {
		return nil, err
	}
	known := s.cachedBilling(ctx, install, l.GrantID, page)
	if known != nil && s.now().Sub(known.AsOf) < billingFresh {
		return &BillingView{Billing: known.Billing, AsOf: known.AsOf}, nil
	}
	fetched, err := shared(ctx, s, "billing|"+userID+"|"+strconv.Itoa(page), waitLimit, func(ctx context.Context) (*cachedBilling, error) {
		unlock, err := s.lock(ctx, keyLockRead+userID)
		if err != nil {
			return nil, err
		}
		defer unlock()
		if c := s.cachedBilling(ctx, install, l.GrantID, page); c != nil && s.now().Sub(c.AsOf) < billingFresh {
			return c, nil
		}
		return s.fetchBilling(ctx, install, userID, page)
	})
	if err == nil {
		return &BillingView{Billing: fetched.Billing, AsOf: fetched.AsOf}, nil
	}
	if known != nil && showsLastKnown(err) {
		return &BillingView{Billing: known.Billing, AsOf: known.AsOf, Stale: true}, nil
	}
	return nil, err
}

func showsLastKnown(err error) bool {
	var ae *APIError
	if errors.As(err, &ae) {
		return ae.Code == codeTemporarilyUnavail || ae.Code == codeRateLimited || ae.Code == codeProofRequired || ae.Code == codeInvalidAnswer
	}
	return !errors.Is(err, ErrReconnect) && !errors.Is(err, ErrNotLinked) && !errors.Is(err, ErrNeedsScope) && !errors.Is(err, ErrBillingRole) &&
		!errors.Is(err, ErrDisabled) && !errors.Is(err, ErrCopied)
}

func (s *Service) fetchBilling(ctx context.Context, install, userID string, page int) (*cachedBilling, error) {
	t, err := s.token(ctx, userID, "")
	if err != nil {
		return nil, err
	}
	if err := s.heldBack(ctx, t.link.GrantID); err != nil {
		return nil, err
	}
	b, err := s.client.billing(ctx, t.access, page)
	if hasCode(err, codeProofRequired) {
		if perr := s.prove(ctx, false, waitLimit); hasCode(perr, codeInvalidClient) {
			s.dropBilling(ctx, t.link.GrantID)
			return nil, ErrReconnect
		} else if perr != nil {
			return nil, perr
		}
		b, err = s.client.billing(ctx, t.access, page)
	}
	if hasCode(err, codeInvalidToken) {
		if t, err = s.token(ctx, userID, t.access); err != nil {
			return nil, err
		}
		b, err = s.client.billing(ctx, t.access, page)
	}
	switch {
	case err == nil:
		b.Page = page
		c := cachedBilling{AsOf: s.now().UTC().Truncate(time.Second), Billing: *b}
		s.cacheBilling(ctx, install, t.link.GrantID, page, c)
		return &c, nil
	case hasCode(err, codeInvalidToken), hasCode(err, codeInvalidGrant):
		return nil, s.endLink(ctx, &t.link, codeInvalidGrant)
	case hasCode(err, codeBillingRole):
		s.dropBilling(ctx, t.link.GrantID)
		return nil, ErrBillingRole
	case hasCode(err, codeInsufficientScope):
		s.dropBilling(ctx, t.link.GrantID)
		s.recheckMeta()
		left := slices.DeleteFunc(slices.Clone(t.link.Scopes), func(v string) bool { return v == ScopeBilling })
		if err := s.store.SetScopes(ctx, userID, t.link.GrantID, t.link.Scopes, left); err != nil {
			return nil, err
		}
		return nil, ErrNeedsScope
	}
	s.holdBack(ctx, t.link.GrantID, err)
	return nil, s.observe(ctx, err)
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
