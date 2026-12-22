package accountlink

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const (
	eventEnrolmentStarted   = "support_enrolment_started"
	eventEnrolmentConfirmed = "support_enrolment_confirmed"
	eventEnrolmentWaiting   = "support_enrolment_awaiting_owner"
	eventEnrolmentFailed    = "support_enrolment_failed"

	codeCodeInvalid = "code_invalid"

	reasonWrongCode   = "wrong_code"
	reasonTooManyTry  = "too_many_tries"
	reasonExpired     = "expired"
	reasonUsed        = "used"
	reasonJoinsClosed = "joins_closed"
	reasonDeclined    = "declined"
	reasonFullContact = "full_contact"

	// madeUpEmailHost ends the addresses that Discord sign-up makes up.
	madeUpEmailHost = "@discord.local"

	codeMax = time.Hour
	waitMax = 30 * 24 * time.Hour

	// enrolLimit keeps one step below the 30 seconds that the person lock and the request last.
	enrolLimit = 25 * time.Second

	// cleanupLimit is for what must still be written when a step has used up its time.
	cleanupLimit = 3 * time.Second

	enrolledPrefix = "enrolled:"
)

// enrolledScopes is all that an emailed code can ever give, whatever the portal answers.
var enrolledScopes = []string{ScopePlan, ScopeTickets}

var (
	enrolmentID = regexp.MustCompile(`^enr_[0-9A-Za-z]{26}$`)
	joinCode    = regexp.MustCompile(`^[0-9]{6}$`)
)

var (
	// ErrEmailUnusable means no code can be sent to the email of this account.
	ErrEmailUnusable = errors.New("account link: no code can be sent to this email")
	// ErrAlreadyLinked means this browser already shows the person's tickets.
	ErrAlreadyLinked = errors.New("account link: already linked in this browser")
)

func ValidJoinCode(v string) bool { return joinCode.MatchString(v) }

// UsableJoinEmail reports whether the portal could send a code to email.
func UsableJoinEmail(email string) bool {
	return !strings.HasSuffix(strings.ToLower(strings.TrimSpace(email)), madeUpEmailHost)
}

// CodeKept is a refusal that leaves the code as it is until CodeEnds.
type CodeKept struct {
	*APIError
	CodeEnds time.Time
}

func (e *CodeKept) Unwrap() error { return e.APIError }

func codeInvalid(reason string) error {
	return &APIError{Status: http.StatusGone, Code: codeCodeInvalid, Reason: reason}
}

// enrolledSubject stands in for the portal's subject, which an answer to a code does not carry. The same address is the same contact, so
// that person's other browsers stay known when they join again. It never equals the subject of a portal sign-in.
func enrolledSubject(email string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(email)))
	return enrolledPrefix + hex.EncodeToString(sum[:])
}

func byCode(l *store.AccountLinkUser) bool {
	return strings.HasPrefix(l.ContactSubject, enrolledPrefix)
}

func onlyEnrolledScopes(scopes []string) []string {
	return slices.DeleteFunc(slices.Clone(scopes), func(v string) bool { return !slices.Contains(enrolledScopes, v) })
}

// JoiningServed reports whether people in ctx's context may join with an emailed code.
func (s *Service) JoiningServed(ctx context.Context) bool { return s.Served(ctx) && s.cfg.Joining }

// JoinRequest is the signed-in user who asks for a code or types one. Everything about them comes from their user record.
type JoinRequest struct {
	UserID        string
	SessionID     string
	Email         string
	EmailSetBy    *string
	FirstName     string
	LastName      string
	PortalSubject *string
	// Browser is the browser proof cookie.
	Browser   string
	IPAddress string
	UserAgent string
}

func (r JoinRequest) expect() store.AccountLinkExpect {
	return store.AccountLinkExpect{SessionID: r.SessionID, Email: r.Email, PortalSubject: r.PortalSubject}
}

func (r JoinRequest) audit(event string, success bool, metadata map[string]any) store.AuditEntry {
	return store.AuditEntry{Event: event, ActorUserID: r.UserID, TargetUserID: r.UserID, IPAddress: r.IPAddress, UserAgent: r.UserAgent, Success: success, Metadata: metadata}
}

func (r JoinRequest) emailOrigin() string {
	if r.EmailSetBy == nil {
		return "unknown"
	}
	return *r.EmailSetBy
}

