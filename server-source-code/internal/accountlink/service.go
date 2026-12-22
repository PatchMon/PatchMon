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

// Reasons the account link is unavailable in a context.
const (
	ReasonSwitchedOff    = "switched_off"
	ReasonNoLicence      = "no_licence"
	ReasonOfflineLicence = "offline_licence"
	ReasonPortalOff      = "portal_off"
	ReasonWeakKey        = "weak_key"
	ReasonNeedsHTTPS     = "needs_https"
	ReasonSelfHostedOff  = "self_hosted_off"
)

// Scopes this version of PatchMon uses.
const (
	ScopePlan    = "plan"
	ScopeBilling = "billing"
)

var wantedScopes = []string{ScopePlan, ScopeBilling}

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
	// ErrNotLinked means the user has no person link.
	ErrNotLinked = errors.New("account link: not linked")
	// ErrNeedsScope means the link does not cover billing.
	ErrNeedsScope = errors.New("account link: the link does not cover this")
	// ErrBillingRole means the linked contact has neither the Primary nor the Billing role.
	ErrBillingRole = errors.New("account link: the contact has no billing role")
	// ErrDisabled means the portal has the account link switched off.
	ErrDisabled = errors.New("account link: switched off at the portal")
	// ErrCopied means this database is a copy of another server's.
	ErrCopied = errors.New("account link: this database is a copy")
	// ErrServerLink means this server has no working link to the portal.
	ErrServerLink = errors.New("account link: this server is not connected")
)

// Store is one context's account link tables.
type Store interface {
	Server(ctx context.Context) (*store.AccountLinkServer, error)
	SaveRegistration(ctx context.Context, expectedRevision int64, reg store.AccountLinkRegistration, audit store.AuditEntry) error
	RecordServerOK(ctx context.Context, clientID, company string, proofDueAt *time.Time) error
	RecordServerError(ctx context.Context, code string) error
	SetServerReconnect(ctx context.Context, clientID, code string, audit store.AuditEntry) error
	CheckCluster(ctx context.Context, current string, audit store.AuditEntry) (bool, error)
	Link(ctx context.Context, userID string) (*store.AccountLinkUser, error)
	SaveLink(ctx context.Context, l store.AccountLinkUser, expect store.AccountLinkExpect, audit store.AuditEntry) error
	SaveRefresh(ctx context.Context, userID, grantID, sentRefreshEnc string, t store.AccountLinkTokens) (bool, error)
	SetLinkReconnect(ctx context.Context, userID, grantID string, audit store.AuditEntry) error
	DeleteLink(ctx context.Context, userID string) error
	QueueRevocation(ctx context.Context, clientID, userID, tokenEnc string) error
	DueRevocations(ctx context.Context, limit int32) ([]store.AccountLinkRevocation, error)
	RetryRevocation(ctx context.Context, id int64, next time.Time) error
	DropRevocation(ctx context.Context, id int64) error
	Purge(ctx context.Context, outboxBefore time.Time) error
}

// Licence is what the account link needs from the licence service. InstallProof must not hold a database connection while it waits.
type Licence interface {
	ProofBlocked(ctx context.Context) (string, error)
	InstallID(ctx context.Context) (string, error)
	ClusterIdentifier(ctx context.Context) string
	InstallProof(ctx context.Context) (string, error)
}

// Auditor records audit events.
type Auditor interface {
	Record(ctx context.Context, e store.AuditEntry) error
}

// Config is the process-wide configuration.
type Config struct {
	Enabled        bool
	MultiContext   bool
	HandoffReady   bool
	PortalOrigin   string
	ProductVersion string
	WeakKey        string
	HTTP           *http.Client
}

// ConfigFrom reads the account link settings of the process.
func ConfigFrom(cfg *config.Config, multiContext bool) Config {
	return Config{
		Enabled: cfg.AccountLinkEnabled(), MultiContext: multiContext, HandoffReady: cfg.PortalHandoffConfigured(),
		PortalOrigin: cfg.AccountLinkBaseURL(), ProductVersion: cfg.Version, WeakKey: util.WeakKeyWarning(),
	}
}

// Service runs the account link for every context of the process.
type Service struct {
	cfg     Config
	store   Store
	licence Licence
	audit   Auditor
	enc     *util.Encryption
	redis   *hostctx.RedisResolver
	client  *client
	proofs  *breaker
	flight  singleflight.Group
	meta    metaCache
	log     *slog.Logger
	now     func() time.Time
}

