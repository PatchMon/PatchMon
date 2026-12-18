package context

import (
	stdctx "context"
	"errors"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/migrate"
)

type poolEntry struct {
	db        *database.DB
	expiresAt time.Time
}

type failedEntry struct {
	err   error
	until time.Time
}

const failureBackoff = 15 * time.Second

// PoolCache maintains a cache of host -> *database.DB with lazy initialization.
// On first access: runs migrations, creates pool, caches.
type PoolCache struct {
	registry *Registry
	cfg      *config.Config
	ttl      time.Duration
	mu       sync.RWMutex
	entries  map[string]*poolEntry
	failures map[string]failedEntry
	hostMu   sync.Map // per-host chan struct{} (capacity 1) for migration/pool creation
	open     func(stdctx.Context, *Entry) (*database.DB, error)
	log      *slog.Logger
}

// NewPoolCache creates a new pool cache.
func NewPoolCache(registry *Registry, cfg *config.Config, ttlMin int, log *slog.Logger) *PoolCache {
	ttl := time.Duration(ttlMin) * time.Minute
	if ttl <= 0 {
		ttl = 10 * time.Minute
	}
	return &PoolCache{
		registry: registry,
		cfg:      cfg,
		ttl:      ttl,
		entries:  make(map[string]*poolEntry),
		failures: make(map[string]failedEntry),
		log:      log,
	}
}

// hostLock returns a per-host lock so that only requests for the same host
// block each other during migration/pool creation, not all hosts.
func (c *PoolCache) hostLock(key string) chan struct{} {
	v, _ := c.hostMu.LoadOrStore(key, make(chan struct{}, 1))
	return v.(chan struct{})
}

func (c *PoolCache) recentFailure(key string) error {
	c.mu.RLock()
	f, ok := c.failures[key]
	c.mu.RUnlock()
	if ok && time.Now().Before(f.until) {
		return f.err
	}
	return nil
}

func (c *PoolCache) recordFailure(key string, err error) error {
	c.mu.Lock()
	c.failures[key] = failedEntry{err: err, until: time.Now().Add(failureBackoff)}
	c.mu.Unlock()
	return err
}

func withConnectTimeout(dsn string, seconds int) string {
	if seconds <= 0 {
		return dsn
	}
	u, err := url.Parse(dsn)
	if err != nil || u.Scheme == "" {
		return dsn
	}
	q := u.Query()
	if q.Get("connect_timeout") != "" {
		return dsn
	}
	q.Set("connect_timeout", strconv.Itoa(seconds))
	u.RawQuery = q.Encode()
	return u.String()
}

// GetOrCreate returns the database for the given host, creating it on first access.
// Runs migrations before creating the pool. Returns nil if the host is not found or suspended.
func (c *PoolCache) GetOrCreate(ctx stdctx.Context, host string) (*database.DB, error) {
	if strings.TrimSpace(host) == "" {
		return nil, nil
	}
	return c.ForEntry(ctx, c.registry.GetByHost(host))
}

func poolKey(entry *Entry) string {
	return strings.ToLower(strings.TrimSpace(entry.Host))
}

func (c *PoolCache) ForEntry(ctx stdctx.Context, entry *Entry) (*database.DB, error) {
	if entry == nil || entry.DatabaseURL == "" {
		return nil, nil
	}
	key := poolKey(entry)
	if key == "" {
		return nil, nil
	}

	// Fast path: check cache under read lock.
	c.mu.RLock()
	ent, ok := c.entries[key]
	c.mu.RUnlock()

	if ok && ent != nil && (c.ttl <= 0 || time.Now().Before(ent.expiresAt)) {
		return ent.db, nil
	}

	if err := c.recentFailure(key); err != nil {
		return nil, err
	}

	// Slow path: per-host lock for migration/pool creation so that only requests
	// for the same host block each other, not all hosts.
	hostLock := c.hostLock(key)
	select {
	case hostLock <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-hostLock }()

	if err := c.recentFailure(key); err != nil {
		return nil, err
	}

	// Double-check after acquiring per-host lock.
	c.mu.RLock()
	ent, ok = c.entries[key]
	c.mu.RUnlock()
	if ok && ent != nil && (c.ttl <= 0 || time.Now().Before(ent.expiresAt)) {
		return ent.db, nil
	}

	// Evict stale entry if present (under write lock, but only briefly).
	if ok && ent != nil {
		c.mu.Lock()
		if old, exists := c.entries[key]; exists && old != nil {
			old.db.Close()
			delete(c.entries, key)
		}
		c.mu.Unlock()
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}
	open := c.open
	if open == nil {
		open = c.openPool
	}
	db, err := open(ctx, entry)
	if err != nil {
		var me migrateError
		if ctx.Err() != nil && !errors.As(err, &me) {
			return nil, err
		}
		return nil, c.recordFailure(key, err)
	}
	if db == nil {
		return nil, nil
	}

	expiresAt := time.Time{}
	if c.ttl > 0 {
		expiresAt = time.Now().Add(c.ttl)
	}
	c.mu.Lock()
	c.entries[key] = &poolEntry{db: db, expiresAt: expiresAt}
	delete(c.failures, key)
	c.mu.Unlock()
	return db, nil
}

type migrateError struct{ err error }

func (e migrateError) Error() string { return "migrate: " + e.err.Error() }
func (e migrateError) Unwrap() error { return e.err }

func (c *PoolCache) openPool(ctx stdctx.Context, entry *Entry) (*database.DB, error) {
	maxConns := c.cfg.HostPoolMaxConns
	if maxConns <= 0 {
		maxConns = 5
	}
	if entry.MaxConnections != nil && *entry.MaxConnections > 0 {
		maxConns = *entry.MaxConnections
	}
	minConns := c.cfg.HostPoolMinConns
	if minConns < 0 {
		minConns = 1
	}
	if entry.MinConnections != nil && *entry.MinConnections >= 0 {
		minConns = *entry.MinConnections
	}

	log := c.log
	if log == nil {
		log = slog.Default()
	}
	connectTimeout := c.cfg.DBConnectTimeout
	if connectTimeout <= 0 {
		connectTimeout = 10
	}
	// Migrations run outside the global lock - only the per-host lock is held.
	if err := migrate.Run(withConnectTimeout(entry.DatabaseURL, connectTimeout), log); err != nil {
		return nil, migrateError{err}
	}

	db, err := database.NewFromURL(ctx, entry.DatabaseURL, maxConns, minConns, c.cfg)
	if err != nil {
		return nil, err
	}
	database.LogPolicyUpgradeNotes(ctx, db, log.With("host", poolKey(entry)))
	return db, nil
}

// WithOpener replaces how a context's pool is opened; tests use it to avoid a real database.
func (c *PoolCache) WithOpener(open func(stdctx.Context, *Entry) (*database.DB, error)) *PoolCache {
	c.open = open
	return c
}

// ListHosts returns all hosts from the registry. Returns nil if single-host.
func (c *PoolCache) ListHosts() []string {
	if c == nil || c.registry == nil {
		return nil
	}
	return c.registry.ListHosts()
}

func (c *PoolCache) CanonicalHost(host string) string {
	if c == nil {
		return host
	}
	return c.registry.CanonicalHost(host)
}

// Evict removes the host's pool from the cache and closes it.
func (c *PoolCache) Evict(host string) {
	key := strings.ToLower(strings.TrimSpace(c.registry.CanonicalHost(host)))
	if key == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if ent, ok := c.entries[key]; ok {
		if ent != nil && ent.db != nil {
			ent.db.Close()
		}
		delete(c.entries, key)
	}
	delete(c.failures, key)
}
