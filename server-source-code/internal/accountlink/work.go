package accountlink

import (
	"context"
	"errors"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const (
	outboxBatch    = 50
	outboxGiveUp   = 14 * 24 * time.Hour
	outboxFirstTry = time.Minute
	outboxLastTry  = 6 * time.Hour
)

func (s *Service) ready(ctx context.Context) bool {
	return s.Served(ctx) && s.cfg.WeakKey == "" && s.enc != nil && s.cfg.HandoffReady
}

// Sweep runs one context's daily work: end expired links, then prove again, or register when there is no link.
// again is when to run it once more before the next day, or 0.
func (s *Service) Sweep(ctx context.Context) (again time.Duration, err error) {
	if !s.ready(ctx) {
		return 0, nil
	}
	l, _, err := s.stored(ctx)
	if errors.Is(err, ErrCopied) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if err := s.store.Purge(ctx, s.now().Add(-outboxGiveUp)); err != nil {
		return 0, err
	}
	if m, known := s.portalMeta(ctx); !known || !m.usable() || s.disabledHere(ctx) {
		return 0, nil
	}
	if l == nil {
		return 0, s.sweepRegister(ctx)
	}
	err = s.prove(ctx, true, workLimit)
	switch {
	case hasCode(err, codeInvalidClient):
		return 0, s.sweepRegister(ctx)
	case hasCode(err, codeNotFound):
		return refusalPause, nil
	}
	return 0, err
}

func (s *Service) sweepRegister(ctx context.Context) error {
	blocked, err := s.licence.ProofBlocked(ctx)
	if err != nil || blocked != "" {
		return err
	}
	_, err = s.register(ctx, true, workLimit)
	return err
}

// OutboxDue reports whether this context has revocations to send. It makes no outgoing call.
func (s *Service) OutboxDue(ctx context.Context) bool {
	if !s.ready(ctx) {
		return false
	}
	rows, err := s.store.DueRevocations(ctx, 1)
	return err == nil && len(rows) > 0
}

// Outbox sends this context's due revocations, once GET /server has shown that the credential is live.
func (s *Service) Outbox(ctx context.Context) error {
	if !s.ready(ctx) || s.disabledHere(ctx) {
		return nil
	}
	l, _, err := s.stored(ctx)
	if errors.Is(err, ErrCopied) || (err == nil && l == nil) {
		return nil
	}
	if err != nil {
		return err
	}
	rows, err := s.store.DueRevocations(ctx, outboxBatch)
	if err != nil || len(rows) == 0 {
		return err
	}
	a, live, err := asServer(ctx, s, func(ctx context.Context, l *serverLink) (serverAnswer, error) {
		return s.client.server(ctx, l.credential)
	})
	if err != nil {
		for _, r := range rows {
			if rerr := s.retryLater(ctx, r); rerr != nil {
				return rerr
			}
		}
		return nil
	}
	if err := s.store.RecordServerOK(ctx, live.clientID, a.Company, a.ProofDueAt); err != nil {
		return err
	}
	for _, r := range rows {
		if err := s.sendRevocation(ctx, live, r); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) sendRevocation(ctx context.Context, l *serverLink, r store.AccountLinkRevocation) error {
	if r.ClientID != l.clientID {
		return s.store.DropRevocation(ctx, r.ID)
	}
	token, err := unseal(s.enc, l.install, userRow(r.UserID), kindRefresh, r.TokenEnc)
	if err != nil {
		return s.store.DropRevocation(ctx, r.ID)
	}
	if err := s.client.revoke(ctx, l.credential, token); err != nil {
		return s.retryLater(ctx, r)
	}
	return s.store.DropRevocation(ctx, r.ID)
}

func (s *Service) retryLater(ctx context.Context, r store.AccountLinkRevocation) error {
	if s.now().Sub(r.CreatedAt) > outboxGiveUp {
		return s.store.DropRevocation(ctx, r.ID)
	}
	return s.store.RetryRevocation(ctx, r.ID, s.now().Add(outboxDelay(r.Attempts)))
}

func outboxDelay(attempts int) time.Duration {
	d := outboxFirstTry
	for i := 0; i < attempts && d < outboxLastTry; i++ {
		d *= 2
	}
	return min(d, outboxLastTry)
}
