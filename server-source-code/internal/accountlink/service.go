// Package accountlink links a PatchMon context and its users to the client portal.
package accountlink

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
	"github.com/redis/go-redis/v9"
	"golang.org/x/sync/singleflight"
)

const (
	ReasonSwitchedOff    = "switched_off"
	ReasonNoLicence      = "no_licence"
	ReasonOfflineLicence = "offline_licence"
	ReasonPortalOff      = "portal_off"
	ReasonWeakKey        = "weak_key"
	ReasonNeedsHTTPS     = "needs_https"
	ReasonSelfHostedOff  = "self_hosted_off"
)

const (
	ScopePlan    = "plan"
	ScopeBilling = "billing"
	ScopeTickets = "tickets"
)

// Uses is what one user may do here. A link is only ever asked for the scopes behind it.
type Uses struct {
	Billing bool
	Support bool
}

func (u Uses) any() bool { return u.Billing || u.Support }

func (u Uses) scopes() []string {
	out := []string{ScopePlan}
	if u.Billing {
		out = append(out, ScopeBilling)
	}
	if u.Support {
		out = append(out, ScopeTickets)
	}
	return out
}

const (
	metaFresh      = 15 * time.Minute
	metaRetry      = 30 * time.Second
	disabledPause  = 15 * time.Minute
	waitLimit      = 5 * time.Second
	metaWaitLimit  = 2 * time.Second
	workLimit      = 28 * time.Second
	reregisterOnce = 24 * time.Hour
	failurePause   = 10 * time.Minute
	refusalPause   = time.Hour
)

var (
	// ErrReconnect means the person link has ended and the user has to connect again.
	ErrReconnect = errors.New("account link: connect again")
	ErrNotLinked = errors.New("account link: not linked")
	// ErrNeedsScope means the link does not cover billing.
	ErrNeedsScope = errors.New("account link: the link does not cover this")
	// ErrBillingRole means the linked contact has neither the Primary nor the Billing role.
	ErrBillingRole = errors.New("account link: the contact has no billing role")
	ErrDisabled    = errors.New("account link: switched off at the portal")
	// ErrCopied means this database is a copy of another server's.
	ErrCopied     = errors.New("account link: this database is a copy")
	ErrServerLink = errors.New("account link: this server is not connected")
)

type Store interface {
	Server(ctx context.Context) (*store.AccountLinkServer, error)
	SaveRegistration(ctx context.Context, expectedRevision int64, reg store.AccountLinkRegistration, audit store.AuditEntry) error
	RecordServerOK(ctx context.Context, clientID, company string, proofDueAt *time.Time) error
	RecordServerError(ctx context.Context, code string) error
	SetServerReconnect(ctx context.Context, clientID, code string, audit store.AuditEntry) error
	CheckCluster(ctx context.Context, current string, audit store.AuditEntry) (bool, error)
	MoveCluster(ctx context.Context, from, current string, audit store.AuditEntry) (bool, error)
	Link(ctx context.Context, userID string) (*store.AccountLinkUser, error)
	SaveLink(ctx context.Context, l store.AccountLinkUser, expect store.AccountLinkExpect, audit store.AuditEntry) (browserKey string, err error)
	SaveRefresh(ctx context.Context, userID, grantID, sentRefreshEnc string, t store.AccountLinkTokens) (bool, error)
	SetScopes(ctx context.Context, userID, grantID string, held, scopes []string) error
	SetLinkReconnect(ctx context.Context, userID, grantID string, audit store.AuditEntry) error
	DeleteLink(ctx context.Context, userID string) error
	QueueRevocation(ctx context.Context, clientID, userID, tokenEnc string) error
	DueRevocations(ctx context.Context, limit int32) ([]store.AccountLinkRevocation, error)
	RetryRevocation(ctx context.Context, id int64, next time.Time) error
	DropRevocation(ctx context.Context, id int64) error
	Purge(ctx context.Context, outboxBefore time.Time) error
	Enrolment(ctx context.Context, userID string) (*store.AccountLinkEnrolment, error)
	SaveEnrolment(ctx context.Context, e store.AccountLinkEnrolment, expect store.AccountLinkExpect, audit store.AuditEntry) error
	SetEnrolmentExpiry(ctx context.Context, userID, enrolmentID string, until time.Time) (bool, error)
	SetEnrolmentWaiting(ctx context.Context, userID, enrolmentID string, until time.Time) (bool, error)
	SetEnrolmentUnresolved(ctx context.Context, userID, enrolmentID string, unresolved bool) (bool, error)
	EarlierWait(ctx context.Context, userID string) (*store.AccountLinkEnrolment, error)
	KeepEnrolment(ctx context.Context, userID, enrolmentID string) error
	WithdrawEnrolments(ctx context.Context, userID string) error
	QueueEnrolmentCancel(ctx context.Context, clientID, userID, enrolmentID string) error
	SaveEnrolledLink(ctx context.Context, l store.AccountLinkUser, expect store.AccountLinkExpect, enrolmentID string, audits ...store.AuditEntry) (browserKey string, err error)
}

