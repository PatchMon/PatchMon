package context

import (
	stdctx "context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/migrate"
)

type poolEntry struct {
	db        *database.DB
	entry     *Entry
	expiresAt time.Time
	inUse     atomic.Int64
}

func (p *poolEntry) serves(e *Entry) bool {
	return p != nil && p.entry.Identity() == e.Identity() &&
		equalLimit(p.entry.MaxConnections, e.MaxConnections) && equalLimit(p.entry.MinConnections, e.MinConnections)
}

func equalLimit(a, b *int) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func (p *poolEntry) lease() func() {
	p.inUse.Add(1)
	var once sync.Once
	return func() { once.Do(func() { p.inUse.Add(-1) }) }
}

type failedEntry struct {
	err      error
	until    time.Time
	identity string
	upgrades int    // failed upgrades in a row
	logged   string // the upgrade failure that is in the log
}

// A replaced pool closes once nothing holds it, but no sooner than retireGrace, for work a request
// left running, and no later than retireLimit, because an agent's connection can hold one for days.
const (
	retireGrace = time.Minute
	retireLimit = time.Hour
)

const failureBackoff = 15 * time.Second

// A failed upgrade is tried again after upgradeBackoff, then twice as long each time, up to upgradeBackoffMax.
const (
	upgradeBackoff    = 30 * time.Second
	upgradeBackoffMax = 15 * time.Minute
)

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
	recheck  func(stdctx.Context, *Entry) error // run on an expired pool before it is used again
	replaced func(old *Entry)
	last     map[string]*Entry // what each hostname last served; survives Evict
	log      *slog.Logger
	upgrades *upgradeQueue

	grace, limit time.Duration
	closePool    func(*database.DB)
}

// NewPoolCache creates a new pool cache.
func NewPoolCache(registry *Registry, cfg *config.Config, ttlMin int, log *slog.Logger) *PoolCache {
	ttl := time.Duration(ttlMin) * time.Minute
	if ttl <= 0 {
		ttl = 10 * time.Minute
	}
	c := &PoolCache{
		registry: registry,
		cfg:      cfg,
		ttl:      ttl,
		entries:  make(map[string]*poolEntry),
		failures: make(map[string]failedEntry),
		last:     make(map[string]*Entry),
		log:      log,

		grace: retireGrace, limit: retireLimit,
		closePool: (*database.DB).Close,
	}
	c.recheck = c.migrate
	c.upgrades = newUpgradeQueue(migrationLimit(cfg), c.upgrade)
	c.upgrades.slow = func(u *upgrade) {
		c.logger().Warn("a context database upgrade takes long, perhaps because another session holds a lock; other contexts go on", "upgrade", u.String(), "after", slowUpgrade.String())
	}
	c.upgrades.panicked = func(u *upgrade, p any) error {
		return c.recordUpgradeFailure(poolKey(u.entry), u.entry.Identity(), fmt.Errorf("panic: %v", p))
	}
	return c
}

// hostLock returns a per-host lock so that only requests for the same host
// block each other during migration/pool creation, not all hosts.
func (c *PoolCache) hostLock(key string) chan struct{} {
	v, _ := c.hostMu.LoadOrStore(key, make(chan struct{}, 1))
	return v.(chan struct{})
}

func (c *PoolCache) recentFailure(key, identity string) error {
	c.mu.RLock()
	f, ok := c.failures[key]
	c.mu.RUnlock()
	if ok && f.identity == identity && time.Now().Before(f.until) {
		return f.err
	}
	return nil
}

func (c *PoolCache) recordFailure(key, identity string, err error) error {
	c.mu.Lock()
	f := c.failures[key]
	if f.identity != identity {
		f = failedEntry{identity: identity}
	}
	f.err, f.until = err, time.Now().Add(failureBackoff)
	c.failures[key] = f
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
	return c.ForEntry(ctx, c.Entry(host))
}