// NewService builds the service.
func NewService(cfg Config, st Store, lic Licence, audit Auditor, enc *util.Encryption, rdb *hostctx.RedisResolver, log *slog.Logger) *Service {
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return &Service{
		cfg: cfg, store: st, licence: lic, audit: audit, enc: enc, redis: rdb,
		client: newClient(cfg.PortalOrigin, cfg.ProductVersion, cfg.HTTP), proofs: newBreaker(), log: log, now: time.Now,
	}
}

// Enabled reports the process-wide switch.
func (s *Service) Enabled() bool { return s != nil && s.cfg.Enabled }

// Served reports whether ctx is a context the account link runs in.
func (s *Service) Served(ctx context.Context) bool {
	return s.Enabled() && s.cfg.MultiContext && hostctx.TenantHostKey(ctx) != ""
}

// WeakKey is why the encryption key may not protect tokens, or "".
func (s *Service) WeakKey() string { return s.cfg.WeakKey }

// Unavailable says why the account link cannot be used in this context, or "".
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
	if srv.Status != store.AccountLinkActive {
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

// enabledScopes lists the wanted scopes the portal grants at the moment.
func (s *Service) enabledScopes(ctx context.Context) []string {
	m, known := s.portalMeta(ctx)
	if !known || !m.usable() {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(wantedScopes), func(v string) bool { return !slices.Contains(m.Scopes, v) })
}

func (s *Service) logWarn(ctx context.Context, msg string, err error) {
	s.log.Warn(msg, "host", hostctx.TenantHostKey(ctx), "error", err)
}

// Status is the answer of GET /account-link/status.
type Status struct {
	Available     bool         `json:"available"`
	Reason        *string      `json:"reason"`
	Deployment    string       `json:"deployment"`
	Server        ServerStatus `json:"server"`
	Me            PersonStatus `json:"me"`
	CanDisconnect bool         `json:"can_disconnect"`
	PortalURL     string       `json:"portal_url"`
}

// ServerStatus describes the server link.
type ServerStatus struct {
	Status  string  `json:"status"`
	Company *string `json:"company"`
}

// PersonStatus describes the signed-in user's own link.
type PersonStatus struct {
	Status     string   `json:"status"`
	As         *string  `json:"as"`
	Scopes     []string `json:"scopes"`
	CanConnect bool     `json:"can_connect"`
}

// Viewer is the signed-in user asking for the status.
type Viewer struct {
	UserID     string
	Billing    bool
	Support    bool
	Licence    bool
	NeedsHTTPS bool
}

// Status reads the state of the link for one user. It never waits for the portal longer than the cached /meta lookup does.
func (s *Service) Status(ctx context.Context, v Viewer) (Status, error) {
	out := Status{
		Deployment: "self_hosted", PortalURL: s.cfg.PortalOrigin,
		Server: ServerStatus{Status: store.AccountLinkNone}, Me: PersonStatus{Status: store.AccountLinkNone, Scopes: []string{}},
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
	if srv.Company != "" && (v.Billing || v.Licence) {
		out.Server.Company = &srv.Company
	}
	link, err := s.store.Link(ctx, v.UserID)
	if err != nil {
		return out, err
	}
	if link != nil && !v.Billing && !v.Support {
		if err := s.store.DeleteLink(ctx, v.UserID); err != nil {
			return out, err
		}
		link = nil
	}
	if link != nil {
		out.Me.Status = store.AccountLinkReconnect
		out.Me.As = &link.ContactEmail
		if live(srv, link, s.now()) {
			out.Me.Status = store.AccountLinkLinked
			out.Me.Scopes = link.Scopes
		}
	}
	if out.Available && v.Billing && (srv.Status == store.AccountLinkNone || srv.Status == store.AccountLinkReconnect) {
		_, _ = s.register(ctx, false, 0)
	}
	out.Me.CanConnect = out.Available && v.Billing && srv.Status != store.AccountLinkCopied && missesScope(s.enabledScopes(ctx), out.Me.Scopes)
	return out, nil
}

func live(srv *store.AccountLinkServer, l *store.AccountLinkUser, now time.Time) bool {
	return l.Status == store.AccountLinkLinked && srv.Status == store.AccountLinkActive && l.ClientID == srv.ClientID && now.Before(l.RefreshExpiresAt)
}

func missesScope(enabled, held []string) bool {
	return slices.ContainsFunc(enabled, func(v string) bool { return !slices.Contains(held, v) })
}