// Licence is what the account link needs from the licence service. InstallProof must not hold a database connection while it waits.
type Licence interface {
	ProofBlocked(ctx context.Context) (string, error)
	InstallID(ctx context.Context) (string, error)
	ClusterIdentifier(ctx context.Context) string
	InstallProof(ctx context.Context) (string, error)
}

type Auditor interface {
	Record(ctx context.Context, e store.AuditEntry) error
}

type Config struct {
	Enabled bool
	// Joining allows joining for support with an emailed code. It needs Enabled.
	Joining        bool
	MultiContext   bool
	HandoffReady   bool
	PortalOrigin   string
	ProductVersion string
	WeakKey        string
	PortalLinks    bool
	HTTP           *http.Client
	Contexts       func() int
}

func ConfigFrom(cfg *config.Config, registry *hostctx.Registry) Config {
	return Config{
		Enabled: cfg.AccountLinkEnabled(), Joining: cfg.AccountLinkJoiningEnabled(), MultiContext: registry != nil, Contexts: func() int { return len(registry.ListHosts()) }, HandoffReady: cfg.PortalHandoffConfigured(),
		PortalOrigin: cfg.AccountLinkBaseURL(), ProductVersion: cfg.Version, WeakKey: util.WeakKeyWarning(),
		PortalLinks: cfg.AccountLinkPortalLinksEnabled(),
	}
}

type Service struct {
	cfg     Config
	store   Store
	licence Licence
	audit   Auditor
	enc     *util.Encryption
	redis   *hostctx.RedisResolver
	client  *client
	proofs  *breakers
	flight  singleflight.Group
	slots   transferSlots
	meta    metaCache
	log     *slog.Logger
	now     func() time.Time

	transferIdle, transferLimit time.Duration
}

func NewService(cfg Config, st Store, lic Licence, audit Auditor, enc *util.Encryption, rdb *hostctx.RedisResolver, log *slog.Logger) *Service {
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	s := &Service{
		cfg: cfg, store: st, licence: lic, audit: audit, enc: enc, redis: rdb,
		client: newClient(cfg.PortalOrigin, cfg.ProductVersion, cfg.HTTP, cfg.Contexts), proofs: newBreakers(cfg.Contexts), log: log, now: time.Now,
		transferIdle: transferIdle, transferLimit: TransferLimit,
	}
	s.client.onBug = func(ctx context.Context, route, code string) {
		s.log.Error("the portal could not read a request", "host", hostctx.TenantHostKey(ctx), "route", route, "code", code)
	}
	return s
}

func (s *Service) Enabled() bool { return s != nil && s.cfg.Enabled }

// Served reports whether ctx is a context the account link runs in.
func (s *Service) Served(ctx context.Context) bool {
	return s.Enabled() && s.cfg.MultiContext && hostctx.TenantHostKey(ctx) != ""
}