// Entry returns the active context that answers on host, or nil.
func (c *PoolCache) Entry(host string) *Entry {
	if c == nil {
		return nil
	}
	return c.registry.GetByHost(host)
}

// OnReplaced sets the function told when a hostname's context or database changed. Other requests may
// already be using the new pool by then.
func (c *PoolCache) OnReplaced(f func(old *Entry)) {
	c.mu.Lock()
	c.replaced = f
	c.mu.Unlock()
}

type poolLeases struct {
	mu       sync.Mutex
	releases []func()
	done     bool
}

type poolLeasesKey struct{}

// LeasePools returns a context under which every pool ForEntry hands out stays open until release is called.
func LeasePools(ctx stdctx.Context) (stdctx.Context, func()) {
	l := &poolLeases{}
	return stdctx.WithValue(ctx, poolLeasesKey{}, l), func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.done = true
		for _, r := range l.releases {
			r()
		}
		l.releases = nil
	}
}

func poolKey(entry *Entry) string {
	return strings.ToLower(strings.TrimSpace(entry.Host))
}

func (c *PoolCache) ForEntry(ctx stdctx.Context, entry *Entry) (*database.DB, error) {
	db, release, err := c.acquire(ctx, entry)
	if err != nil || db == nil {
		return nil, err
	}
	if l, ok := ctx.Value(poolLeasesKey{}).(*poolLeases); ok {
		l.mu.Lock()
		defer l.mu.Unlock()
		if !l.done {
			l.releases = append(l.releases, release)
			return db, nil
		}
	}
	release()
	return db, nil
}

func (c *PoolCache) cached(key string, entry *Entry) (*database.DB, func()) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if ent := c.entries[key]; ent.serves(entry) && time.Now().Before(ent.expiresAt) {
		return ent.db, ent.lease()
	}
	return nil, nil
}

// acquire returns entry's pool and a function that says the caller is done with it. It waits for an upgrade without
// holding the host lock, so each caller waits only as long as its own patience allows.
func (c *PoolCache) acquire(ctx stdctx.Context, entry *Entry) (*database.DB, func(), error) {
	for {
		db, release, err := c.acquireUpgraded(ctx, entry)
		var pending pendingUpgrade
		if !errors.As(err, &pending) {
			return db, release, err
		}
		began := time.Now()
		err = pending.wait(ctx)
		if errors.Is(err, errOtherServer) {
			if p, ok := patienceLeft(ctx, time.Since(began)); ok {
				ctx = withPatience(ctx, p)
				continue
			}
		}
		if err != nil {
			return nil, nil, err
		}
	}
}

