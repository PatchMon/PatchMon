package context

import (
	stdctx "context"
	"errors"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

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

// maxHeldRequests bounds how many requests wait for upgrades to end; the ones above it are answered at once.
const maxHeldRequests = 500

var heldRequests atomic.Int64

type upgrade struct {
	entry   *Entry
	rank    int
	started chan struct{}
	done    chan struct{}
	err     error // set before done closes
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
		defer heldRequests.Add(-1)
		if heldRequests.Add(1) > maxHeldRequests {
			return ErrUpgrading
		}
	}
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
	running := time.NewTimer(p.running)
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

// upgradePlaces counts the upgrades running in this process, whichever cache they belong to.
type upgradePlaces struct {
	mu      sync.Mutex
	running int
	waiting map[*upgradeQueue]bool
}

var processUpgrades = &upgradePlaces{waiting: map[*upgradeQueue]bool{}}

// take reports whether q may start one more upgrade; if not, q is woken when a place is free.
func (p *upgradePlaces) take(q *upgradeQueue) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.running >= q.limit {
		p.waiting[q] = true
		return false
	}
	p.running++
	return true
}

func (p *upgradePlaces) leave() {
	p.mu.Lock()
	p.running--
	wake := slices.Collect(maps.Keys(p.waiting))
	clear(p.waiting)
	p.mu.Unlock()
	for _, q := range wake {
		q.mu.Lock()
		q.next()
		q.mu.Unlock()
	}
}

// upgradeQueue runs the context migrations of one cache in the background, at most limit at a time in the process. A
// waiting context costs one entry in a slice: no goroutine and no connection.
type upgradeQueue struct {
	run func(stdctx.Context, *Entry) error

	mu      sync.Mutex
	limit   int
	waiting []*upgrade
	byKey   map[string]*upgrade
	ended   sync.WaitGroup
	ctx     stdctx.Context
	stop    stdctx.CancelFunc
}

func newUpgradeQueue(limit int, run func(stdctx.Context, *Entry) error) *upgradeQueue {
	q := &upgradeQueue{limit: limit, run: run, byKey: map[string]*upgrade{}}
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
		close(u.started)
		go func() {
			defer q.ended.Done()
			err := q.run(q.ctx, u.entry)
			q.mu.Lock()
			u.err = err
			delete(q.byKey, poolKey(u.entry))
			close(u.done)
			q.mu.Unlock()
			processUpgrades.leave()
			q.mu.Lock()
			q.next()
			q.mu.Unlock()
		}()
	}
}

// StopUpgrades starts no further context upgrade and lets the running ones finish the migration they are in. A server
// that ends without it can leave a database marked dirty.
func (c *PoolCache) StopUpgrades(ctx stdctx.Context) error {
	if c == nil {
		return nil
	}
	c.upgrades.mu.Lock()
	c.upgrades.stop()
	c.upgrades.mu.Unlock()
	done := make(chan struct{})
	go func() { c.upgrades.ended.Wait(); close(done) }()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// UpgradeResult is what UpgradeAll did for one context. From and To are core schema versions.
type UpgradeResult struct {
	Host     string
	UpToDate bool
	From, To uint
	Took     time.Duration
	Err      error
}

// UpgradeAll brings the database of every registered context up to date, as many at a time as the configuration allows,
// and calls report once for each, never at the same time. When ctx ends, it reports the remaining contexts as not started.
func (c *PoolCache) UpgradeAll(ctx stdctx.Context, report func(UpgradeResult)) {
	hosts := c.ListHosts()
	slices.Sort(hosts)
	next := make(chan string)
	results := make(chan UpgradeResult)
	var wg sync.WaitGroup
	for range c.upgrades.limit {
		wg.Go(func() {
			for host := range next {
				results <- c.upgradeNow(ctx, host)
			}
		})
	}
	go func() {
		for _, host := range hosts {
			next <- host
		}
		close(next)
		wg.Wait()
		close(results)
	}()
	for r := range results {
		report(r)
	}
}

func (c *PoolCache) upgradeNow(ctx stdctx.Context, host string) UpgradeResult {
	r := UpgradeResult{Host: host}
	entry := c.Entry(host)
	switch {
	case ctx.Err() != nil:
		r.Err = errors.New("not started")
		return r
	case entry == nil || entry.DatabaseURL == "":
		r.Err = errors.New("the registry has no database for it")
		return r
	}
	checkCtx, cancel := stdctx.WithTimeout(ctx, migrationCheckTimeout)
	defer cancel()
	if r.UpToDate, r.Err = migrate.UpToDate(checkCtx, c.migrationDSN(entry)); r.UpToDate || r.Err != nil {
		return r
	}
	started := time.Now()
	r.From, r.To, r.Err = migrate.Upgrade(ctx, c.migrationDSN(entry))
	r.Took = time.Since(started)
	switch {
	case r.Err != nil && ctx.Err() != nil:
		r.Err = errors.New("interrupted, run the command again")
	case migrate.IsBusy(r.Err):
		r.Err = errors.New("another server is upgrading it, run the command again")
	}
	return r
}