type CodeSent struct {
	Status    string    `json:"status"`
	SentTo    string    `json:"sent_to"`
	ExpiresAt time.Time `json:"expires_at"`
}

// Joined is the answer to a right code. Status is linked, or awaiting_owner with the end of the wait.
type Joined struct {
	Status    string     `json:"status"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	// Browser is the cookie that proves this browser. It is empty when the browser was known already.
	Browser string `json:"-"`
}

type EnrolmentStatus struct {
	Status    string    `json:"status"`
	ExpiresAt time.Time `json:"expires_at"`
}

type startAnswer struct {
	EnrolmentID string `json:"enrolment_id"`
	ExpiresIn   int64  `json:"expires_in"`
	SentTo      string `json:"sent_to"`
}

type confirmAnswer struct {
	tokenAnswer
	Status string `json:"status"`
}

func (c *client) sendCode(ctx context.Context, cred credential, path string, in any) (startAnswer, error) {
	var out startAnswer
	err := c.postJSON(ctx, path, cred, in, &out)
	if err == nil && (!enrolmentID.MatchString(out.EnrolmentID) || out.ExpiresIn <= 0) {
		err = &APIError{Status: http.StatusAccepted, Code: codeInvalidAnswer}
	}
	return out, err
}

func (c *client) startEnrolment(ctx context.Context, cred credential, r JoinRequest) (startAnswer, error) {
	return c.sendCode(ctx, cred, "/enrolments", map[string]string{
		"user_ref": r.UserID, "email": r.Email, "first_name": r.FirstName, "last_name": r.LastName, "email_origin": r.emailOrigin(),
	})
}

func (c *client) resendCode(ctx context.Context, cred credential, id, userID string) (startAnswer, error) {
	return c.sendCode(ctx, cred, "/enrolments/"+id+"/resend", map[string]string{"user_ref": userID})
}

func (c *client) confirmEnrolment(ctx context.Context, cred credential, id, userID, code string) (confirmAnswer, error) {
	var out confirmAnswer
	err := c.postJSON(ctx, "/enrolments/"+id+"/confirm", cred, map[string]string{"user_ref": userID, "code": code}, &out)
	if err != nil {
		return out, err
	}
	waiting := out.Status == store.AccountLinkAwaitingOwner && out.ExpiresIn > 0
	if !waiting && (out.Status != "" || !out.complete()) {
		return out, &APIError{Status: http.StatusOK, Code: codeInvalidAnswer}
	}
	return out, nil
}

func (c *client) cancelEnrolment(ctx context.Context, cred credential, id string) error {
	if !enrolmentID.MatchString(id) {
		return nil
	}
	return c.do(ctx, http.MethodDelete, "/enrolments/"+id, cred, "", nil, nil)
}

// joining runs one step for one person at a time, detached from the request: once the portal has answered, the result must be kept.
func joining[T any](ctx context.Context, s *Service, r JoinRequest, step func(context.Context) (T, error)) (T, error) {
	var zero T
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), enrolLimit)
	defer cancel()
	unlock, err := s.lock(ctx, keyLockUser+r.UserID)
	if err != nil {
		return zero, err
	}
	defer unlock()
	return step(ctx)
}

// showsTickets reports whether the user is linked and this browser may already show their tickets.
func (s *Service) showsTickets(ctx context.Context, r JoinRequest) (bool, error) {
	srv, err := s.store.Server(ctx)
	if err != nil {
		return false, err
	}
	l, err := s.store.Link(ctx, r.UserID)
	if err != nil || l == nil || !s.live(srv, l) || !slices.Contains(l.Scopes, ScopeTickets) {
		return false, err
	}
	_, err = s.browserUntil(ctx, l, r.Browser)
	if errors.Is(err, ErrBrowserUnknown) {
		return false, nil
	}
	return err == nil, err
}

// StartEnrolment has the portal email a code to the user's own address.
func (s *Service) StartEnrolment(ctx context.Context, r JoinRequest) (*CodeSent, error) {
	return joining(ctx, s, r, func(ctx context.Context) (*CodeSent, error) { return s.startEnrolment(ctx, r) })
}

func (s *Service) startEnrolment(ctx context.Context, r JoinRequest) (*CodeSent, error) {
	if !UsableJoinEmail(r.Email) {
		return nil, ErrEmailUnusable
	}
	if linked, err := s.showsTickets(ctx, r); err != nil || linked {
		return nil, errors.Join(err, onlyIf(linked, ErrAlreadyLinked))
	}
	a, srv, err := asServer(ctx, s, func(ctx context.Context, srv *serverLink) (startAnswer, error) {
		a, err := s.client.startEnrolment(ctx, srv.credential, r)
		if named, ok := withoutRefusedNames(r, err); ok {
			a, err = s.client.startEnrolment(ctx, srv.credential, named)
		}
		return a, err
	})
	if err != nil {
		if refusedField(err, "email") {
			return nil, ErrEmailUnusable
		}
		return nil, s.enrolmentRefused(ctx, r, nil, err)
	}
	until := s.stamp().Add(lifetime(a.ExpiresIn, codeMax))
	e := store.AccountLinkEnrolment{UserID: r.UserID, ClientID: srv.clientID, EnrolmentID: a.EnrolmentID, Status: store.AccountLinkEnrolling, ExpiresAt: until}
	if err := s.store.SaveEnrolment(ctx, e, r.expect(), r.audit(eventEnrolmentStarted, true, map[string]any{"enrolment_id": a.EnrolmentID, "email_origin": r.emailOrigin()})); err != nil {
		s.cleanUp(ctx, "enrolment not queued for withdrawal", func(ctx context.Context) error {
			return s.store.QueueEnrolmentCancel(ctx, srv.clientID, r.UserID, a.EnrolmentID)
		})
		return nil, err
	}
	return &CodeSent{Status: store.AccountLinkEnrolling, SentTo: a.SentTo, ExpiresAt: until}, nil
}

func (s *Service) cleanUp(ctx context.Context, failed string, write func(context.Context) error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupLimit)
	defer cancel()
	if err := write(ctx); err != nil {
		s.logWarn(ctx, failed, err)
	}
}

func onlyIf(ok bool, err error) error {
	if ok {
		return err
	}
	return nil
}

func refusedField(err error, name string) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Code == codeValidationFailed && slices.Contains(ae.Fields, name)
}

// withoutRefusedNames empties the names that the portal refused: nobody should be stopped by their name.
func withoutRefusedNames(r JoinRequest, err error) (JoinRequest, bool) {
	first, last := refusedField(err, "first_name"), refusedField(err, "last_name")
	if (!first && !last) || refusedField(err, "email") {
		return r, false
	}
	if first {
		r.FirstName = ""
	}
	if last {
		r.LastName = ""
	}
	return r, true
}

// ResendCode sends a new code for the open enrolment, or starts one when there is none the portal still knows.
func (s *Service) ResendCode(ctx context.Context, r JoinRequest) (*CodeSent, error) {
	return joining(ctx, s, r, func(ctx context.Context) (*CodeSent, error) {
		e, err := s.store.Enrolment(ctx, r.UserID)
		if err != nil {
			return nil, err
		}
		if e == nil || e.Status != store.AccountLinkEnrolling {
			return s.startEnrolment(ctx, r)
		}
		a, _, err := asServer(ctx, s, func(ctx context.Context, srv *serverLink) (startAnswer, error) {
			return s.client.resendCode(ctx, srv.credential, e.EnrolmentID, r.UserID)
		})
		if hasCode(err, codeNotFound) || hasCode(err, codeCodeInvalid) {
			return s.startEnrolment(ctx, r)
		}
		if err != nil {
			return nil, s.enrolmentRefused(ctx, r, e, err)
		}
		until := s.stamp().Add(lifetime(a.ExpiresIn, codeMax))
		ok, err := s.store.SetEnrolmentExpiry(ctx, r.UserID, e.EnrolmentID, until)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, store.ErrAccountLinkUserChanged
		}
		return &CodeSent{Status: store.AccountLinkEnrolling, SentTo: a.SentTo, ExpiresAt: until}, nil
	})
}

// ConfirmEnrolment gives the portal the code the user typed. A right one links the user for tickets and proves this browser, or leaves
// them waiting for their company's main contact.
func (s *Service) ConfirmEnrolment(ctx context.Context, r JoinRequest, code string) (*Joined, error) {
	if !ValidJoinCode(code) {
		return nil, codeInvalid(reasonWrongCode)
	}
	return joining(ctx, s, r, func(ctx context.Context) (*Joined, error) { return s.confirmEnrolment(ctx, r, code) })
}

func (s *Service) confirmEnrolment(ctx context.Context, r JoinRequest, code string) (*Joined, error) {
	e, err := s.store.Enrolment(ctx, r.UserID)
	if err != nil {
		return nil, err
	}
	linked, err := s.showsTickets(ctx, r)
	if err != nil {
		return nil, err
	}
	if linked {
		s.withdraw(ctx, r.UserID)
		return &Joined{Status: store.AccountLinkLinked}, nil
	}
	if e == nil || e.Status != store.AccountLinkEnrolling {
		return nil, codeInvalid(reasonUsed)
	}
	ok, err := s.store.SetEnrolmentUnresolved(ctx, r.UserID, e.EnrolmentID, true)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, store.ErrAccountLinkUserChanged
	}
	a, srv, err := asServer(ctx, s, func(ctx context.Context, srv *serverLink) (confirmAnswer, error) {
		return s.client.confirmEnrolment(ctx, srv.credential, e.EnrolmentID, r.UserID, code)
	})
	if err != nil {
		s.settleCode(ctx, e, err)
		return nil, s.enrolmentRefused(ctx, r, e, err)
	}
	if a.Status == store.AccountLinkAwaitingOwner {
		until := s.stamp().Add(lifetime(a.ExpiresIn, waitMax))
		ok, err := s.store.SetEnrolmentWaiting(ctx, r.UserID, e.EnrolmentID, until)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, store.ErrAccountLinkUserChanged
		}
		s.record(ctx, r.audit(eventEnrolmentWaiting, true, map[string]any{"enrolment_id": e.EnrolmentID}))
		return &Joined{Status: store.AccountLinkAwaitingOwner, ExpiresAt: &until}, nil
	}
	return s.saveEnrolled(ctx, r, e, srv, a.tokenAnswer)
}

func (s *Service) saveEnrolled(ctx context.Context, r JoinRequest, e *store.AccountLinkEnrolment, srv *serverLink, a tokenAnswer) (*Joined, error) {
	contact := a.Account.Contact.Email
	if contact == "" {
		contact = r.Email
	}
	subject := enrolledSubject(contact)
	key := ""
	tokens, err := s.sealTokens(srv.install, r.UserID, a)
	tokens.Scopes = onlyEnrolledScopes(tokens.Scopes)
	if err == nil && !slices.Contains(tokens.Scopes, ScopeTickets) {
		err = ErrUnavailable
	}
	if err == nil {
		key, err = s.store.SaveEnrolledLink(ctx, store.AccountLinkUser{
			UserID: r.UserID, ClientID: srv.clientID, GrantID: a.GrantID, ContactEmail: contact, ContactSubject: subject, BrowserKey: rand.Text(), AccountLinkTokens: tokens,
		}, r.expect(), e.EnrolmentID,
			r.audit(eventUserLinked, true, map[string]any{"grant_id": a.GrantID, "scopes": tokens.Scopes, "origin": "enrolment"}),
			r.audit(eventEnrolmentConfirmed, true, map[string]any{"enrolment_id": e.EnrolmentID, "grant_id": a.GrantID}))
	}
	if err != nil {
		s.revokeGrant(ctx, srv, r.UserID, a.RefreshToken)
		s.record(ctx, r.audit(eventEnrolmentFailed, false, map[string]any{"enrolment_id": e.EnrolmentID, "reason": notSavedReason(err)}))
		return nil, err
	}
	proof, err := s.proveBrowser(ctx, r.UserID, subject, key)
	if err != nil {
		return nil, err
	}
	return &Joined{Status: store.AccountLinkLinked, Browser: proof}, nil
}

// settleCode takes back the doubt that confirmEnrolment noted before the call, when err shows that the portal did not accept the code.
// Only an answer about the code itself also settles an earlier attempt that got none.
func (s *Service) settleCode(ctx context.Context, e *store.AccountLinkEnrolment, err error) {
	var ae *APIError
	if !errors.As(err, &ae) || ae.Code == codeInvalidAnswer {
		return
	}
	if e.Unresolved && (ae.Code != codeCodeInvalid || !openCode(ae.Reason)) {
		return
	}
	s.cleanUp(ctx, "enrolment not updated", func(ctx context.Context) error {
		_, err := s.store.SetEnrolmentUnresolved(ctx, e.UserID, e.EnrolmentID, false)
		return err
	})
}

// openCode reports whether a refusal of a code leaves the enrolment where it was.
func openCode(reason string) bool {
	return reason == reasonWrongCode || reason == reasonTooManyTry || reason == reasonExpired
}

func (s *Service) withdraw(ctx context.Context, userID string) {
	s.cleanUp(ctx, "enrolment not withdrawn", func(ctx context.Context) error { return s.store.WithdrawEnrolments(ctx, userID) })
}

// enrolmentRefused applies a refusal by the portal to the stored enrolment e, if any, and returns the error to show.
func (s *Service) enrolmentRefused(ctx context.Context, r JoinRequest, e *store.AccountLinkEnrolment, err error) error {
	var ae *APIError
	if !errors.As(err, &ae) {
		return err
	}
	reason, over := ae.Code, false
	switch ae.Code {
	case codeNotFound:
		if e != nil {
			err, reason, over = codeInvalid(reasonUsed), reasonUsed, true
		}
	case codeCodeInvalid:
		if !openCode(ae.Reason) {
			ae.Reason, over = reasonUsed, true
		}
		reason = ae.Reason
	case codeAccessDenied:
		over = ae.Reason != reasonJoinsClosed
		if ae.Reason != "" {
			reason = ae.Reason
		}
	case codeRateLimited, codeTemporarilyUnavail, codeCoverUnknown:
		if e != nil {
			err = &CodeKept{APIError: ae, CodeEnds: e.ExpiresAt.UTC()}
		}
	}
	switch {
	case reason == reasonDeclined, reason == reasonFullContact:
		s.withdraw(ctx, r.UserID)
	case over && e != nil:
		s.cleanUp(ctx, "enrolment not kept", func(ctx context.Context) error { return s.store.KeepEnrolment(ctx, e.UserID, e.EnrolmentID) })
	}
	s.record(ctx, r.audit(eventEnrolmentFailed, false, map[string]any{"reason": reason}))
	return err
}

// showEnrolment adds what the page needs to offer the code step. It says nothing about a person's portal account.
func (s *Service) showEnrolment(ctx context.Context, out *Status, v Viewer, link *store.AccountLinkUser) error {
	if !s.JoiningServed(ctx) || !v.Support || v.MainURL != "" {
		return nil
	}
	shown := link != nil && out.Me.Status == store.AccountLinkLinked && out.Me.Browser == BrowserKnown && slices.Contains(out.Me.Scopes, ScopeTickets)
	can := !shown && slices.Contains(out.Me.Available, ScopeTickets)
	out.Me.CanEnrol = &can
	if shown {
		return nil
	}
	e, err := s.shownEnrolment(ctx, v.UserID)
	if err != nil || e == nil {
		return err
	}
	out.Me.Enrolment = &EnrolmentStatus{Status: e.Status, ExpiresAt: e.ExpiresAt.UTC()}
	if link == nil {
		out.Me.Status = e.Status
	}
	return nil
}

// shownEnrolment returns the code step or the wait the user is in, or nil. A wait that a later code may have ended is never shown.
func (s *Service) shownEnrolment(ctx context.Context, userID string) (*store.AccountLinkEnrolment, error) {
	e, err := s.store.Enrolment(ctx, userID)
	if err != nil {
		return nil, err
	}
	if e != nil {
		over := e.ExpiresAt
		if e.Status == store.AccountLinkEnrolling {
			over = over.Add(store.EnrolmentOpenFor)
		}
		if s.now().Before(over) {
			return e, nil
		}
		if e.Unresolved {
			return nil, nil
		}
	}
	w, err := s.store.EarlierWait(ctx, userID)
	if err != nil || w == nil || !s.now().Before(w.ExpiresAt) {
		return nil, err
	}
	return w, nil
}

// sendCancel withdraws an enrolment with the current credential, also when an earlier one made it: a wait outlives the server link.
func (s *Service) sendCancel(ctx context.Context, l *serverLink, r store.AccountLinkRevocation) error {
	if err := s.client.cancelEnrolment(ctx, l.credential, r.EnrolmentID); err != nil {
		return s.retryLater(ctx, r, err)
	}
	return s.store.DropRevocation(ctx, r.ID)
}