// acquireUpgraded is acquire for a context that needs no upgrade; for any other it returns a pendingUpgrade.
func (c *PoolCache) acquireUpgraded(ctx stdctx.Context, entry *Entry) (*database.DB, func(), error) {
	if entry == nil || entry.DatabaseURL == "" {
		return nil, nil, nil
	}
	key := poolKey(entry)
	if key == "" {
		return nil, nil, nil
	}

	if db, release := c.cached(key, entry); db != nil {
		return db, release, nil
	}

	identity := entry.Identity()
	if err := c.recentFailure(key, identity); err != nil {
		return nil, nil, err
	}

	if u := c.upgrades.find(ctx, entry); u != nil {
		return nil, nil, pendingUpgrade{u}
	}

	// Slow path: per-host lock for migration/pool creation so that only requests
	// for the same host block each other, not all hosts.
	hostLock := c.hostLock(key)
	select {
	case hostLock <- struct{}{}:
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	}
	defer func() { <-hostLock }()

	if err := c.recentFailure(key, identity); err != nil {
		return nil, nil, err
	}
	if db, release := c.cached(key, entry); db != nil {
		return db, release, nil
	}
	if u := c.upgrades.find(ctx, entry); u != nil {
		return nil, nil, pendingUpgrade{u}
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}

	if c.registry != nil {
		current := c.registry.GetByHost(entry.Host)
		if current == nil {
			return nil, nil, nil
		}
		if current.Identity() != identity {
			return nil, nil, errContextMoved
		}
	}

	c.mu.RLock()
	old := c.entries[key]
	c.mu.RUnlock()
	if old.serves(entry) {
		if c.recheck != nil {
			if err := c.recheck(ctx, entry); err != nil {
				return nil, nil, c.failed(ctx, key, identity, err)
			}
		}
		// Evict does not wait for the host lock, so old may have been retired during the recheck.
		c.mu.Lock()
		if c.entries[key] == old {
			old.expiresAt = time.Now().Add(c.ttl)
			release := old.lease()
			delete(c.failures, key)
			c.mu.Unlock()
			return old.db, release, nil
		}
		c.mu.Unlock()
	}

	open := c.open
	if open == nil {
		open = c.openPool
	}
	db, err := open(ctx, entry)
	if err != nil {
		return nil, nil, c.failed(ctx, key, identity, err)
	}
	if db == nil {
		return nil, nil, nil
	}
	next := &poolEntry{db: db, entry: entry, expiresAt: time.Now().Add(c.ttl)}
	release := next.lease()

	c.mu.Lock()
	prev, lastEntry := c.entries[key], c.last[key]
	c.entries[key] = next
	c.last[key] = entry
	delete(c.failures, key)
	replaced := c.replaced
	c.mu.Unlock()
	if prev != nil {
		c.retire(prev)
	}
	if replaced != nil && lastEntry != nil && lastEntry.Identity() != identity {
		replaced(lastEntry)
	}
	return db, release, nil
}

func (c *PoolCache) retire(p *poolEntry) {
	deadline := time.Now().Add(c.limit)
	var check func()
	check = func() {
		if p.inUse.Load() > 0 && time.Now().Before(deadline) {
			time.AfterFunc(c.grace, check)
			return
		}
		c.closePool(p.db)
	}
	time.AfterFunc(c.grace, check)
}

// errContextMoved means the hostname passed to another context, or its database changed, after the request resolved it.
var errContextMoved = errors.New("the hostname changed context during the request")

// Current reports whether ctx's context still owns its hostname and database.
func (c *PoolCache) Current(ctx stdctx.Context) bool {
	e := EntryFromContext(ctx)
	return c == nil || e == nil || c.registry.GetByHost(e.Host).Identity() == e.Identity()
}

type migrateError struct{ err error }

func (e migrateError) Error() string { return "migrate: " + e.err.Error() }
func (e migrateError) Unwrap() error { return e.err }

// upgradeError is a failed upgrade.
type upgradeError struct{ err error }

func (e upgradeError) Error() string { return "upgrade: " + e.err.Error() }
func (e upgradeError) Unwrap() error { return e.err }

// failed returns err after storing it, unless it says that an upgrade is under way or that the caller stopped waiting.
func (c *PoolCache) failed(ctx stdctx.Context, key, identity string, err error) error {
	var me migrateError
	var pending pendingUpgrade
	if errors.Is(err, ErrUpgrading) || errors.As(err, &pending) || (ctx.Err() != nil && !errors.As(err, &me)) {
		return err
	}
	return c.recordFailure(key, identity, err)
}

func migrationLimit(cfg *config.Config) int {
	if cfg == nil || cfg.ContextMigrationLimit < 1 {
		return config.DefaultContextMigrations
	}
	return min(cfg.ContextMigrationLimit, config.MaxContextMigrations)
}

func (c *PoolCache) logger() *slog.Logger {
	if c.log == nil {
		return slog.Default()
	}
	return c.log
}

const (
	migrationCheckTimeout = 15 * time.Second
	upgradeLockWait       = 10 * time.Second // then the context queues again and leaves its place to others
)

