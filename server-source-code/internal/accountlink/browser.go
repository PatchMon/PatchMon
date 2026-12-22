package accountlink

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

// What the browser that asks may see of a person link.
const (
	BrowserKnown        = "known"
	BrowserUnknown      = "unknown"
	BrowserOtherAddress = "other_address"
)

const (
	// BrowserProofFor is how long a browser stays known after its proof. Use does not extend it.
	BrowserProofFor = 180 * 24 * time.Hour

	browserClockSkew  = 5 * time.Minute
	browserCookieName = "__Host-pm_browser_"
	// proofSeparator is in no encrypted value. It joins the proof of a link made by code to one for a link that is still to be saved.
	proofSeparator = "."
	maxProofs      = 2
)

// ErrBrowserUnknown means the person has not gone through the portal in this browser, or too long ago, or a later event cancelled it.
var ErrBrowserUnknown = errors.New("account link: this browser is not known")

type browserProof struct {
	User     string `json:"user"`
	Contact  string `json:"contact"`
	Key      string `json:"key"`
	IssuedAt int64  `json:"issued_at"`
}

// Person is a signed-in user in a browser that CheckBrowser accepted. BrowserKey ties every later step to the link that was checked:
// the user may be linked as somebody else by then.
type Person struct {
	UserID     string
	BrowserKey string
}

func (p Person) owns(l *store.AccountLinkUser) bool {
	return p.BrowserKey != "" && subtle.ConstantTimeCompare([]byte(p.BrowserKey), []byte(l.BrowserKey)) == 1
}

func personOf(l store.AccountLinkUser) Person {
	return Person{UserID: l.UserID, BrowserKey: l.BrowserKey}
}

// work names shared work. Those names are logged, so the key goes in as a hash.
func (p Person) work() string {
	sum := sha256.Sum256([]byte(p.BrowserKey))
	return p.UserID + "|" + hex.EncodeToString(sum[:16])
}

// BrowserCookieName is the user's own cookie name, so that two users of one browser do not replace each other's proof.
func BrowserCookieName(ctx context.Context, userID string) string {
	sum := sha256.Sum256([]byte(hostctx.TenantHostKey(ctx) + "|" + userID))
	return browserCookieName + hex.EncodeToString(sum[:16])
}

func browserRow(ctx context.Context) string { return "browser:" + hostctx.TenantHostKey(ctx) }

func (s *Service) proveBrowser(ctx context.Context, userID, contact, key string) (string, error) {
	install, err := s.licence.InstallID(ctx)
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(browserProof{User: userID, Contact: contact, Key: key, IssuedAt: s.now().Unix()})
	if err != nil {
		return "", err
	}
	return seal(s.enc, install, browserRow(ctx), kindBrowser, string(b))
}

// browserUntil returns when the proof in cookie ends, or ErrBrowserUnknown when it does not prove l's person.
func (s *Service) browserUntil(ctx context.Context, l *store.AccountLinkUser, cookie string) (time.Time, error) {
	_, until, err := s.browserProof(ctx, l, cookie)
	return until, err
}

// browserProof returns the proof in cookie that proves l's person. Each proof is checked on its own against the link as it is now.
func (s *Service) browserProof(ctx context.Context, l *store.AccountLinkUser, cookie string) (proof string, until time.Time, err error) {
	parts := strings.Split(cookie, proofSeparator)
	if len(parts) > maxProofs {
		return "", time.Time{}, ErrBrowserUnknown
	}
	for _, proof = range parts {
		if until, err = s.proofUntil(ctx, l, proof); !errors.Is(err, ErrBrowserUnknown) {
			return proof, until, err
		}
	}
	return "", time.Time{}, ErrBrowserUnknown
}

func (s *Service) proofUntil(ctx context.Context, l *store.AccountLinkUser, cookie string) (time.Time, error) {
	if cookie == "" || l.BrowserKey == "" || l.ContactSubject == "" {
		return time.Time{}, ErrBrowserUnknown
	}
	install, err := s.licence.InstallID(ctx)
	if err != nil {
		return time.Time{}, err
	}
	plain, err := unseal(s.enc, install, browserRow(ctx), kindBrowser, cookie)
	if err != nil {
		return time.Time{}, ErrBrowserUnknown
	}
	var p browserProof
	if json.Unmarshal([]byte(plain), &p) != nil || p.User != l.UserID || p.Contact != l.ContactSubject ||
		subtle.ConstantTimeCompare([]byte(p.Key), []byte(l.BrowserKey)) != 1 {
		return time.Time{}, ErrBrowserUnknown
	}
	issued, now := time.Unix(p.IssuedAt, 0), s.now()
	until := issued.Add(BrowserProofFor)
	if issued.After(now.Add(browserClockSkew)) || !now.Before(until) {
		return time.Time{}, ErrBrowserUnknown
	}
	return until.UTC(), nil
}

