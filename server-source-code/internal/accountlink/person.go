package accountlink

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const (
	refreshMargin = time.Minute
	accessMax     = time.Hour
	refreshMax    = 365 * 24 * time.Hour

	// LinkLimit is how long an assertion is held at most.
	LinkLimit = 15 * time.Second
)

func unlinkedAudit(userID, grantID, reason string) store.AuditEntry {
	return store.AuditEntry{Event: eventUserUnlinked, TargetUserID: userID, Success: true, Metadata: map[string]any{"grant_id": grantID, "reason": reason}}
}

func (s *Service) endLink(ctx context.Context, l *store.AccountLinkUser, reason string) error {
	if err := s.store.SetLinkReconnect(ctx, l.UserID, l.GrantID, unlinkedAudit(l.UserID, l.GrantID, reason)); err != nil {
		return err
	}
	s.dropGrant(ctx, l.GrantID)
	return ErrReconnect
}

// linkFor returns the user's live link when it covers scope, or says why it cannot be used.
func (s *Service) linkFor(ctx context.Context, who Person, scope string) (*store.AccountLinkUser, string, error) {
	copied, err := s.checkCopied(ctx)
	if err != nil {
		return nil, "", err
	}
	if copied {
		return nil, "", ErrCopied
	}
	srv, err := s.store.Server(ctx)
	if err != nil {
		return nil, "", err
	}
	l, err := s.store.Link(ctx, who.UserID)
	switch {
	case err != nil:
		return nil, "", err
	case l == nil:
		return nil, "", ErrNotLinked
	case !who.owns(l):
		return nil, "", ErrBrowserUnknown
	case !s.live(srv, l):
		return nil, "", ErrReconnect
	case !slices.Contains(l.Scopes, scope):
		return nil, "", ErrNeedsScope
	}
	install, err := s.licence.InstallID(ctx)
	return l, install, err
}

func asPerson[T any](ctx context.Context, s *Service, who Person, scope string, call func(context.Context, string) (T, error)) (T, *personToken, error) {
	return asPersonWith(ctx, s, who, scope, "", call)
}

// asPersonWith runs a repeatable call with the user's token, proving again or refreshing once when the portal asks for it.
// A limit that belongs to one kind of call only is kept under its own name in limit, so that it does not stop the person's other calls.
func asPersonWith[T any](ctx context.Context, s *Service, who Person, scope, limit string, call func(context.Context, string) (T, error)) (T, *personToken, error) {
	var zero T
	t, err := s.token(ctx, who, "")
	if err != nil {
		return zero, nil, err
	}
	if err := s.heldBack(ctx, t.link.GrantID); err != nil {
		return zero, t, err
	}
	if limit != "" {
		if err := s.heldBack(ctx, limit+t.link.GrantID); err != nil {
			return zero, t, err
		}
	}
	v, err := call(ctx, t.access)
	if hasCode(err, codeProofRequired) {
		if perr := s.proveFor(ctx, t); perr != nil {
			return zero, t, perr
		}
		v, err = call(ctx, t.access)
	}
	if hasCode(err, codeInvalidToken) {
		if t, err = s.token(ctx, who, t.access); err != nil {
			return zero, nil, err
		}
		v, err = call(ctx, t.access)
	}
	if err != nil {
		s.holdBack(ctx, limit+t.link.GrantID, err)
		return zero, t, s.settle(ctx, t, scope, err)
	}
	return v, t, nil
}

func (s *Service) proveFor(ctx context.Context, t *personToken) error {
	err := s.prove(ctx, false, waitLimit)
	if hasCode(err, codeInvalidClient) {
		s.dropGrant(ctx, t.link.GrantID)
		return ErrReconnect
	}
	return err
}