func (s *Service) Unavailable(ctx context.Context) (string, error) {
	switch {
	case !s.Enabled():
		return ReasonSwitchedOff, nil
	case !s.Served(ctx):
		return ReasonSelfHostedOff, nil
	case s.cfg.WeakKey != "" || s.enc == nil:
		return ReasonWeakKey, nil
	case !s.cfg.HandoffReady:
		return ReasonPortalOff, nil
	}
	srv, err := s.store.Server(ctx)
	if err != nil {
		return "", err
	}
	if !s.connected(srv) {
		blocked, err := s.licence.ProofBlocked(ctx)
		if err != nil || blocked != "" {
			return blocked, err
		}
	}
	if s.disabledHere(ctx) {
		return ReasonPortalOff, nil
	}
	if m, known := s.portalMeta(ctx); known && !m.usable() {
		return ReasonPortalOff, nil
	}
	return "", nil
}

func (m metaAnswer) usable() bool { return m.Enabled && m.Contract == contractVersion }

func (s *Service) rdb(ctx context.Context) *redis.Client { return s.redis.RDB(ctx) }

func (s *Service) disabledHere(ctx context.Context) bool {
	rdb := s.rdb(ctx)
	if rdb == nil {
		return false
	}
	n, err := rdb.Exists(ctx, hostctx.TenantKey(ctx, keyDisabled)).Result()
	return err == nil && n > 0
}

// observe remembers a switched-off answer for this context only: the portal can enable the link company by company.
func (s *Service) observe(ctx context.Context, err error) error {
	if !hasCode(err, codeLinkDisabled) {
		return err
	}
	if rdb := s.rdb(ctx); rdb != nil {
		rdb.Set(ctx, hostctx.TenantKey(ctx, keyDisabled), "1", disabledPause)
	}
	return ErrDisabled
}

func (s *Service) enabledScopes(ctx context.Context, uses Uses) []string {
	m, known := s.portalMeta(ctx)
	if !known || !m.usable() {
		return nil
	}
	return slices.DeleteFunc(uses.scopes(), func(v string) bool { return !slices.Contains(m.Scopes, v) })
}

func (s *Service) logWarn(ctx context.Context, msg string, err error) {
	s.log.Warn(msg, "host", hostctx.TenantHostKey(ctx), "error", err)
}

type Status struct {
	Available     bool         `json:"available"`
	Reason        *string      `json:"reason"`
	Deployment    string       `json:"deployment"`
	Server        ServerStatus `json:"server"`
	Me            PersonStatus `json:"me"`
	CanDisconnect bool         `json:"can_disconnect"`
	PortalURL     string       `json:"portal_url"`
	// PortalHome says that the portal can open its start page with a linked person signed in.
	PortalHome bool `json:"portal_home,omitempty"`
}

type ServerStatus struct {
	Status  string  `json:"status"`
	Company *string `json:"company"`
}

type PersonStatus struct {
	Status     string   `json:"status"`
	As         *string  `json:"as"`
	Scopes     []string `json:"scopes"`
	Missing    []string `json:"missing"`
	CanConnect bool     `json:"can_connect"`
	// Browser is empty on the main address without a link. Unless it is BrowserKnown, As, Scopes and Missing say nothing about the person.
	Browser      string     `json:"browser,omitempty"`
	BrowserUntil *time.Time `json:"browser_until,omitempty"`
	// Available lists what the portal offers to anybody at the moment. It says nothing about the person.
	Available []string `json:"available,omitzero"`
	MainURL   string   `json:"main_url,omitempty"`
	// CanEnrol and Enrolment are only there where people may join with an emailed code.
	CanEnrol  *bool            `json:"can_enrol,omitempty"`
	Enrolment *EnrolmentStatus `json:"enrolment,omitempty"`
}

type Viewer struct {
	UserID string
	Uses
	Licence    bool
	NeedsHTTPS bool
	// Browser is the browser proof cookie.
	Browser string
	// MainURL is the context's main address when the request came in on another one, else empty.
	MainURL string
}

