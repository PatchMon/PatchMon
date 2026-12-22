package accountlink

import (
	"context"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const (
	coverFresh = 5 * time.Minute
	coverStale = 24 * time.Hour
	keyCover   = "acctlink:cover:"
)

// Cover is the support cover of this context's licence. Its numbers are for showing only: nothing may refuse a ticket because of them.
type Cover struct {
	Plan        string  `json:"plan"`
	Included    bool    `json:"included"`
	BestEffort  bool    `json:"best_effort"`
	Unlimited   bool    `json:"unlimited"`
	Allowed     *int    `json:"allowed"`
	Used        int     `json:"used"`
	Over        *int    `json:"over"`
	PeriodStart *string `json:"period_start"`
	PeriodEnd   *string `json:"period_end"`
	JoinsOpen   bool    `json:"joins_open"`
}

type CoverView struct {
	Unknown bool `json:"unknown"`
	*Cover
	AsOf  time.Time `json:"as_of"`
	Stale bool      `json:"stale"`
}

type coverAnswer struct {
	Unknown bool `json:"unknown"`
	Cover
	AsOf *time.Time `json:"as_of"`
}

func (s *Service) coverView(a *coverAnswer) CoverView {
	if a == nil || a.Unknown || a.Plan == "" {
		return CoverView{Unknown: true, AsOf: s.stamp()}
	}
	v := CoverView{Cover: &a.Cover, AsOf: s.stamp()}
	if a.AsOf != nil {
		v.AsOf = a.AsOf.UTC()
	}
	return v
}

func coverSlot(clientID string) cacheSlot {
	return cacheSlot{key: keyCover + clientID, field: "cover", row: rowServer, kind: kindCover, keep: coverStale}
}

// keepCover stores a known cover. An unknown one never replaces what was known, and is never shown as known either.
func (s *Service) keepCover(ctx context.Context, install, clientID string, v CoverView) {
	if !v.Unknown {
		writeCache(ctx, s, install, coverSlot(clientID), cached[CoverView]{AsOf: s.stamp(), Value: v})
	}
}

// Cover returns the support cover, linked or not: it belongs to the server, not to a person.
func (s *Service) Cover(ctx context.Context) (*CoverView, error) {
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
	var known *cached[CoverView]
	if s.connected(srv) {
		install, err := s.licence.InstallID(ctx)
		if err != nil {
			return nil, err
		}
		known = readCache[CoverView](ctx, s, install, coverSlot(srv.ClientID))
		if known != nil && s.now().Sub(known.AsOf) < coverFresh {
			return &known.Value, nil
		}
	}
	fetched, err := shared(ctx, s, "cover", waitLimit, s.fetchCover)
	if err == nil {
		return fetched, nil
	}
	if known != nil && showsLastKnown(err) {
		known.Value.Stale = true
		return &known.Value, nil
	}
	return nil, err
}

func (s *Service) fetchCover(ctx context.Context) (*CoverView, error) {
	a, l, err := asServer(ctx, s, func(ctx context.Context, l *serverLink) (serverAnswer, error) {
		if err := s.heldBack(ctx, l.clientID); err != nil {
			return serverAnswer{}, err
		}
		a, err := s.client.server(ctx, l.credential)
		s.holdBack(ctx, l.clientID, err)
		return a, err
	})
	if err != nil {
		return nil, err
	}
	if a.Status != store.AccountLinkActive {
		return nil, ErrServerLink
	}
	v := s.coverView(a.Support)
	s.keepCover(ctx, l.install, l.clientID, v)
	return &v, nil
}