// settle applies what a final refusal means for the stored link and returns the error to show.
func (s *Service) settle(ctx context.Context, t *personToken, scope string, err error) error {
	switch {
	case hasCode(err, codeInvalidToken), hasCode(err, codeInvalidGrant):
		return s.endLink(ctx, &t.link, codeInvalidGrant)
	case hasCode(err, codeInsufficientScope):
		s.dropGrant(ctx, t.link.GrantID)
		s.recheckMeta()
		left := slices.DeleteFunc(slices.Clone(t.link.Scopes), func(v string) bool { return v == scope })
		if err := s.store.SetScopes(ctx, t.link.UserID, t.link.GrantID, t.link.Scopes, left); err != nil {
			return err
		}
		return ErrNeedsScope
	}
	return s.observe(ctx, err)
}

type personToken struct {
	access string
	link   store.AccountLinkUser
}

func (s *Service) usable(ctx context.Context, who Person, rejected string, margin time.Duration) (*personToken, *store.AccountLinkUser, error) {
	l, err := s.store.Link(ctx, who.UserID)
	switch {
	case err != nil:
		return nil, nil, err
	case l == nil:
		return nil, nil, ErrNotLinked
	case !who.owns(l):
		return nil, nil, ErrBrowserUnknown
	case l.Status != store.AccountLinkLinked:
		return nil, nil, ErrReconnect
	}
	install, err := s.licence.InstallID(ctx)
	if err != nil {
		return nil, nil, err
	}
	access, err := unseal(s.enc, install, userRow(who.UserID), kindAccess, l.AccessTokenEnc)
	if err == nil && access != rejected && s.now().Add(margin).Before(l.AccessExpiresAt) {
		return &personToken{access: access, link: *l}, l, nil
	}
	return nil, l, nil
}

// token returns an access token for the user, refreshing it when it is about to end or is the rejected one.
func (s *Service) token(ctx context.Context, who Person, rejected string) (*personToken, error) {
	return s.tokenFor(ctx, who, rejected, refreshMargin)
}

// tokenFor is token for a call that needs it to stay valid for margin.
func (s *Service) tokenFor(ctx context.Context, who Person, rejected string, margin time.Duration) (*personToken, error) {
	t, _, err := s.usable(ctx, who, rejected, margin)
	if err != nil || t != nil {
		return t, err
	}
	work := "refresh|" + margin.String() + "|" + who.work()
	if rejected != "" {
		work = "replace|" + who.work()
	}
	return shared(ctx, s, work, waitLimit, func(ctx context.Context) (*personToken, error) {
		unlock, err := s.lock(ctx, keyLockUser+who.UserID)
		if err != nil {
			return nil, err
		}
		defer unlock()
		t, l, err := s.usable(ctx, who, rejected, margin)
		if err != nil || t != nil {
			return t, err
		}
		return s.refresh(ctx, l)
	})
}

func (s *Service) refresh(ctx context.Context, l *store.AccountLinkUser) (*personToken, error) {
	install, err := s.licence.InstallID(ctx)
	if err != nil {
		return nil, err
	}
	sent, err := unseal(s.enc, install, userRow(l.UserID), kindRefresh, l.RefreshTokenEnc)
	if err != nil {
		return nil, s.endLink(ctx, l, "unreadable")
	}
	if err := s.heldBack(ctx, l.GrantID); err != nil {
		return nil, err
	}
	denied := false
	a, srv, err := asServer(ctx, s, func(ctx context.Context, srv *serverLink) (tokenAnswer, error) {
		if srv.clientID != l.ClientID {
			return tokenAnswer{}, ErrReconnect
		}
		a, err := s.client.refresh(ctx, srv.credential, sent)
		denied = hasCode(err, codeAccessDenied)
		if err != nil {
			s.holdBack(ctx, l.GrantID, err)
		}
		return a, err
	})
	switch {
	case denied:
		return nil, s.endLink(ctx, l, codeAccessDenied)
	case errors.Is(err, ErrReconnect):
		return nil, s.endLink(ctx, l, "server_changed")
	case hasCode(err, codeInvalidGrant):
		return nil, s.endLink(ctx, l, codeInvalidGrant)
	case err != nil:
		return nil, err
	}
	next, err := s.sealTokens(install, l.UserID, a)
	if err != nil {
		return nil, err
	}
	if byCode(l) {
		next.Scopes = onlyEnrolledScopes(next.Scopes)
	}
	saved, err := s.store.SaveRefresh(ctx, l.UserID, l.GrantID, l.RefreshTokenEnc, next)
	if err != nil {
		return nil, err
	}
	if saved {
		link := *l
		link.AccountLinkTokens = next
		return &personToken{access: a.AccessToken, link: link}, nil
	}
	current, err := s.store.Link(ctx, l.UserID)
	if err != nil {
		return nil, err
	}
	if current == nil || current.GrantID != l.GrantID {
		s.revokeGrant(ctx, srv, l.UserID, a.RefreshToken)
	}
	t, _, err := s.usable(ctx, personOf(*l), "", 0)
	if err == nil && t == nil {
		err = ErrUnavailable
	}
	return t, err
}

