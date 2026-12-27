package engine

import (
	stdctx "context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

type memorySource struct{ rows atomic.Pointer[[]Workspace] }

func (s *memorySource) Workspaces(stdctx.Context) ([]Workspace, error) { return *s.rows.Load(), nil }
func (s *memorySource) set(rows ...Workspace)                          { s.rows.Store(&rows) }

func raceRow(id string, state WorkspaceState) Workspace {
	return Workspace{ID: id, Address: id + ".example.test", State: state, DatabaseURL: "postgresql://u:p@db/" + id}
}

func loadForRace(t *testing.T, open func(*hostctx.Entry) *database.DB, rows ...Workspace) (*memorySource, *Workspaces) {
	t.Helper()
	src := &memorySource{}
	src.set(rows...)
	ws, err := NewWorkspaces(stdctx.Background(), src, &config.Config{}, Main{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ws.pools.WithOpener(func(_ stdctx.Context, e *hostctx.Entry) (*database.DB, error) { return open(e), nil })
	t.Cleanup(hostctx.EnableWorkspaces())
	return src, ws
}

// closable are databases that can be closed; a pool that was evicted closes its one after a minute.
func closable(t *testing.T, n int) []*database.DB {
	t.Helper()
	d := pgtest.OpenEmpty(t)
	out := make([]*database.DB, n)
	for i := range out {
		var err error
		if out[i], err = d.Derive(stdctx.Background(), func(*pgxpool.Config) {}, func() {}); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func TestAPoolOpenedDuringAReloadIsNotKept(t *testing.T) {
	opening, goOn := make(chan struct{}), make(chan struct{})
	dbs := closable(t, 1)
	var opened atomic.Int64
	src, ws := loadForRace(t, func(*hostctx.Entry) *database.DB {
		if opened.Add(1) == 1 {
			close(opening)
			<-goOn
		}
		return dbs[0]
	}, raceRow("acme", WorkspaceActive))
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = ws.pools.GetOrCreate(stdctx.Background(), "acme.example.test")
	}()
	<-opening
	src.set(raceRow("acme", WorkspaceSuspended))
	if err := ws.Reload(stdctx.Background()); err != nil {
		t.Fatal(err)
	}
	close(goOn)
	<-done
	src.set(raceRow("acme", WorkspaceActive))
	if err := ws.Reload(stdctx.Background()); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); opened.Load() == 1; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("a resumed workspace gets the pool from before it was suspended")
		}
		if d, err := ws.pools.GetOrCreate(stdctx.Background(), "acme.example.test"); d == nil || err != nil {
			t.Fatal(d, err)
		}
	}
}

// A workspace's address and its jobs may be refused at any moment of a change, and must never be main's.
func TestNoChangeOfTheListOpensMain(t *testing.T) {
	dbsOf := closable(t, 2)
	main, acme, beta := &database.DB{}, dbsOf[0], dbsOf[1]
	dbs := map[string]*database.DB{"acme.example.test": acme, "beta.example.test": beta}
	src, ws := loadForRace(t, func(e *hostctx.Entry) *database.DB { return dbs[e.Host] }, raceRow("acme", WorkspaceActive), raceRow("beta", WorkspaceActive))

	var served, refused atomic.Int64
	h := ws.Middleware(main, nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		db, kind := hostctx.DBFromContext(r.Context()), hostctx.KindOf(r.Context())
		want, wantKind := main, hostctx.KindMain
		if d := dbs[RequestAddress(r)]; d != nil {
			want, wantKind = d, hostctx.KindWorkspace
			served.Add(1)
		}
		if db != want || kind != wantKind {
			t.Errorf("%s served as %v", RequestAddress(r), kind)
		}
	}))
	var stop atomic.Bool
	var wg sync.WaitGroup
	for _, host := range []string{"acme.example.test", "beta.example.test", "patch.example.test"} {
		for range 4 {
			wg.Go(func() {
				for !stop.Load() {
					req := httptest.NewRequest(http.MethodGet, "/", nil)
					req.Host = host
					rec := httptest.NewRecorder()
					h.ServeHTTP(rec, req)
					if rec.Code == http.StatusServiceUnavailable {
						if refused.Add(1); host != "acme.example.test" {
							t.Errorf("%s refused", host)
						}
					}
					e, err := ws.JobEntry(host)
					if main := e == nil && err == nil; main != (host == "patch.example.test") {
						t.Errorf("a job of %s: %v %v", host, e, err)
					}
				}
			})
		}
	}
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); {
		for _, state := range []WorkspaceState{WorkspaceSuspended, WorkspaceDeleted, "creating", WorkspaceActive} {
			src.set(raceRow("beta", WorkspaceActive), raceRow("acme", state))
			if err := ws.Reload(stdctx.Background()); err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Host = "acme.example.test"
			rec := httptest.NewRecorder()
			if h.ServeHTTP(rec, req); (rec.Code == http.StatusOK) != (state == WorkspaceActive) {
				t.Errorf("after Reload a %s workspace answers %d", state, rec.Code)
			}
		}
	}
	stop.Store(true)
	wg.Wait()
	if served.Load() == 0 || refused.Load() == 0 {
		t.Fatalf("served %d, refused %d", served.Load(), refused.Load())
	}
}

func TestWhatIsStillOpenEndsAfterAWorkspaceStopped(t *testing.T) {
	defer func(d time.Duration) { stopGrace = d }(stopGrace)
	stopGrace = 50 * time.Millisecond
	dbs := closable(t, 1)
	src, ws := loadForRace(t, func(*hostctx.Entry) *database.DB { return dbs[0] }, raceRow("acme", WorkspaceActive), raceRow("beta", WorkspaceActive))
	started, ended := make(chan string, 2), make(chan string, 2)
	h := ws.Middleware(nil, nil)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		name := hostctx.TenantHostKey(r.Context())
		started <- name
		<-r.Context().Done()
		ended <- name
	}))
	ctx, finish := stdctx.WithCancel(stdctx.Background())
	defer finish()
	for _, host := range []string{"acme.example.test", "beta.example.test"} {
		req := httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx)
		req.Host = host
		go h.ServeHTTP(httptest.NewRecorder(), req)
	}
	<-started
	<-started
	src.set(raceRow("acme", WorkspaceSuspended), raceRow("beta", WorkspaceActive))
	if err := ws.Reload(stdctx.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case name := <-ended:
		if name != "acme.example.test" {
			t.Fatalf("%s ended", name)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a request of a suspended workspace goes on")
	}
	select {
	case name := <-ended:
		t.Fatalf("%s ended too", name)
	case <-time.After(5 * stopGrace):
	}
	src.set(raceRow("acme", WorkspaceActive), raceRow("beta", WorkspaceActive))
	if err := ws.Reload(stdctx.Background()); err != nil {
		t.Fatal(err)
	}
	e, _ := ws.JobEntry("acme.example.test")
	again, done := ws.within(stdctx.Background(), e)
	defer done()
	time.Sleep(2 * stopGrace)
	if again.Err() != nil {
		t.Fatal("a resumed workspace ends new requests")
	}
}
