package accountlink

import (
	"context"
	"errors"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const (
	eventServerConnected = "account_link_server_connected"
	eventServerReconnect = "account_link_server_reconnect_needed"
	eventServerCopied    = "account_link_server_copy_detected"
	eventUserLinked      = "account_link_user_linked"
	eventUserUnlinked    = "account_link_user_unlinked"
	eventBillingViewed   = "account_link_billing_viewed"
	eventBrowserProved   = "account_link_browser_proved"

	EventUserRefused = "account_link_user_refused"
)

func (s *Service) checkCopied(ctx context.Context) (bool, error) {
	return s.store.CheckCluster(ctx, s.licence.ClusterIdentifier(ctx), store.AuditEntry{Event: eventServerCopied, Success: true})
}

// connected reports whether the stored credential belongs to the configured portal; another portal's is never sent anywhere.
func (s *Service) connected(srv *store.AccountLinkServer) bool {
	return srv.Status == store.AccountLinkActive && srv.PortalOrigin == s.cfg.PortalOrigin
}

type serverLink struct {
	credential
	install string
}

// stored returns the usable server credential, or nil when there is none. It is the gate before every call: a copied database never gets past it.
func (s *Service) stored(ctx context.Context) (*serverLink, *store.AccountLinkServer, error) {
	copied, err := s.checkCopied(ctx)
	if err != nil {
		return nil, nil, err
	}
	if copied {
		return nil, nil, ErrCopied
	}
	srv, err := s.store.Server(ctx)
	if err != nil || !s.connected(srv) {
		return nil, srv, err
	}
	install, err := s.licence.InstallID(ctx)
	if err != nil {
		return nil, nil, err
	}
	secret, err := unseal(s.enc, install, rowServer, kindClientSecret, srv.ClientSecretEnc)
	if err != nil {
		return nil, srv, nil
	}
	return &serverLink{credential: credential{clientID: srv.ClientID, secret: secret}, install: install}, srv, nil
}

func (s *Service) serverLink(ctx context.Context, wait time.Duration) (*serverLink, error) {
	l, _, err := s.stored(ctx)
	if err != nil || l != nil {
		return l, err
	}
	return s.register(ctx, false, wait)
}

func workKey(work string, bySweep bool) string {
	if bySweep {
		return work + "|sweep"
	}
	return work
}

// register gets a proof and a new credential. bySweep ignores the pauses that keep page views from asking too often.
func (s *Service) register(ctx context.Context, bySweep bool, wait time.Duration) (*serverLink, error) {
	return shared(ctx, s, workKey("register", bySweep), wait, func(ctx context.Context) (*serverLink, error) {
		unlock, err := s.lock(ctx, keyLockServer)
		if err != nil {
			return nil, err
		}
		defer unlock()
		l, srv, err := s.stored(ctx)
		if err != nil || l != nil {
			return l, err
		}
		if s.cfg.WeakKey != "" {
			return nil, ErrServerLink
		}
		if blocked, err := s.licence.ProofBlocked(ctx); err != nil || blocked != "" {
			return nil, errors.Join(ErrServerLink, err)
		}
		if !bySweep {
			if s.paused(ctx, keyRegister) {
				return nil, ErrServerLink
			}
			if srv.Status == store.AccountLinkReconnect && !s.claim(ctx, keyReregister, reregisterOnce) {
				return nil, ErrServerLink
			}
		}
		l, err = s.registerNow(ctx, srv.Revision)
		if err != nil && !errors.Is(err, context.Canceled) {
			s.pause(ctx, keyRegister, pauseAfter(err))
			if rerr := s.store.RecordServerError(ctx, errorCode(err)); rerr != nil {
				s.logWarn(ctx, "account link error not recorded", rerr)
			}
			s.logWarn(ctx, "account link registration failed", err)
		}
		return l, err
	})
}

func (s *Service) registerNow(ctx context.Context, revision int64) (*serverLink, error) {
	install, err := s.licence.InstallID(ctx)
	if err != nil {
		return nil, err
	}
	proof, err := s.proof(ctx)
	if err != nil {
		return nil, err
	}
	origin := "https://" + hostctx.TenantHostKey(ctx)
	a, err := s.client.register(ctx, proof, origin)
	if err != nil {
		return nil, s.observe(ctx, err)
	}
	sealed, err := seal(s.enc, install, rowServer, kindClientSecret, a.ClientSecret)
	if err != nil {
		return nil, err
	}
	err = s.store.SaveRegistration(ctx, revision, store.AccountLinkRegistration{
		ClientID: a.ClientID, ClientSecretEnc: sealed, PortalOrigin: s.cfg.PortalOrigin, ReturnOrigin: origin,
		Company: a.Company, ClusterID: s.licence.ClusterIdentifier(ctx), ProofDueAt: a.ProofDueAt,
	}, store.AuditEntry{Event: eventServerConnected, Success: true, Metadata: map[string]any{"client_id": a.ClientID}})
	if err != nil {
		return nil, err
	}
	return &serverLink{credential: credential{clientID: a.ClientID, secret: a.ClientSecret}, install: install}, nil
}

func (s *Service) proof(ctx context.Context) (string, error) {
	host := hostctx.TenantHostKey(ctx)
	if !s.proofs.allow(host, true) {
		return "", license.ErrProofUnavailable
	}
	p, err := s.licence.InstallProof(ctx)
	switch {
	case errors.Is(err, license.ErrProofServerError):
		s.proofs.done(host, true, outcomeServerError)
	case errors.Is(err, license.ErrProofUnavailable):
		s.proofs.done(host, true, outcomeFailed)
	case errors.Is(err, context.Canceled):
		s.proofs.done(host, true, outcomeIgnored)
	default:
		s.proofs.done(host, true, outcomeAnswered)
	}
	return p, err
}

// prove renews the server's proof. A refusal other than invalid_client keeps the link.
func (s *Service) prove(ctx context.Context, bySweep bool, wait time.Duration) error {
	_, err := shared(ctx, s, workKey("prove", bySweep), wait, func(ctx context.Context) (struct{}, error) {
		unlock, err := s.lock(ctx, keyLockServer)
		if err != nil {
			return struct{}{}, err
		}
		defer unlock()
		l, _, err := s.stored(ctx)
		if err != nil {
			return struct{}{}, err
		}
		if l == nil || (!bySweep && s.paused(ctx, keyProve)) {
			return struct{}{}, ErrServerLink
		}
		err = s.proveNow(ctx, l)
		if err != nil && !errors.Is(err, context.Canceled) {
			s.pause(ctx, keyProve, pauseAfter(err))
			if hasCode(err, codeInvalidClient) {
				s.dropServer(ctx, l)
				return struct{}{}, err
			}
			if rerr := s.store.RecordServerError(ctx, errorCode(err)); rerr != nil {
				s.logWarn(ctx, "account link error not recorded", rerr)
			}
			s.logWarn(ctx, "account link proof failed", err)
		}
		return struct{}{}, err
	})
	return err
}

func (s *Service) proveNow(ctx context.Context, l *serverLink) error {
	proof, err := s.proof(ctx)
	if err != nil {
		return err
	}
	a, err := s.client.prove(ctx, l.credential, proof)
	if err != nil {
		return s.observe(ctx, err)
	}
	return s.store.RecordServerOK(ctx, l.clientID, a.Company, a.ProofDueAt)
}

func (s *Service) dropServer(ctx context.Context, l *serverLink) {
	err := s.store.SetServerReconnect(ctx, l.clientID, codeInvalidClient, store.AuditEntry{Event: eventServerReconnect, Success: true, Metadata: map[string]any{"client_id": l.clientID, "reason": codeInvalidClient}})
	if err != nil {
		s.logWarn(ctx, "account link credential not dropped", err)
	}
}

// asServer runs a call that needs the server credential, proving again or registering again once when the portal asks for it.
func asServer[T any](ctx context.Context, s *Service, call func(context.Context, *serverLink) (T, error)) (T, *serverLink, error) {
	return asServerWithin(ctx, s, waitLimit, call)
}

// asServerWithin waits at most wait for a proof or a registration.
func asServerWithin[T any](ctx context.Context, s *Service, wait time.Duration, call func(context.Context, *serverLink) (T, error)) (T, *serverLink, error) {
	var zero T
	l, err := s.serverLink(ctx, wait)
	if err != nil {
		return zero, nil, err
	}
	v, err := call(ctx, l)
	if hasCode(err, codeProofRequired) {
		if err = s.prove(ctx, false, wait); err == nil {
			v, err = call(ctx, l)
		}
	}
	if hasCode(err, codeInvalidClient) {
		s.dropServer(ctx, l)
		if l, err = s.serverLink(ctx, wait); err != nil {
			return zero, nil, err
		}
		v, err = call(ctx, l)
	}
	return v, l, s.observe(ctx, err)
}

func pauseAfter(err error) time.Duration {
	var ae *APIError
	var pe *license.ProofError
	switch {
	case errors.As(err, &ae):
		if ae.Code == codeNotFound || ae.Code == codeAccessDenied {
			return refusalPause
		}
		return max(ae.RetryAfter, failurePause)
	case errors.As(err, &pe):
		return max(pe.RetryAfter, failurePause)
	}
	return failurePause
}

func errorCode(err error) string {
	var ae *APIError
	var pe *license.ProofError
	switch {
	case errors.As(err, &ae):
		return ae.Code
	case errors.As(err, &pe):
		return cleanCode(pe.Code)
	case errors.Is(err, license.ErrProofUnavailable):
		return "licence_service_unavailable"
	case errors.Is(err, ErrUnavailable):
		return "portal_unavailable"
	case errors.Is(err, ErrDisabled):
		return codeLinkDisabled
	}
	return "internal"
}