func (s *Service) sealTokens(install, userID string, a tokenAnswer) (store.AccountLinkTokens, error) {
	access, err := seal(s.enc, install, userRow(userID), kindAccess, a.AccessToken)
	if err != nil {
		return store.AccountLinkTokens{}, err
	}
	refresh, err := seal(s.enc, install, userRow(userID), kindRefresh, a.RefreshToken)
	if err != nil {
		return store.AccountLinkTokens{}, err
	}
	now := s.now()
	return store.AccountLinkTokens{
		Scopes: strings.Fields(a.Scope), AccessTokenEnc: access, AccessExpiresAt: now.Add(lifetime(a.ExpiresIn, accessMax)),
		RefreshTokenEnc: refresh, RefreshExpiresAt: now.Add(lifetime(a.RefreshExpiresIn, refreshMax)),
	}, nil
}

func lifetime(secs int64, most time.Duration) time.Duration {
	return time.Duration(min(max(secs, 0), int64(most/time.Second))) * time.Second
}

// revokeGrant ends a grant nobody will hold, through the outbox when the portal does not answer.
func (s *Service) revokeGrant(ctx context.Context, srv *serverLink, userID, refreshToken string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), callTimeout+waitLimit)
	defer cancel()
	err := s.client.revoke(ctx, srv.credential, refreshToken)
	if err == nil || hasCode(err, codeInvalidClient) {
		return
	}
	sealed, serr := seal(s.enc, srv.install, userRow(userID), kindRefresh, refreshToken)
	if serr == nil {
		serr = s.store.QueueRevocation(ctx, srv.clientID, userID, sealed)
	}
	if serr != nil {
		s.logWarn(ctx, "account link grant not queued for revocation", serr)
	}
}

// LinkRequest is a verified portal assertion for a user whose session has passed every check.
type LinkRequest struct {
	UserID        string
	SessionID     string
	Email         string
	PortalSubject *string
	// Contact is the assertion's subject.
	Contact   string
	Assertion string
	// BrowserKey is the key for a new link; empty means a random one.
	BrowserKey string
	IPAddress  string
	UserAgent  string
	Uses       Uses
}

// Link exchanges the assertion and saves the person link. Errors from the store say why nothing was saved; the new grant is then revoked.
// Nobody waits for it, so it has the whole LinkLimit for a server that still has to connect.
func (s *Service) Link(ctx context.Context, req LinkRequest) error {
	_, err := s.link(ctx, req, false, LinkLimit)
	return err
}

