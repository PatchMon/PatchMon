package context

import (
	stdctx "context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
)

type movableSource struct {
	mu      sync.Mutex
	entries []Entry
}

func (s *movableSource) set(e ...Entry) {
	s.mu.Lock()
	s.entries = e
	s.mu.Unlock()
}

func (s *movableSource) Entries(stdctx.Context) ([]*Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []*Entry
	for _, e := range s.entries {
		out = append(out, &e)
	}
	return out, nil
}

func (s *movableSource) CustomDomains(stdctx.Context) ([]CustomDomain, []string, error) {
	return nil, nil, nil
}

type poolRig struct {
	src    *movableSource
	reg    *Registry
	pc     *PoolCache
	opened atomic.Int32
	mu     sync.Mutex
	dbs    map[string]*database.DB
	owner  map[*database.DB]string
	closed map[*database.DB]bool
}

func newPoolRig(t *testing.T, e ...Entry) *poolRig {
	t.Helper()
	r := &poolRig{src: &movableSource{}, dbs: map[string]*database.DB{}, closed: map[*database.DB]bool{}, owner: map[*database.DB]string{}}
	r.src.set(e...)
	reg, err := NewRegistryFromSource(stdctx.Background(), r.src, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.reg = reg
	r.pc = NewPoolCache(reg, &config.Config{}, 0, nil).WithOpener(func(_ stdctx.Context, e *Entry) (*database.DB, error) {
		r.opened.Add(1)
		d := &database.DB{}
		r.mu.Lock()
		r.dbs[e.DatabaseURL] = d
		r.owner[d] = e.DatabaseURL
		r.mu.Unlock()
		return d, nil
	})
	r.pc.grace, r.pc.limit = 5*time.Millisecond, time.Hour
	r.pc.closePool = func(d *database.DB) {
		r.mu.Lock()
		r.closed[d] = true
		r.mu.Unlock()
	}
	return r
}

func (r *poolRig) move(t *testing.T, e ...Entry) {
	t.Helper()
	r.src.set(e...)
	if err := r.reg.Reload(stdctx.Background()); err != nil {
		t.Fatal(err)
	}
}

func (r *poolRig) db(url string) *database.DB {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.dbs[url]
}

func (r *poolRig) isClosed(d *database.DB) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.closed[d]
}

func (r *poolRig) waitClosed(t *testing.T, d *database.DB) {
	t.Helper()
	for range 400 {
		if r.isClosed(d) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the replaced pool was never closed")
}

func TestPoolFollowsTheContextNotTheHostname(t *testing.T) {
	const host = "acme.example"
	cases := map[string]Entry{
		"another context":  {ID: "b", Host: host, DatabaseURL: "db-b"},
		"another database": {ID: "a", Host: host, DatabaseURL: "db-b"},
	}
	for name, next := range cases {
		t.Run(name, func(t *testing.T) {
			r := newPoolRig(t, Entry{ID: "a", Host: host, DatabaseURL: "db-a"})
			var replaced []string
			r.pc.OnReplaced(func(old *Entry) { replaced = append(replaced, old.DatabaseURL) })
			ctx := stdctx.Background()
			if d, err := r.pc.GetOrCreate(ctx, host); err != nil || d != r.db("db-a") {
				t.Fatalf("first pool: %v, %v", d, err)
			}
			r.move(t, next)
			for range 3 {
				if d, err := r.pc.GetOrCreate(ctx, host); err != nil || d != r.db("db-b") {
					t.Fatalf("got the pool of the previous context (err %v)", err)
				}
			}
			if n := r.opened.Load(); n != 2 {
				t.Fatalf("opened %d pools, want 2", n)
			}
			if len(replaced) != 1 || replaced[0] != "db-a" {
				t.Fatalf("replaced = %v, want one call for db-a", replaced)
			}
			r.waitClosed(t, r.db("db-a"))
			if r.isClosed(r.db("db-b")) {
				t.Fatal("the current pool was closed")
			}
		})
	}
}

func TestMiddlewareKeepsAReplacedPoolOpenForItsRequest(t *testing.T) {
	const host = "acme.example"
	r := newPoolRig(t, Entry{ID: "a", Host: host, DatabaseURL: "db-a"})
	inside, finish := make(chan *database.DB), make(chan struct{})
	h := Middleware(r.reg, r.pc, nil, nil, nil, "")(http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
		if EntryFromContext(req.Context()).DatabaseURL == "db-a" {
			inside <- DBFromContext(req.Context())
			<-finish
		}
	}))
	call := func() {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("X-Forwarded-Host", host)
		h.ServeHTTP(httptest.NewRecorder(), req)
	}
	done := make(chan struct{})
	go func() { call(); close(done) }()
	old := <-inside

	r.move(t, Entry{ID: "b", Host: host, DatabaseURL: "db-b"})
	call()
	time.Sleep(50 * time.Millisecond)
	if r.isClosed(old) {
		t.Fatal("a pool was closed while a request was using it")
	}
	close(finish)
	<-done
	r.waitClosed(t, old)
}

func TestLeasePoolsHoldsAPoolForAJob(t *testing.T) {
	const host = "acme.example"
	r := newPoolRig(t, Entry{ID: "a", Host: host, DatabaseURL: "db-a"})
	ctx, release := LeasePools(stdctx.Background())
	d, err := r.pc.GetOrCreate(ctx, host)
	if err != nil {
		t.Fatal(err)
	}
	r.pc.Evict(host)
	time.Sleep(50 * time.Millisecond)
	if r.isClosed(d) {
		t.Fatal("a pool was closed while a job was using it")
	}
	release()
	r.waitClosed(t, d)
}

