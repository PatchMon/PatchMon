package license

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
	"golang.org/x/sync/singleflight"
)

const (
	revisionCheckEvery = 60 * time.Second
	staleHoldLimit     = 10 * time.Minute
)

// Entitlements is the merged view of the registry and the verified licence for one context.
type Entitlements struct {
	Licence          Verified
	Modules          map[string]ModuleState
	From             map[string][]string
	MaxHosts         *int
	RegistryMaxHosts *int
	LicenceMaxHosts  *int
	Limits           map[string]int
	OverLimit        string
	Cloud            bool
}

// licenceHostCap is the licence host limit that may refuse hosts; a self-hosted licence never caps core hosts.
func (e Entitlements) licenceHostCap() *int {
	if !e.Cloud {
		return nil
	}
	return e.LicenceMaxHosts
}

// Module returns the state of a module key.
func (e Entitlements) Module(key string) ModuleState {
	if s, ok := e.Modules[key]; ok {
		return s
	}
	return ModuleAbsent
}

type cacheEntry struct {
	v         Verified
	revision  int64
	checkedAt time.Time
	okAt      time.Time
	identity  string
}

// Service owns licence verification, entitlements and flows for every context in the process.
type Service struct {
	store    *store.LicenseStore
	keyring  licfmt.Keyring
	registry *hostctx.Registry
	shared   Shared
	now      func() time.Time
	cfg      Config
	client   *client
	enc      *util.Encryption
	audit    Auditor

	refusals   *store.AgentRefusalStore
	disconnect func(scope string, hosts []store.SeatHost)
	removed    func(ctx context.Context, host string)

	mu         sync.Mutex
	cache      map[string]*cacheEntry
	refused    map[string]time.Time
	poolWarned sync.Map
	sf         singleflight.Group
	log        *slog.Logger

	reachFlight  singleflight.Group
	reachTimeout time.Duration
	reached      *reachResult
}

// NewService builds the licence service; registry is nil in single-context mode.
func NewService(st *store.LicenseStore, kr licfmt.Keyring, registry *hostctx.Registry, cfg Config, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	s := &Service{store: st, keyring: kr, registry: registry, now: time.Now, cfg: cfg, cache: map[string]*cacheEntry{}, refused: map[string]time.Time{}, log: log, reachTimeout: reachTimeout}
	s.client = newClient(cfg)
	return s
}

// EvictHost drops the cached licence of a context.
func (s *Service) EvictHost(host string) {
	s.mu.Lock()
	delete(s.cache, host)
	s.mu.Unlock()
}

func (s *Service) contextIdentity(ctx context.Context, host string) string {
	if id := hostctx.Identity(ctx); id != "" {
		return id
	}
	return s.registry.GetByHost(host).Identity()
}

func (s *Service) verified(ctx context.Context, host string) Verified {
	v, err := s.verifiedErr(ctx, host)
	if err != nil {
		s.log.Warn("licence state unavailable; treating the context as unlicensed", "error", err)
	}
	return v
}

func (s *Service) verifiedErr(ctx context.Context, host string) (Verified, error) {
	ctx, host = s.holder(ctx, host)
	now := s.now().UTC()
	identity := s.contextIdentity(ctx, host)
	s.mu.Lock()
	var e *cacheEntry
	if c := s.cache[host]; c != nil && c.identity == identity {
		snap := *c
		e = &snap
	}
	s.mu.Unlock()
	if e != nil && now.Before(e.v.Recompute) {
		if now.Sub(e.checkedAt) < revisionCheckEvery {
			return e.v, nil
		}
		rev, err := s.store.Revision(ctx)
		if err == nil && rev == e.revision {
			e.checkedAt = now
			s.mu.Lock()
			if c := s.cache[host]; c != nil && c.identity == identity && c.revision == e.revision {
				s.cache[host] = e
			}
			s.mu.Unlock()
			return e.v, nil
		}
	}
	res, err, _ := s.sf.Do(host+"\x00"+identity, func() (any, error) {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		return s.compute(cctx, now)
	})
	if err != nil {
		if e != nil && now.Sub(e.okAt) < staleHoldLimit {
			return e.v, nil
		}
		return Verified{State: StateUnlicensed, Recompute: now.Add(time.Minute)}, err
	}
	ne := *res.(*cacheEntry)
	ne.identity = identity
	s.mu.Lock()
	s.cache[host] = &ne
	s.mu.Unlock()
	return ne.v, nil
}