// Status reads the state of the link for one user. It never waits for the portal longer than the cached /meta lookup does.
func (s *Service) Status(ctx context.Context, v Viewer) (Status, error) {
	out := Status{
		Deployment: "self_hosted", PortalURL: s.cfg.PortalOrigin,
		Server: ServerStatus{Status: store.AccountLinkNone}, Me: PersonStatus{Status: store.AccountLinkNone, Scopes: []string{}, Missing: []string{}},
	}
	if s.cfg.MultiContext {
		out.Deployment = "cloud"
	}
	reason, err := s.Unavailable(ctx)
	if err != nil {
		return out, err
	}
	if reason == "" && v.NeedsHTTPS {
		reason = ReasonNeedsHTTPS
	}
	if reason != "" {
		out.Reason = &reason
	}
	out.Available = reason == ""
	if !s.Served(ctx) {
		return out, nil
	}
	if _, err := s.checkCopied(ctx); err != nil {
		return out, err
	}
	srv, err := s.store.Server(ctx)
	if err != nil {
		return out, err
	}
	out.Server.Status = srv.Status
	if srv.Status == store.AccountLinkActive && !s.connected(srv) {
		out.Server.Status = store.AccountLinkReconnect
	}
	if srv.Company != "" && (v.Billing || v.Licence) {
		out.Server.Company = &srv.Company
	}
	link, err := s.store.Link(ctx, v.UserID)
	if err != nil {
		return out, err
	}
	if link != nil && !v.any() {
		if err := s.store.DeleteLink(ctx, v.UserID); err != nil {
			return out, err
		}
		link = nil
	}
	if link != nil {
		out.Me.Status = store.AccountLinkReconnect
		if s.live(srv, link) {
			out.Me.Status = store.AccountLinkLinked
		}
		if err := s.showPerson(ctx, &out.Me, link, v); err != nil {
			return out, err
		}
	}
	out.Me.Available = []string{}
	if out.Available && srv.Status != store.AccountLinkCopied {
		out.Me.Available = missingScopes(s.enabledScopes(ctx, Uses{Billing: true, Support: true}), nil)
	}
	if v.MainURL != "" {
		out.Me.Browser, out.Me.MainURL = BrowserOtherAddress, v.MainURL
	}
	hidden := link != nil && out.Me.Browser != BrowserKnown
	if out.Available && v.any() && (out.Server.Status == store.AccountLinkNone || out.Server.Status == store.AccountLinkReconnect) {
		_, _ = s.register(ctx, false, 0)
	}
	if out.Available && v.any() && !hidden {
		out.Me.Missing = missingScopes(s.enabledScopes(ctx, v.Uses), out.Me.Scopes)
	}
	offer := len(out.Me.Missing) > 0 || (out.Available && v.any() && out.Me.Browser == BrowserUnknown)
	out.Me.CanConnect = offer && srv.Status != store.AccountLinkCopied
	out.PortalHome = out.Available && s.offersPortalHome(ctx)
	return out, s.showEnrolment(ctx, &out, v, link)
}

func (s *Service) showPerson(ctx context.Context, me *PersonStatus, l *store.AccountLinkUser, v Viewer) error {
	me.Browser = BrowserUnknown
	if v.MainURL != "" {
		return nil
	}
	until, err := s.browserUntil(ctx, l, v.Browser)
	if errors.Is(err, ErrBrowserUnknown) {
		return nil
	}
	if err != nil {
		return err
	}
	me.Browser, me.BrowserUntil, me.As = BrowserKnown, &until, &l.ContactEmail
	if me.Status == store.AccountLinkLinked {
		me.Scopes = s.shownScopes(ctx, l.Scopes)
	}
	return nil
}

func (s *Service) live(srv *store.AccountLinkServer, l *store.AccountLinkUser) bool {
	return l.Status == store.AccountLinkLinked && s.connected(srv) && l.ClientID == srv.ClientID && s.now().Before(l.RefreshExpiresAt)
}

// missingScopes leaves out the plan scope: a link with nothing else would show the user nothing new.
func missingScopes(enabled, held []string) []string {
	out := []string{}
	for _, v := range enabled {
		if v != ScopePlan && !slices.Contains(held, v) {
			out = append(out, v)
		}
	}
	return out
}
