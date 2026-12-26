package context

import (
	stdctx "context"
	"crypto/sha256"
	"log/slog"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const statusActive = "active"

const domainTypeCustom = "custom"

const aliasLoadTimeout = 10 * time.Second

// Entry holds host metadata from the provisioner registry.
type Entry struct {
	ID             string
	Slug           string
	Host           string
	DatabaseURL    string
	BackendURL     string
	Status         string
	MaxConnections *int
	MinConnections *int
	MaxUsers       *int
	MaxHosts       *int
	Modules        *string // comma-separated allowed modules, nil = all
	BillingSource  string
	// Aliases are the context's other hostnames; Host stays its only identity.
	Aliases   []string
	CreatedAt time.Time
	UpdatedAt time.Time

	identity string
}

// Identity changes when the hostname passes to another context or the context's database changes.
// Anything cached per hostname must be stored with it and ignored when it differs.
func (e *Entry) Identity() string {
	if e == nil {
		return ""
	}
	if e.identity != "" {
		return e.identity
	}
	return e.computeIdentity()
}

func (e *Entry) computeIdentity() string {
	if e.ID == "" && e.DatabaseURL == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(e.ID + "\x00" + strings.ToLower(strings.TrimSpace(e.Host)) + "\x00" + e.DatabaseURL))
	return string(sum[:])
}

// JobEntry is what a background job's context carries: enough to identify the context, without its limits.
func (e *Entry) JobEntry(host string) *Entry {
	out := &Entry{ID: e.ID, Host: e.Host, DatabaseURL: e.DatabaseURL}
	if SameContextHost(e.Host, host) {
		out.Host = host
	}
	return out
}

type CustomDomain struct {
	Domain    string
	ContextID string
}

// reservedHosts must hold every context's sign-up hostname whatever its status; no custom domain may take one.
type RegistrySource interface {
	Entries(stdctx.Context) ([]*Entry, error)
	CustomDomains(stdctx.Context) (domains []CustomDomain, reservedHosts []string, err error)
}

type pgSource struct{ pool *pgxpool.Pool }

// Registry maintains an in-memory cache of host -> Entry, polling the provisioner DB.
type Registry struct {
	pool    *pgxpool.Pool
	src     RegistrySource
	mu      sync.RWMutex
	byHost  map[string]*Entry
	pollDur time.Duration
	stop    chan struct{}
	stopped chan struct{}
	log     *slog.Logger

	aliasErr  string
	refreshMu sync.Mutex

	workspaces *Workspaces
}

// NewRegistryFromSource returns a registry loaded once from src, with no poller.
func NewRegistryFromSource(ctx stdctx.Context, src RegistrySource, log *slog.Logger) (*Registry, error) {
	r := &Registry{src: src, byHost: make(map[string]*Entry), log: log}
	if err := r.refresh(ctx); err != nil {
		return nil, err
	}
	return r, nil
}

