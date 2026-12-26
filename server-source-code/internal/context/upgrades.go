package context

import (
	stdctx "context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/migrate"
)

// ErrUpgrading means that the context's database waits for its migrations or is running them.
var ErrUpgrading = errors.New("the database of this context is being upgraded")

// patience is how long a caller of acquire waits for an upgrade: once it runs, and while it is still in the queue.
// Background jobs carry none and skip the context at once.
type patience struct {
	running, queued time.Duration
	rank            int // the contexts with the highest rank are upgraded first
}

const (
	rankRequest = 1
	rankResult  = 2
)

type patienceKey struct{}

func withPatience(ctx stdctx.Context, p patience) stdctx.Context {
	return stdctx.WithValue(ctx, patienceKey{}, p)
}

// At most this many requests wait for upgrades to end, in the process and for one context; the ones above are answered
// at once. The wait comes before authentication.
const (
	maxHeldRequests  = 2000
	maxHeldByContext = 400
)

var heldRequests atomic.Int64

// errOtherServer ends an upgrade because another server is working on the same database.
var errOtherServer = fmt.Errorf("%w by another server", ErrUpgrading)

// patienceLeft is ctx's patience after waited of it is used up, and whether that is enough to queue again.
func patienceLeft(ctx stdctx.Context, waited time.Duration) (patience, bool) {
	p, _ := ctx.Value(patienceKey{}).(patience)
	p.running, p.queued = max(p.running-waited, 0), max(p.queued-waited, 0)
	return p, p.queued > 0
}

type upgrade struct {
	entry   *Entry
	rank    int
	held    atomic.Int64
	slow    atomic.Bool
	doing   atomic.Pointer[string]
	started chan struct{}
	done    chan struct{}
	err     error // set before done closes
}

func (u *upgrade) String() string {
	if what := u.doing.Load(); what != nil {
		return poolKey(u.entry) + " (" + *what + ")"
	}
	return poolKey(u.entry)
}

func (u *upgrade) options(lockWait time.Duration) migrate.UpgradeOptions {
	return migrate.UpgradeOptions{LockWait: lockWait, Doing: func(what string) { u.doing.Store(&what) }}
}

// pendingUpgrade tells acquire which upgrade to wait for; it never leaves this package.
type pendingUpgrade struct{ *upgrade }

func (pendingUpgrade) Error() string { return ErrUpgrading.Error() }
func (pendingUpgrade) Unwrap() error { return ErrUpgrading }

// wait returns the upgrade's result, or ErrUpgrading once ctx's patience ends.
func (u *upgrade) wait(ctx stdctx.Context) error {
	p, _ := ctx.Value(patienceKey{}).(patience)
	select {
	case <-u.done:
		return u.err
	default:
	}
	if p.rank == rankResult {
		defer u.held.Add(-1)
		if u.held.Add(1) > maxHeldByContext {
			return ErrUpgrading
		}
		defer heldRequests.Add(-1)
		if heldRequests.Add(1) > maxHeldRequests {
			return ErrUpgrading
		}
	}
	began := time.Now()
	queued := time.NewTimer(p.queued)
	defer queued.Stop()
	select {
	case <-u.done:
		return u.err
	case <-u.started:
	case <-queued.C:
		select {
		case <-u.started:
		default:
			return ErrUpgrading
		}
	case <-ctx.Done():
		return ctx.Err()
	}
	running := time.NewTimer(p.running - time.Since(began))
	defer running.Stop()
	select {
	case <-u.done:
		return u.err
	case <-running.C:
		return ErrUpgrading
	case <-ctx.Done():
		return ctx.Err()
	}
}

// slowUpgrade is how long an upgrade keeps its place. One that takes longer usually waits for a lock that another session
// holds; it goes on, and the next context starts.
var slowUpgrade = 2 * time.Minute

// upgradePlaces counts the upgrades running in this process, whichever cache they belong to.
type upgradePlaces struct {
	mu      sync.Mutex
	running int
	slow    int // gave their place back, and still run
	waiting map[*upgradeQueue]bool
}

var processUpgrades = &upgradePlaces{waiting: map[*upgradeQueue]bool{}}

// take reports whether q may start one more upgrade; if not, q is woken when a place is free.
func (p *upgradePlaces) take(q *upgradeQueue) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.running >= q.limit || p.running+p.slow >= config.MaxContextMigrations {
		p.waiting[q] = true
		return false
	}
	p.running++
	return true
}

// watch gives a taken place back after slowUpgrade and then calls slow. The function it returns ends the upgrade.
func (p *upgradePlaces) watch(slow func()) (leave func()) {
	ended, lent := false, false
	timer := time.AfterFunc(slowUpgrade, func() {
		p.mu.Lock()
		if ended {
			p.mu.Unlock()
			return
		}
		lent = true
		p.running--
		p.slow++
		p.mu.Unlock()
		slow()
		p.wake()
	})
	return func() {
		timer.Stop()
		p.mu.Lock()
		ended = true
		if lent {
			p.slow--
		} else {
			p.running--
		}
		p.mu.Unlock()
		p.wake()
	}
}

