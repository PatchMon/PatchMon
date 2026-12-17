package context

import (
	stdctx "context"
	"log/slog"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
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
	// Aliases are the context's other hostnames; Host stays its only identity.
	Aliases   []string
	CreatedAt time.Time
	UpdatedAt time.Time
}

type aliasRow struct {
	domain    string
	contextID string
}

// Registry maintains an in-memory cache of host -> Entry, polling the provisioner DB.
type Registry struct {
	pool    *pgxpool.Pool
	mu      sync.RWMutex
	byHost  map[string]*Entry
	pollDur time.Duration
	stop    chan struct{}
	stopped chan struct{}
	log     *slog.Logger

	loadEntries func(stdctx.Context) ([]*Entry, error)
	loadAliases func(stdctx.Context) ([]aliasRow, error)
	aliasErr    string
	refreshMu   sync.Mutex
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
	close(r.stop)
	<-r.stopped
	r.pool.Close()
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
	loadEntries, loadAliases := r.loadEntries, r.loadAliases
	if loadEntries == nil {
		loadEntries = r.queryEntries
	}
	if loadAliases == nil {
		loadAliases = r.queryAliases
	}
	entries, err := loadEntries(ctx)
	if err != nil {
		return err
	}
	actx, cancel := stdctx.WithTimeout(ctx, aliasLoadTimeout)
	aliases, err := loadAliases(actx)
	cancel()
	r.noteAliasLoad(err)
	if err != nil {
		aliases = nil
	}
	newMap := buildHostMap(entries, aliases, r.log)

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

func (r *Registry) queryEntries(ctx stdctx.Context) ([]*Entry, error) {
	rows, err := r.pool.Query(ctx, `
		-- The registry table also carries redis_host/redis_port/redis_db per
		-- context. They are deliberately not selected: every context shares one
		-- Redis client (see RedisCache.GetOrCreate) and isolation there is by key
		-- prefix alone. Scanning them into Entry implied a per-context Redis that
		-- does not exist, which has already misled a reader.
		SELECT id, slug, host, COALESCE(database_url, ''),
		       backend_url, status,
		       max_db_connections, min_db_connections, max_users, max_hosts, modules,
		       created_at, updated_at
		FROM tenants WHERE status = $1`,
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
			&t.CreatedAt, &t.UpdatedAt,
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

func (r *Registry) queryAliases(ctx stdctx.Context) ([]aliasRow, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT d.domain, d.tenant_id
		FROM tenant_domains d
		JOIN tenants t ON t.id = d.tenant_id
		WHERE t.status = $1 AND d.status = $1 AND d.domain_type = $2
		ORDER BY d.domain, d.tenant_id`,
		statusActive, domainTypeCustom,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []aliasRow
	for rows.Next() {
		var a aliasRow
		if err := rows.Scan(&a.domain, &a.contextID); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func buildHostMap(entries []*Entry, aliases []aliasRow, log *slog.Logger) map[string]*Entry {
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
		newMap[hostKey] = e
		if e.ID != "" {
			byID[e.ID] = e
		}
	}

	claims := make(map[string]string, len(aliases))
	contested := make(map[string]bool)
	malformed := make(map[string]bool)
	for _, a := range aliases {
		d := strings.ToLower(strings.TrimSpace(a.domain))
		if d != a.domain || !validAliasName(d) {
			malformed[d] = true
		}
		if prev, ok := claims[d]; ok && prev != a.contextID {
			contested[d] = true
			continue
		}
		claims[d] = a.contextID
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
	if len(labels) < 2 {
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