// NewRegistry connects to the registry DB and starts a background poller.
func NewRegistry(ctx stdctx.Context, databaseURL string, pollInterval time.Duration, log *slog.Logger) (*Registry, error) {
	if databaseURL == "" {
		return nil, nil
	}
	cfg, err := pgxpool.ParseConfig(database.NormalizeURL(databaseURL))
	if err != nil {
		return nil, err
	}
	database.WithoutJIT(cfg)
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	r := &Registry{
		pool:    pool,
		src:     pgSource{pool: pool},
		byHost:  make(map[string]*Entry),
		pollDur: pollInterval,
		stop:    make(chan struct{}),
		stopped: make(chan struct{}),
		log:     log,
	}
	if err := r.refresh(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	go r.poll()
	return r, nil
}

// Close stops the poller and closes the pool.
func (r *Registry) Close() {
	if r == nil {
		return
	}
	if r.stop != nil {
		close(r.stop)
		<-r.stopped
	}
	if r.pool != nil {
		r.pool.Close()
	}
}

func (r *Registry) poll() {
	defer close(r.stopped)
	ticker := time.NewTicker(r.pollDur)
	defer ticker.Stop()
	for {
		select {
		case <-r.stop:
			return
		case <-ticker.C:
			ctx, cancel := stdctx.WithTimeout(stdctx.Background(), 30*time.Second)
			if err := r.refresh(ctx); err != nil && r.log != nil {
				r.log.Warn("registry refresh failed", "error", err)
			}
			cancel()
		}
	}
}

func (r *Registry) refresh(ctx stdctx.Context) error {
	r.refreshMu.Lock()
	defer r.refreshMu.Unlock()
	entries, err := r.src.Entries(ctx)
	if err != nil {
		return err
	}
	actx, cancel := stdctx.WithTimeout(ctx, aliasLoadTimeout)
	aliases, reserved, err := r.src.CustomDomains(actx)
	cancel()
	r.noteAliasLoad(err)
	if err != nil {
		aliases = nil
	}
	newMap := buildHostMap(entries, aliases, reserved, r.log)

	r.mu.Lock()
	r.byHost = newMap
	r.mu.Unlock()
	return nil
}

func (r *Registry) noteAliasLoad(err error) {
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	r.mu.Lock()
	prev := r.aliasErr
	r.aliasErr = msg
	r.mu.Unlock()
	if r.log == nil || msg == prev {
		return
	}
	if err != nil {
		r.log.Warn("registry: custom domains not loaded, serving sign-up hostnames only", "error", err)
		return
	}
	r.log.Info("registry: custom domains loaded again")
}

func (s pgSource) Entries(ctx stdctx.Context) ([]*Entry, error) {
	// A registry migrated before billing_source existed has no such column; read it as empty there.
	var hasBillingSource bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_catalog.pg_attribute
		WHERE attrelid = to_regclass('public.tenants') AND attname = 'billing_source' AND NOT attisdropped)`).Scan(&hasBillingSource); err != nil {
		return nil, err
	}
	billingSource := "''"
	if hasBillingSource {
		billingSource = "billing_source"
	}
	rows, err := s.pool.Query(ctx, `
		-- The registry table also carries redis_host/redis_port/redis_db per
		-- context. They are deliberately not selected: every context shares one
		-- Redis client (see RedisCache.GetOrCreate) and isolation there is by key
		-- prefix alone. Scanning them into Entry implied a per-context Redis that
		-- does not exist, which has already misled a reader.
		SELECT id, slug, host, COALESCE(database_url, ''),
		       backend_url, status,
		       max_db_connections, min_db_connections, max_users, max_hosts, modules,
		       created_at, updated_at, `+billingSource+`
		FROM public.tenants WHERE status = $1`,
		statusActive,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var entries []*Entry
	for rows.Next() {
		var t Entry
		var dbURL string
		err := rows.Scan(
			&t.ID, &t.Slug, &t.Host, &dbURL,
			&t.BackendURL, &t.Status,
			&t.MaxConnections, &t.MinConnections, &t.MaxUsers, &t.MaxHosts, &t.Modules,
			&t.CreatedAt, &t.UpdatedAt, &t.BillingSource,
		)
		if err != nil {
			return nil, err
		}
		t.DatabaseURL = dbURL
		entries = append(entries, &t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return entries, nil
}

func (s pgSource) CustomDomains(ctx stdctx.Context) ([]CustomDomain, []string, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT d.domain, d.tenant_id
		FROM tenant_domains d
		JOIN tenants t ON t.id = d.tenant_id
		WHERE t.status = $1 AND d.status = $1 AND d.domain_type = $2
		ORDER BY d.domain, d.tenant_id`,
		statusActive, domainTypeCustom,
	)
	if err != nil {
		return nil, nil, err
	}
	domains, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (CustomDomain, error) {
		var d CustomDomain
		return d, row.Scan(&d.Domain, &d.ContextID)
	})
	if err != nil || len(domains) == 0 {
		return nil, nil, err
	}
	rows, err = s.pool.Query(ctx, `SELECT host FROM tenants`)
	if err != nil {
		return nil, nil, err
	}
	reserved, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, nil, err
	}
	return domains, reserved, nil
}