func (p *upgradePlaces) wake() {
	p.mu.Lock()
	queues := slices.Collect(maps.Keys(p.waiting))
	clear(p.waiting)
	p.mu.Unlock()
	for _, q := range queues {
		q.mu.Lock()
		q.next()
		q.mu.Unlock()
	}
}

// upgradeQueue runs the context migrations of one cache in the background, at most limit at a time in the process. A
// waiting context costs one entry in a slice: no goroutine and no connection.
type upgradeQueue struct {
	run      func(stdctx.Context, *upgrade) error
	slow     func(*upgrade)            // an upgrade gave its place back
	panicked func(*upgrade, any) error // returns the error for a panic in run

	mu      sync.Mutex
	limit   int
	waiting []*upgrade
	active  map[*upgrade]bool
	byKey   map[string]*upgrade
	ended   sync.WaitGroup
	ctx     stdctx.Context
	stop    stdctx.CancelFunc
}

func newUpgradeQueue(limit int, run func(stdctx.Context, *upgrade) error) *upgradeQueue {
	q := &upgradeQueue{limit: limit, run: run, byKey: map[string]*upgrade{}, active: map[*upgrade]bool{},
		slow: func(*upgrade) {}, panicked: func(_ *upgrade, p any) error { return fmt.Errorf("panic: %v", p) }}
	q.ctx, q.stop = stdctx.WithCancel(stdctx.Background())
	return q
}

// find returns the upgrade entry waits for, or nil.
func (q *upgradeQueue) find(ctx stdctx.Context, entry *Entry) *upgrade {
	q.mu.Lock()
	defer q.mu.Unlock()
	u := q.byKey[poolKey(entry)]
	if u == nil || u.entry.Identity() != entry.Identity() {
		return nil
	}
	q.hurry(ctx, u)
	return u
}

// add queues entry's upgrade, or returns the one that is already there.
func (q *upgradeQueue) add(ctx stdctx.Context, entry *Entry) (*upgrade, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.ctx.Err() != nil {
		return nil, ErrUpgrading
	}
	key := poolKey(entry)
	u := q.byKey[key]
	if u != nil && u.entry.Identity() != entry.Identity() {
		return nil, ErrUpgrading
	}
	if u == nil {
		u = &upgrade{entry: entry, started: make(chan struct{}), done: make(chan struct{})}
		q.byKey[key] = u
		q.waiting = append(q.waiting, u)
	}
	q.hurry(ctx, u)
	q.next()
	return u, nil
}

// hurry moves u up when a caller with a higher rank waits for it. q.mu is held.
func (q *upgradeQueue) hurry(ctx stdctx.Context, u *upgrade) {
	p, _ := ctx.Value(patienceKey{}).(patience)
	if p.rank <= u.rank {
		return
	}
	u.rank = p.rank
	at := slices.Index(q.waiting, u)
	if at < 0 {
		return
	}
	q.waiting = slices.Delete(q.waiting, at, at+1)
	to := slices.IndexFunc(q.waiting, func(w *upgrade) bool { return w.rank < u.rank })
	if to < 0 {
		to = len(q.waiting)
	}
	q.waiting = slices.Insert(q.waiting, to, u)
}

// next starts waiting upgrades while there is room. q.mu is held.
func (q *upgradeQueue) next() {
	for len(q.waiting) > 0 && q.ctx.Err() == nil && processUpgrades.take(q) {
		u := q.waiting[0]
		q.waiting = slices.Delete(q.waiting, 0, 1)
		q.ended.Add(1)
		q.active[u] = true
		close(u.started)
		leave := processUpgrades.watch(func() { u.slow.Store(true); q.slow(u) })
		go func() {
			defer q.ended.Done()
			err := q.runSafely(u)
			q.mu.Lock()
			u.err = err
			delete(q.byKey, poolKey(u.entry))
			delete(q.active, u)
			close(u.done)
			q.mu.Unlock()
			leave()
			q.mu.Lock()
			q.next()
			q.mu.Unlock()
		}()
	}
}

func (q *upgradeQueue) runSafely(u *upgrade) (err error) {
	defer func() {
		if p := recover(); p != nil {
			slog.Error("a context database upgrade panicked", "host", poolKey(u.entry), "panic", p, "stack", string(debug.Stack()))
			err = q.panicked(u, p)
		}
	}()
	return q.run(q.ctx, u)
}