// CheckBrowser returns the person only when cookie proves the one behind the user's link. It never calls the portal.
func (s *Service) CheckBrowser(ctx context.Context, userID, cookie string) (Person, error) {
	if !s.ready(ctx) {
		return Person{}, ErrNotLinked
	}
	l, err := s.store.Link(ctx, userID)
	if err != nil {
		return Person{}, err
	}
	if l == nil {
		return Person{}, ErrNotLinked
	}
	if _, err := s.browserUntil(ctx, l, cookie); err != nil {
		return Person{}, err
	}
	return personOf(*l), nil
}

// StillKnown is the last check before an answer about the person is written.
func (s *Service) StillKnown(ctx context.Context, who Person) error {
	l, err := s.store.Link(ctx, who.UserID)
	switch {
	case err != nil:
		return err
	case l == nil || !who.owns(l):
		return ErrBrowserUnknown
	}
	return nil
}

// liveLink returns the user's link when it is live and belongs to req.Contact, else nil.
func (s *Service) liveLink(ctx context.Context, req LinkRequest) (*store.AccountLinkUser, error) {
	srv, err := s.store.Server(ctx)
	if err != nil {
		return nil, err
	}
	l, err := s.store.Link(ctx, req.UserID)
	if err != nil || l == nil || l.ContactSubject == "" || l.ContactSubject != req.Contact || !s.live(srv, l) {
		return nil, err
	}
	return l, nil
}

func (s *Service) recordBrowser(ctx context.Context, req LinkRequest, grantID string) {
	s.record(ctx, store.AuditEntry{Event: eventBrowserProved, ActorUserID: req.UserID, TargetUserID: req.UserID,
		IPAddress: req.IPAddress, UserAgent: req.UserAgent, Success: true, Metadata: map[string]any{"grant_id": grantID}})
}

// Connect handles an assertion that was verified for req.Contact and returns the cookie that proves this browser. The portal is not
// asked when a live link of the same contact has everything it can get.
func (s *Service) Connect(ctx context.Context, req LinkRequest, cookie string) (string, error) {
	l, err := s.liveLink(ctx, req)
	if err != nil {
		return "", err
	}
	scopes := s.enabledScopes(ctx, req.Uses)
	known := false
	if l != nil {
		_, uerr := s.browserUntil(ctx, l, cookie)
		known = uerr == nil
		if len(s.worthAsking(ctx, l, scopes, known)) == 0 {
			return s.markBrowser(ctx, req, l)
		}
	}
	key, err := s.link(ctx, req, known)
	if err == nil {
		return s.proveBrowser(ctx, req.UserID, req.Contact, key)
	}
	if l == nil || personRefused(err) {
		return "", err
	}
	// Nobody pressed Connect for the portal link scope, so failing to get it is no reason to refuse a browser.
	if len(missingScopes(scopes, l.Scopes)) > 0 && (known || !portalAway(err)) {
		return "", err
	}
	// The assertion alone proves the person, so what the portal could not give costs them only the new scopes.
	l, lerr := s.liveLink(ctx, req)
	if lerr != nil || l == nil {
		return "", errors.Join(err, lerr)
	}
	return s.markBrowser(ctx, req, l)
}

func (s *Service) markBrowser(ctx context.Context, req LinkRequest, l *store.AccountLinkUser) (string, error) {
	proof, err := s.proveBrowser(ctx, req.UserID, req.Contact, l.BrowserKey)
	if err == nil {
		s.recordBrowser(ctx, req, l.GrantID)
	}
	return proof, err
}

// personRefused is true when the failure may mean that this person, or this session, has lost access.
func personRefused(err error) bool {
	return hasCode(err, codeAccessDenied) || hasCode(err, codeInvalidGrant) || errors.Is(err, store.ErrAccountLinkSession) || errors.Is(err, store.ErrAccountLinkUserChanged)
}

func portalAway(err error) bool {
	return errors.Is(err, ErrUnavailable) || hasCode(err, codeTemporarilyUnavail) || hasCode(err, codeRateLimited) || hasCode(err, codeInvalidAnswer)
}

// ProveAtSignIn returns the cookie for a browser in which contact has just signed in as the user. Without a link it chooses newKey,
// which must go into the LinkRequest: if that link is not saved with it, the cookie proves nothing. A link made by code is about to be
// replaced, so while current proves it that proof stays in the cookie: whichever link is there in the end, this browser is known.
func (s *Service) ProveAtSignIn(ctx context.Context, userID, contact, current string) (cookie, newKey string, err error) {
	if contact == "" || !s.ready(ctx) {
		return "", "", ErrNotLinked
	}
	l, err := s.store.Link(ctx, userID)
	if err != nil {
		return "", "", err
	}
	if l != nil && l.ContactSubject == contact {
		cookie, err = s.proveBrowser(ctx, userID, contact, l.BrowserKey)
		return cookie, "", err
	}
	newKey = rand.Text()
	if cookie, err = s.proveBrowser(ctx, userID, contact, newKey); err != nil {
		return "", "", err
	}
	if l != nil && byCode(l) {
		kept, _, err := s.browserProof(ctx, l, current)
		if err != nil && !errors.Is(err, ErrBrowserUnknown) {
			return "", "", err
		}
		if err == nil {
			cookie = kept + proofSeparator + cookie
		}
	}
	return cookie, newKey, nil
}