func buildHostMap(entries []*Entry, aliases []CustomDomain, reservedHosts []string, log *slog.Logger) map[string]*Entry {
	warn := func(msg string, args ...any) {
		if log != nil {
			log.Warn(msg, args...)
		}
	}
	newMap := make(map[string]*Entry, len(entries)+len(aliases))
	byID := make(map[string]*Entry, len(entries))
	for _, e := range entries {
		hostKey := strings.ToLower(strings.TrimSpace(e.Host))
		if hostKey == "" {
			continue
		}
		e.identity = e.computeIdentity()
		newMap[hostKey] = e
		if e.ID != "" {
			byID[e.ID] = e
		}
	}

	reserved := make(map[string]bool, len(reservedHosts))
	for _, h := range reservedHosts {
		reserved[strings.ToLower(strings.TrimSpace(h))] = true
	}

	claims := make(map[string]string, len(aliases))
	contested := make(map[string]bool)
	malformed := make(map[string]bool)
	for _, a := range aliases {
		d := strings.ToLower(strings.TrimSpace(a.Domain))
		if d != a.Domain || !validAliasName(d) {
			malformed[d] = true
		}
		if prev, ok := claims[d]; ok && prev != a.ContextID {
			contested[d] = true
			continue
		}
		claims[d] = a.ContextID
	}

	domains := make([]string, 0, len(claims))
	for d := range claims {
		domains = append(domains, d)
	}
	slices.Sort(domains)
	for _, d := range domains {
		id := claims[d]
		switch {
		case contested[d]:
			warn("registry: custom domain refused, more than one context claims it", "domain", d)
		case malformed[d]:
			warn("registry: custom domain refused, not a plain lower-case hostname", "domain", d, "context_id", id)
		case newMap[d] != nil:
			if newMap[d].ID != id {
				warn("registry: custom domain refused, it is another hostname already in use", "domain", d, "context_id", id)
			}
		case reserved[d]:
			warn("registry: custom domain refused, it is the sign-up hostname of a context that is not active", "domain", d, "context_id", id)
		default:
			e := byID[id]
			if e == nil || newMap[strings.ToLower(strings.TrimSpace(e.Host))] != e {
				warn("registry: custom domain refused, its context is not loaded", "domain", d, "context_id", id)
				continue
			}
			newMap[d] = e
			e.Aliases = append(e.Aliases, d)
		}
	}
	return newMap
}

func validAliasName(d string) bool {
	if d == "" || len(d) > 253 || net.ParseIP(d) != nil {
		return false
	}
	labels := strings.Split(d, ".")
	if last := labels[len(labels)-1]; len(labels) < 2 || last == "" || last[0] < 'a' || last[0] > 'z' {
		return false
	}
	for _, l := range labels {
		if l == "" || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' {
			return false
		}
		for i := 0; i < len(l); i++ {
			c := l[i]
			if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
				return false
			}
		}
	}
	return true
}

// GetByHost returns the entry for the given host (exact match, case-insensitive), or nil if not found.
func (r *Registry) GetByHost(host string) *Entry {
	if r == nil {
		return nil
	}
	key := strings.ToLower(strings.TrimSpace(host))
	if key == "" {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.byHost[key]
}

// ListHosts returns each active context's sign-up hostname once. Used by automation jobs to process all contexts.
func (r *Registry) ListHosts() []string {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	hosts := make([]string, 0, len(r.byHost))
	seen := make(map[*Entry]struct{}, len(r.byHost))
	for _, e := range r.byHost {
		if e == nil || e.Host == "" {
			continue
		}
		if _, dup := seen[e]; dup {
			continue
		}
		seen[e] = struct{}{}
		hosts = append(hosts, e.Host)
	}
	return hosts
}

// Only a custom domain is translated; any other value, a sign-up hostname included, is returned as given.
func (r *Registry) CanonicalHost(host string) string {
	e := r.GetByHost(host)
	if e == nil || e.Host == "" || SameContextHost(e.Host, host) {
		return host
	}
	return e.Host
}

// Reload triggers an immediate refresh of the registry cache.
func (r *Registry) Reload(ctx stdctx.Context) error {
	if r == nil {
		return nil
	}
	return r.refresh(ctx)
}