// halt starts nothing more and returns the contexts that were still waiting. Running upgrades finish the migration they
// are in.
func (q *upgradeQueue) halt() []*Entry {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.stop()
	var left []*Entry
	for _, u := range q.waiting {
		left = append(left, u.entry)
	}
	q.waiting = nil
	return left
}

// stillRunning names the running upgrades, and says whether all of them are slow, so that nothing else goes on.
func (q *upgradeQueue) stillRunning() (names []string, stuck bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	stuck = len(q.active) > 0
	for u := range q.active {
		names = append(names, u.String())
		stuck = stuck && u.slow.Load()
	}
	slices.Sort(names)
	return names, stuck
}

// StopUpgrades starts no further context upgrade and lets the running ones finish the migration they are in. A server
// that ends without it can leave a database marked dirty.
func (c *PoolCache) StopUpgrades(ctx stdctx.Context) error {
	if c == nil {
		return nil
	}
	c.upgrades.halt()
	done := make(chan struct{})
	go func() { c.upgrades.ended.Wait(); close(done) }()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		names, _ := c.upgrades.stillRunning()
		return fmt.Errorf("still running, and marked as dirty if the server ends now: %s", strings.Join(names, ", "))
	}
}

// UpgradeResult is what UpgradeAll did for one context. From and To are core schema versions.
type UpgradeResult struct {
	Host string
	// Slow is set on an extra report: the upgrade still runs, and has given its place to the next context.
	Slow string
	// Waiting is set on an extra report without a Host: the contexts that hold up the end.
	Waiting  []string
	UpToDate bool
	// NotDone means that the upgrade was stopped before or in the middle, and nothing is wrong with the context.
	NotDone  bool
	From, To uint
	Took     time.Duration
	Err      error
}

// waitingNotice is how often UpgradeAll reports the contexts that hold up the end.
var waitingNotice = time.Minute

// UpgradeAll brings the databases of entries up to date, as many at a time as the configuration allows, and calls report
// once for each, never at the same time. When ctx ends, the running upgrades finish the migration they are in, and the
// remaining contexts are reported as not started.
func (c *PoolCache) UpgradeAll(ctx stdctx.Context, entries []*Entry, report func(UpgradeResult)) {
	results := make(chan UpgradeResult, 2*len(entries))
	q := newUpgradeQueue(c.upgrades.limit, func(ctx stdctx.Context, u *upgrade) error {
		r := c.upgradeNow(ctx, u)
		results <- r
		return r.Err
	})
	q.slow = func(u *upgrade) { results <- UpgradeResult{Host: u.entry.Host, Slow: u.String(), Took: slowUpgrade} }
	q.panicked = func(u *upgrade, p any) error {
		r := UpgradeResult{Host: u.entry.Host, Err: fmt.Errorf("panic: %v", p)}
		results <- r
		return r.Err
	}
	left := 0
	for _, e := range slices.SortedFunc(slices.Values(entries), func(a, b *Entry) int { return strings.Compare(a.Host, b.Host) }) {
		if q.find(ctx, e) == nil {
			if _, err := q.add(ctx, e); err != nil {
				report(UpgradeResult{Host: e.Host, Err: err})
				continue
			}
			left++
		}
	}
	ticker := time.NewTicker(waitingNotice)
	defer ticker.Stop()
	for stopped := ctx.Done(); left > 0; {
		select {
		case <-ticker.C:
			if names, stuck := q.stillRunning(); stuck {
				report(UpgradeResult{Waiting: names})
			}
		case r := <-results:
			if r.Slow == "" {
				left--
			}
			report(r)
		case <-stopped:
			stopped = nil
			for _, e := range q.halt() {
				left--
				report(UpgradeResult{Host: e.Host, NotDone: true, Err: errors.New("not started")})
			}
			if names, _ := q.stillRunning(); len(names) > 0 {
				report(UpgradeResult{Waiting: names})
			}
		}
	}
}

func (c *PoolCache) upgradeNow(ctx stdctx.Context, u *upgrade) (r UpgradeResult) {
	r.Host = u.entry.Host
	if u.entry.DatabaseURL == "" {
		r.Err = errors.New("the registry has no database for it")
		return r
	}
	started := time.Now()
	defer func() {
		r.Took = time.Since(started)
		if ctx.Err() != nil && errors.Is(r.Err, ctx.Err()) {
			r.NotDone, r.Err = true, errors.New("interrupted between two migrations")
		}
	}()
	checkCtx, cancel := stdctx.WithTimeout(ctx, migrationCheckTimeout)
	defer cancel()
	if r.UpToDate, r.Err = migrate.UpToDate(checkCtx, c.migrationDSN(u.entry)); r.UpToDate || r.Err != nil {
		return r
	}
	r.From, r.To, r.Err = migrate.Upgrade(ctx, c.migrationDSN(u.entry), u.options(0))
	return r
}