func (c *PoolCache) migrationDSN(entry *Entry) string {
	connectTimeout := c.cfg.DBConnectTimeout
	if connectTimeout <= 0 {
		connectTimeout = 10
	}
	return withConnectTimeout(entry.DatabaseURL, connectTimeout)
}

// migrate returns nil when entry's database is up to date. If it is not, it queues the upgrade and returns a pendingUpgrade.
func (c *PoolCache) migrate(ctx stdctx.Context, entry *Entry) error {
	checkCtx, cancel := stdctx.WithTimeout(ctx, migrationCheckTimeout)
	current, err := migrate.UpToDate(checkCtx, c.migrationDSN(entry))
	cancel()
	switch {
	case current:
		return nil
	case ctx.Err() != nil:
		return ctx.Err()
	case err != nil:
		return migrateError{err}
	}
	u, err := c.upgrades.add(ctx, entry)
	if err != nil {
		return err
	}
	return pendingUpgrade{u}
}

// upgrade runs entry's migrations; the upgrade queue calls it.
func (c *PoolCache) upgrade(ctx stdctx.Context, u *upgrade) error {
	entry := u.entry
	key, identity := poolKey(entry), entry.Identity()
	if c.registry != nil && c.registry.GetByHost(entry.Host).Identity() != identity {
		return errContextMoved
	}
	started := time.Now()
	from, to, err := migrate.Upgrade(ctx, c.migrationDSN(entry), u.options(upgradeLockWait))
	switch {
	case errors.Is(err, migrate.ErrBusy):
		return errOtherServer
	case ctx.Err() != nil && errors.Is(err, ctx.Err()):
		return ErrUpgrading
	case err != nil:
		return c.recordUpgradeFailure(key, identity, err)
	}
	c.mu.Lock()
	delete(c.failures, key)
	c.mu.Unlock()
	c.logger().Info("context database upgraded", "host", key, "from", from, "to", to, "took_ms", time.Since(started).Milliseconds())
	return nil
}

func (c *PoolCache) recordUpgradeFailure(key, identity string, cause error) error {
	err := upgradeError{cause}
	c.mu.Lock()
	f := c.failures[key]
	if f.identity != identity {
		f = failedEntry{identity: identity}
	}
	known := f.logged == cause.Error() || (f.logged != "" && migrate.IsDirty(cause))
	pause := min(upgradeBackoff<<min(f.upgrades, 10), upgradeBackoffMax)
	f.err, f.until = err, time.Now().Add(pause)
	if !known {
		f.logged = cause.Error()
	}
	f.upgrades++
	c.failures[key] = f
	c.mu.Unlock()
	level := slog.LevelError
	if known {
		level = slog.LevelDebug
	}
	c.logger().Log(stdctx.Background(), level, "context database upgrade failed; it is tried again after a pause that grows to 15 minutes",
		"host", key, "failures", f.upgrades, "retry_in", pause.String(), "error", cause)
	return err
}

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

	if err := c.migrate(ctx, entry); err != nil {
		return nil, err
	}

	db, err := database.NewFromURL(ctx, entry.DatabaseURL, maxConns, minConns, c.cfg)
	if err != nil {
		return nil, err
	}
	database.LogPolicyUpgradeNotes(ctx, db, c.logger().With("host", poolKey(entry)))
	return db, nil
}

// WithOpener replaces how a context's pool is opened; tests use it to avoid a real database.
func (c *PoolCache) WithOpener(open func(stdctx.Context, *Entry) (*database.DB, error)) *PoolCache {
	c.open, c.recheck = open, nil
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

// Evict removes the host's pool from the cache; it closes once the work using it has ended.
func (c *PoolCache) Evict(host string) {
	key := strings.ToLower(strings.TrimSpace(c.registry.CanonicalHost(host)))
	if key == "" {
		return
	}
	c.mu.Lock()
	ent := c.entries[key]
	delete(c.entries, key)
	delete(c.failures, key)
	c.mu.Unlock()
	if ent != nil {
		c.retire(ent)
	}
}