func (s *Service) compute(ctx context.Context, now time.Time) (*cacheEntry, error) {
	st, err := s.store.State(ctx)
	if err != nil {
		return nil, err
	}
	in := verifyInput{token: st.Token, keyring: s.keyring, now: now}
	if st.Token != "" {
		id, err := s.store.InstallIdentity(ctx)
		if err != nil {
			return nil, err
		}
		in.installID = id.InstallID
	}
	if st.HighWaterAt != nil {
		in.highWater = *st.HighWaterAt
	}
	if st.ClockHighWaterAt != nil {
		in.clockHighWater = *st.ClockHighWaterAt
	}
	return &cacheEntry{v: evaluate(in), revision: st.Revision, checkedAt: now, okAt: now}, nil
}

// Entitlements returns the entitlements of the request's context.
func (s *Service) Entitlements(ctx context.Context) Entitlements {
	return s.merged(ctx, s.entry(ctx), s.verified(ctx, hostctx.TenantHostKey(ctx)))
}

func (s *Service) entitlementsStrict(ctx context.Context) (Entitlements, error) {
	v, err := s.verifiedErr(ctx, hostctx.TenantHostKey(ctx))
	if err != nil {
		return Entitlements{}, err
	}
	return s.merged(ctx, s.entry(ctx), v), nil
}

// ForHost returns the entitlements of a context in a worker, whose ctx must already carry that context's database.
func (s *Service) ForHost(ctx context.Context, host string) Entitlements {
	var entry *hostctx.Entry
	if host != "" && s.registry != nil {
		host = s.registry.CanonicalHost(host)
		entry = s.registry.GetByHost(host)
	}
	return s.merged(ctx, entry, s.verified(ctx, host))
}

// CachedRevision returns the revision of a context's licence as last verified in this process, without reading the database.
func (s *Service) CachedRevision(host string) (int64, bool) {
	if host != "" && s.registry != nil {
		host = s.registry.CanonicalHost(host)
	}
	if s.shared != nil {
		host = ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if c := s.cache[host]; c != nil {
		return c.revision, true
	}
	return 0, false
}

// Has returns the state of a module in the request's context.
func (s *Service) Has(ctx context.Context, key string) ModuleState {
	return s.Entitlements(ctx).Module(key)
}

// HasStrict is Has that returns the error of a licence that could not be read, instead of calling the module absent.
func (s *Service) HasStrict(ctx context.Context, key string) (ModuleState, error) {
	e, err := s.entitlementsStrict(ctx)
	return e.Module(key), err
}

func registryCore(entry *hostctx.Entry) []string {
	core := CoreModuleKeys()
	if entry == nil || entry.Modules == nil {
		return core
	}
	mods := strings.TrimSpace(*entry.Modules)
	if mods == "" || mods == "*" {
		return core
	}
	var out []string
	for _, m := range strings.Split(mods, ",") {
		m = strings.TrimSpace(m)
		if isCoreModule(m) && !slices.Contains(out, m) {
			out = append(out, m)
		}
	}
	if !slices.Contains(out, "core") {
		out = append(out, "core")
	}
	return out
}

func merge(entry *hostctx.Entry, v Verified) Entitlements {
	e := Entitlements{Licence: v, Modules: map[string]ModuleState{}, From: map[string][]string{}, OverLimit: v.OverLimitMode(), Cloud: entry != nil}
	coreFrom := "core"
	if entry != nil {
		coreFrom = "plan"
	}
	for _, k := range registryCore(entry) {
		e.Modules[k] = ModuleActive
		e.From[k] = append(e.From[k], coreFrom)
	}
	for _, k := range v.Modules {
		switch {
		case v.Usable():
			e.Modules[k] = ModuleActive
			e.From[k] = append(e.From[k], "licence")
		case v.State == StateReadOnly && !isCoreModule(k):
			if e.Modules[k] != ModuleActive {
				e.Modules[k] = ModuleReadOnly
				e.From[k] = append(e.From[k], "licence")
			}
		}
	}
	if entry != nil {
		e.RegistryMaxHosts = entry.MaxHosts
	}
	if v.Usable() && v.Payload != nil {
		e.LicenceMaxHosts = v.Payload.MaxHosts
		e.Limits = v.Limits
	}
	e.MaxHosts = minCap(e.RegistryMaxHosts, e.licenceHostCap())
	return e
}

func minCap(a, b *int) *int {
	switch {
	case a == nil:
		return b
	case b == nil:
		return a
	case *a <= *b:
		return a
	default:
		return b
	}
}