func TestReplacedPoolClosesAtTheLimit(t *testing.T) {
	const host = "acme.example"
	r := newPoolRig(t, Entry{ID: "a", Host: host, DatabaseURL: "db-a"})
	r.pc.limit = 20 * time.Millisecond
	ctx, release := LeasePools(stdctx.Background())
	defer release()
	d, err := r.pc.GetOrCreate(ctx, host)
	if err != nil {
		t.Fatal(err)
	}
	r.pc.Evict(host)
	r.waitClosed(t, d)
}

func TestExpiryKeepsThePool(t *testing.T) {
	const host = "acme.example"
	r := newPoolRig(t, Entry{ID: "a", Host: host, DatabaseURL: "db-a"})
	first, _ := r.pc.GetOrCreate(stdctx.Background(), host)
	r.pc.mu.Lock()
	r.pc.entries[host].expiresAt = time.Now().Add(-time.Second)
	r.pc.mu.Unlock()
	again, err := r.pc.GetOrCreate(stdctx.Background(), host)
	if err != nil || again != first || r.opened.Load() != 1 {
		t.Fatalf("pool replaced on expiry: opened %d, err %v", r.opened.Load(), err)
	}
}

func TestConcurrentRequestsAcrossAMove(t *testing.T) {
	const host = "acme.example"
	r := newPoolRig(t, Entry{ID: "a", Host: host, DatabaseURL: "db-a"})
	h := Middleware(r.reg, r.pc, nil, nil, nil, "")(http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
		got := DBFromContext(req.Context())
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.owner[got] != EntryFromContext(req.Context()).DatabaseURL {
			t.Error("a request got another context's pool")
		}
		if r.closed[got] {
			t.Error("a request got a closed pool")
		}
	}))
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			for j := range 50 {
				if i == 0 && j%10 == 0 {
					e := Entry{ID: "a", Host: host, DatabaseURL: "db-a"}
					if j%20 == 0 {
						e = Entry{ID: "b", Host: host, DatabaseURL: "db-b"}
					}
					r.src.set(e)
					_ = r.reg.Reload(stdctx.Background())
				}
				req := httptest.NewRequest(http.MethodGet, "/", nil)
				req.Header.Set("X-Forwarded-Host", host)
				h.ServeHTTP(httptest.NewRecorder(), req)
			}
		})
	}
	wg.Wait()
}

func TestConfigResolverFollowsTheContext(t *testing.T) {
	r := NewConfigResolver(&config.Config{}, &config.ResolvedConfig{}, nil)
	a, b := &config.ResolvedConfig{}, &Entry{ID: "b", Host: "acme.example", DatabaseURL: "db-b"}
	ea := &Entry{ID: "a", Host: "acme.example", DatabaseURL: "db-a"}
	r.cache[ea.Host] = configCacheEntry{cfg: a, exp: time.Now().Add(time.Hour), identity: ea.Identity()}
	calls := 0
	r.getSettings = settingsStub(&calls)
	if got := r.Resolve(WithEntry(stdctx.Background(), ea)); got != a || calls != 0 {
		t.Fatal("the cached config was not used for its own context")
	}
	if got := r.Resolve(WithEntry(stdctx.Background(), b)); got == a || calls != 1 {
		t.Fatal("the previous context's config was used")
	}
}

func settingsStub(calls *int) func(stdctx.Context) (*models.Settings, error) {
	return func(stdctx.Context) (*models.Settings, error) {
		*calls++
		return &models.Settings{}, nil
	}
}

func TestMoveAfterEvictIsReported(t *testing.T) {
	const host = "acme.example"
	r := newPoolRig(t, Entry{ID: "a", Host: host, DatabaseURL: "db-a"})
	var replaced []string
	r.pc.OnReplaced(func(old *Entry) { replaced = append(replaced, old.ID) })
	ctx := stdctx.Background()
	_, _ = r.pc.GetOrCreate(ctx, host)
	r.pc.Evict(host)
	_, _ = r.pc.GetOrCreate(ctx, host)
	if len(replaced) != 0 {
		t.Fatalf("a reload without a move reported %v", replaced)
	}
	r.pc.Evict(host)
	r.move(t, Entry{ID: "b", Host: host, DatabaseURL: "db-b"})
	_, _ = r.pc.GetOrCreate(ctx, host)
	_, _ = r.pc.GetOrCreate(ctx, host)
	if len(replaced) != 1 || replaced[0] != "a" {
		t.Fatalf("replaced = %v, want [a]", replaced)
	}
}

func TestStaleEntryCannotTakeTheHostnameBack(t *testing.T) {
	const host = "acme.example"
	r := newPoolRig(t, Entry{ID: "a", Host: host, DatabaseURL: "db-a"})
	ctx := stdctx.Background()
	stale := r.pc.Entry(host)
	r.move(t, Entry{ID: "b", Host: host, DatabaseURL: "db-b"})
	current, err := r.pc.GetOrCreate(ctx, host)
	if err != nil {
		t.Fatal(err)
	}
	if d, err := r.pc.ForEntry(ctx, stale); d != nil || err == nil {
		t.Fatalf("stale entry got %v, %v", d, err)
	}
	if d, err := r.pc.GetOrCreate(ctx, host); d != current || err != nil || r.opened.Load() != 1 {
		t.Fatalf("the current pool was replaced (opened %d, err %v)", r.opened.Load(), err)
	}
	if r.pc.Current(WithEntry(ctx, stale)) || !r.pc.Current(WithEntry(ctx, r.pc.Entry(host))) || !r.pc.Current(ctx) || !(*PoolCache)(nil).Current(WithEntry(ctx, stale)) {
		t.Fatal("Current must be false only for a context that lost its hostname")
	}
}