// link leaves a live link of the same contact alone unless there is something worth asking for: an exchange ends the grant before it.
func (s *Service) link(ctx context.Context, req LinkRequest, asked bool, wait time.Duration) (browserKey string, err error) {
	limit := LinkLimit
	if d, ok := ctx.Deadline(); ok {
		limit = min(limit, time.Until(d))
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), limit)
	defer cancel()
	scopes := s.enabledScopes(ctx, req.Uses)
	if len(missingScopes(scopes, nil)) == 0 {
		return "", ErrUnavailable
	}
	if req.BrowserKey == "" {
		req.BrowserKey = rand.Text()
	}
	unlock, err := s.lock(ctx, keyLockUser+req.UserID)
	if err != nil {
		return "", err
	}
	defer unlock()
	l, err := s.liveLink(ctx, req)
	if err != nil {
		return "", err
	}
	if l != nil && len(s.worthAsking(ctx, l, scopes, asked)) == 0 {
		s.recordBrowser(ctx, req, l.GrantID)
		return l.BrowserKey, nil
	}
	scopes = s.withPortalLinks(ctx, scopes)
	a, srv, err := asServerWithin(ctx, s, wait, func(ctx context.Context, srv *serverLink) (tokenAnswer, error) {
		return s.client.exchange(ctx, srv.credential, req.Assertion, req.UserID, scopes)
	})
	if hasCode(err, codeInvalidScope) {
		s.recheckMeta()
	}
	audit := store.AuditEntry{Event: eventUserLinked, ActorUserID: req.UserID, TargetUserID: req.UserID, IPAddress: req.IPAddress, UserAgent: req.UserAgent, Success: true}
	if err != nil {
		var ae *APIError
		if errors.As(err, &ae) {
			s.recordRefusal(ctx, audit, ae.Code)
		}
		return "", err
	}
	tokens, err := s.sealTokens(srv.install, req.UserID, a)
	if err == nil {
		audit.Metadata = map[string]any{"grant_id": a.GrantID, "scopes": tokens.Scopes}
		browserKey, err = s.store.SaveLink(ctx, store.AccountLinkUser{
			UserID: req.UserID, ClientID: srv.clientID, GrantID: a.GrantID, ContactEmail: a.Account.Contact.Email, ContactSubject: req.Contact, BrowserKey: req.BrowserKey, AccountLinkTokens: tokens,
		}, store.AccountLinkExpect{SessionID: req.SessionID, Email: req.Email, PortalSubject: req.PortalSubject}, audit)
	}
	if err != nil {
		s.revokeGrant(ctx, srv, req.UserID, a.RefreshToken)
		s.recordRefusal(ctx, audit, notSavedReason(err))
		return "", fmt.Errorf("%w: %w", errNotSaved, err)
	}
	s.keepDeclined(ctx, a.GrantID, scopes, tokens.Scopes)
	return browserKey, nil
}

// errNotSaved means the portal made a new grant, which ended the one before it, and PatchMon could not keep it.
var errNotSaved = errors.New("account link: the new link was not saved")

func notSavedReason(err error) string {
	switch {
	case errors.Is(err, store.ErrAccountLinkSession):
		return "session_ended"
	case errors.Is(err, store.ErrAccountLinkUserChanged):
		return "account_changed"
	}
	return "not_saved"
}

func (s *Service) recordRefusal(ctx context.Context, e store.AuditEntry, reason string) {
	e.Event, e.Success, e.Metadata = EventUserRefused, false, map[string]any{"reason": reason}
	s.record(ctx, e)
}

func (s *Service) record(ctx context.Context, e store.AuditEntry) {
	if s.audit == nil {
		return
	}
	if err := s.audit.Record(context.WithoutCancel(ctx), e); err != nil {
		s.logWarn(ctx, "account link audit not written", err)
	}
}

// NeedsLink is for the link after a sign-in and, like Link, waits longer for the portal than a page does.
func (s *Service) NeedsLink(ctx context.Context, userID string, uses Uses) (bool, error) {
	reason, err := s.Unavailable(ctx)
	if err != nil || reason != "" {
		return false, err
	}
	if _, known := s.portalMetaWithin(ctx, LinkLimit); !known {
		return false, ErrUnavailable
	}
	srv, err := s.store.Server(ctx)
	if err != nil {
		return false, err
	}
	l, err := s.store.Link(ctx, userID)
	if err != nil {
		return false, err
	}
	scopes := s.enabledScopes(ctx, uses)
	if l == nil || !s.live(srv, l) || byCode(l) {
		return len(missingScopes(scopes, nil)) > 0, nil
	}
	return len(s.worthAsking(ctx, l, scopes, false)) > 0, nil
}
