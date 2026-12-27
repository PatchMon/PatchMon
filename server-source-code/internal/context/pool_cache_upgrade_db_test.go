package context

import (
	"bytes"
	stdctx "context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/migrate"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	gomigrate "github.com/golang-migrate/migrate/v4"
	"github.com/jackc/pgx/v5"
)

const (
	publicSchema    = 63 // the newest core migration in 2.1.8
	suspendedSchema = 40 // an old schema
)

type upgradeFleet struct {
	t      *testing.T
	prefix string
	admin  *pgx.Conn
	reg    *Registry
	hosts  []string
}

// newUpgradeFleet creates n contexts whose databases are at the schema of 2.1.8.
func newUpgradeFleet(t *testing.T, n int) *upgradeFleet {
	t.Helper()
	base := os.Getenv(pgtest.EnvURL)
	if base == "" {
		if os.Getenv("CI") != "" {
			t.Fatalf("%s must be set when CI is set", pgtest.EnvURL)
		}
		t.Skipf("%s not set", pgtest.EnvURL)
	}
	ctx := stdctx.Background()
	admin, err := pgtest.Conn(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close(ctx) })
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	f := &upgradeFleet{t: t, prefix: "patchmon_test_up_" + hex.EncodeToString(b[:]) + "_", admin: admin, reg: &Registry{byHost: map[string]*Entry{}}}
	for _, e := range f.contexts("ctx", n, publicSchema) {
		f.hosts = append(f.hosts, e.Host)
		f.reg.byHost[e.Host] = e
	}
	return f
}

// contexts creates n databases at the given core schema, and does not register them.
func (f *upgradeFleet) contexts(name string, n int, version uint) []*Entry {
	t, admin, ctx := f.t, f.admin, stdctx.Background()
	t.Helper()
	create := func(name, from string) string {
		t.Helper()
		sql := "CREATE DATABASE " + pgx.Identifier{name}.Sanitize()
		if from != "" {
			sql += " TEMPLATE " + pgx.Identifier{from}.Sanitize()
		}
		if _, err := admin.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_, _ = admin.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)")
		})
		u, _ := url.Parse(os.Getenv(pgtest.EnvURL))
		u.Path = "/" + name
		return u.String()
	}
	template := f.prefix + name + "_template"
	m, err := migrate.Open(create(template, ""))
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Migrate(version); err != nil && !errors.Is(err, gomigrate.ErrNoChange) {
		t.Fatal(err)
	}
	if _, err := m.Close(); err != nil {
		t.Fatal(err)
	}
	var out []*Entry
	for i := range n {
		host := fmt.Sprintf("%s-%02d.example.com", name, i)
		out = append(out, &Entry{ID: host, Host: host, DatabaseURL: create(fmt.Sprintf("%s%s%02d", f.prefix, name, i), template)})
	}
	return out
}

func (f *upgradeFleet) cache(limit int) *PoolCache {
	c := NewPoolCache(f.reg, &config.Config{DBConnectTimeout: pgtest.ConnectTimeout, HostPoolMaxConns: 2, HostPoolMinConns: 1, ContextMigrationLimit: limit}, 0,
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	f.t.Cleanup(func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		for _, e := range c.entries {
			e.db.Close()
		}
	})
	return c
}

// watchMigrations samples how many of the fleet's databases hold the migration lock and returns the highest count.
func (f *upgradeFleet) watchMigrations() (peak func() int) {
	f.t.Helper()
	conn, err := pgx.ConnectConfig(stdctx.Background(), f.admin.Config())
	if err != nil {
		f.t.Fatal(err)
	}
	stop, done := make(chan struct{}), make(chan int, 1)
	go func() {
		highest := 0
		for {
			select {
			case <-stop:
				done <- highest
				return
			case <-time.After(3 * time.Millisecond):
			}
			var n int
			if conn.QueryRow(stdctx.Background(), `SELECT count(DISTINCT l.database) FROM pg_locks l JOIN pg_database d ON d.oid = l.database
				WHERE l.locktype = 'advisory' AND l.granted AND d.datname LIKE $1`, f.prefix+"%").Scan(&n) == nil {
				highest = max(highest, n)
			}
		}
	}()
	return func() int {
		close(stop)
		n := <-done
		_ = conn.Close(stdctx.Background())
		return n
	}
}

func (f *upgradeFleet) upToDate(host string) bool {
	f.t.Helper()
	ok, err := migrate.UpToDate(stdctx.Background(), f.reg.byHost[host].DatabaseURL)
	if err != nil {
		f.t.Fatal(err)
	}
	return ok
}

func (f *upgradeFleet) get(ctx stdctx.Context, h http.Handler, host, method, path, accept string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil).WithContext(ctx)
	req.Header.Set("X-Forwarded-Host", host)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func (f *upgradeFleet) handler(c *PoolCache) http.Handler {
	return Middleware(f.reg, c, nil, nil, nil, "")(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := DBFromContext(r.Context()).Queries.GetFirstSettings(r.Context()); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	}))
}

func TestContextsUpgradeAFewAtATime(t *testing.T) {
	f := newUpgradeFleet(t, 30)
	const broken = "ctx-15.example.com"
	conn, err := pgx.Connect(stdctx.Background(), f.reg.byHost[broken].DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(stdctx.Background(), `DROP TABLE hosts CASCADE`); err != nil {
		t.Fatal(err)
	}
	_ = conn.Close(stdctx.Background())

	c := f.cache(2)
	var log syncBuffer
	c.log = slog.New(slog.NewTextHandler(&log, nil))
	release := make(chan struct{})
	var running atomic.Int64
	run := c.upgrades.run
	c.upgrades.run = func(ctx stdctx.Context, u *upgrade) error {
		running.Add(1)
		<-release
		return run(ctx, u)
	}
	h := f.handler(c)
	peak := f.watchMigrations()
	var wg, held sync.WaitGroup
	for i, host := range f.hosts {
		held.Go(func() {
			if rec := f.get(stdctx.Background(), h, host, http.MethodPost, "/api/v1/hosts/ping", ""); rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
				t.Errorf("%s while no upgrade can end: %d %s", host, rec.Code, rec.Body.String())
			}
		})
		held.Go(func() {
			if _, err := c.GetOrCreate(stdctx.Background(), host); !errors.Is(err, ErrUpgrading) {
				t.Errorf("job in context %d while no upgrade can end: %v", i, err)
			}
		})
	}
	answered := make(chan struct{})
	go func() { held.Wait(); close(answered) }()
	select {
	case <-answered:
	case <-time.After(2 * time.Minute):
		t.Error("requests or jobs wait for upgrades that do not end")
	}
	for end := time.Now().Add(time.Minute); running.Load() < 2 && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
	}
	if n := running.Load(); n != 2 {
		t.Errorf("%d upgrades run while none can end, want 2", n)
	}
	close(release)
	<-answered

	deadline := time.Now().Add(5 * time.Minute)
	for i, host := range f.hosts {
		for range 2 {
			wg.Go(func() {
				for time.Now().Before(deadline) {
					rec := f.get(stdctx.Background(), h, host, http.MethodPost, "/api/v1/hosts/ping", "")
					switch {
					case rec.Code == http.StatusOK, host == broken && strings.Contains(rec.Body.String(), "db_error"):
						return
					case rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "":
						t.Errorf("%s: %d %s", host, rec.Code, rec.Body.String())
						return
					}
					time.Sleep(20 * time.Millisecond)
				}
				t.Errorf("%s never became ready", host)
			})
		}
		wg.Go(func() {
			if _, err := c.GetOrCreate(stdctx.Background(), host); err != nil && !errors.Is(err, ErrUpgrading) && host != broken {
				t.Errorf("job in context %d: %v", i, err)
			}
		})
	}
	wg.Wait()
	if n := peak(); n < 1 || n > 2 {
		t.Errorf("%d contexts migrated at the same time, want at most 2", n)
	}
	for _, host := range f.hosts {
		if got := f.upToDate(host); got != (host != broken) {
			t.Errorf("%s at the newest schema: %v", host, got)
		}
	}

	c.mu.Lock()
	first := c.failures[broken]
	first.until = time.Now()
	c.failures[broken] = first
	c.mu.Unlock()
	again := time.Now()
	if _, err := c.GetOrCreate(withPatience(stdctx.Background(), patience{running: 5 * time.Minute, queued: 5 * time.Minute}), broken); err == nil {
		t.Error("the broken context upgraded")
	}
	c.mu.Lock()
	second := c.failures[broken]
	c.mu.Unlock()
	if first.upgrades != 1 || second.upgrades != 2 || second.until.Sub(again) < time.Minute {
		t.Errorf("failures %d then %d, next try in %s; want 1, 2 and a minute", first.upgrades, second.upgrades, second.until.Sub(again))
	}
	if n := strings.Count(log.String(), "context database upgrade failed"); n != 1 || !strings.Contains(log.String(), "host="+broken) {
		t.Errorf("%d log lines about the broken context, want 1:\n%s", n, log.String())
	}
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestRequestsWhileAContextWaitsForItsUpgrade(t *testing.T) {
	f := newUpgradeFleet(t, 3)
	if err := migrate.Run(f.reg.byHost[f.hosts[0]].DatabaseURL, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}
	c := f.cache(1)
	release := make(chan struct{})
	run := c.upgrades.run
	c.upgrades.run = func(ctx stdctx.Context, u *upgrade) error { <-release; return run(ctx, u) }
	h := f.handler(c)
	bg := stdctx.Background()
	if _, err := c.GetOrCreate(bg, f.hosts[1]); !errors.Is(err, ErrUpgrading) {
		t.Fatalf("a job in a context that needs an upgrade: %v", err)
	}
	if rec := f.get(bg, h, f.hosts[0], http.MethodGet, "/api/v1/hosts", ""); rec.Code != http.StatusOK {
		t.Errorf("an up to date context while others wait: %d %s", rec.Code, rec.Body.String())
	}

	waiting := f.hosts[2]
	began := time.Now()
	rec := f.get(bg, h, waiting, http.MethodGet, "/api/v1/agents/ws", "")
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "15" || !strings.Contains(rec.Body.String(), `"code":"upgrading"`) || time.Since(began) > 2*time.Second {
		t.Errorf("agent request: %d %v %s after %s", rec.Code, rec.Header(), rec.Body.String(), time.Since(began))
	}
	if rec := f.get(bg, h, waiting, http.MethodGet, "/", "text/html,*/*"); rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "<h1>Upgrade in progress</h1>") {
		t.Errorf("browser: %d %s", rec.Code, rec.Body.String())
	}
	var open int
	if err := f.admin.QueryRow(bg, `SELECT count(*) FROM pg_stat_activity WHERE datname = $1`, f.prefix+"ctx02").Scan(&open); err != nil || open != 0 {
		t.Errorf("a waiting context holds %d connections (%v), want none", open, err)
	}
	health := Middleware(f.reg, c, nil, nil, nil, "")(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	if rec := f.get(bg, health, waiting, http.MethodGet, "/health", ""); rec.Code != http.StatusOK {
		t.Errorf("health check: %d", rec.Code)
	}

	answered := make(chan int, 1)
	go func() {
		answered <- f.get(bg, h, waiting, http.MethodPost, "/api/v1/patching/runs/r1/output", "").Code
	}()
	select {
	case code := <-answered:
		t.Fatalf("an agent's result was answered with %d before the upgrade ended", code)
	case <-time.After(500 * time.Millisecond):
	}
	close(release)
	select {
	case code := <-answered:
		if code != http.StatusOK {
			t.Errorf("agent result after the upgrade: %d", code)
		}
	case <-time.After(30 * time.Second):
		t.Error("the agent's result is still waiting")
	}
}

func TestStoppingFinishesTheRunningMigration(t *testing.T) {
	f := newUpgradeFleet(t, 3)
	c := f.cache(1)
	for _, host := range f.hosts {
		if _, err := c.GetOrCreate(stdctx.Background(), host); !errors.Is(err, ErrUpgrading) {
			t.Fatal(err)
		}
	}
	time.Sleep(100 * time.Millisecond)
	ctx, cancel := stdctx.WithTimeout(stdctx.Background(), 8*time.Second)
	defer cancel()
	if err := c.StopUpgrades(ctx); err != nil {
		t.Fatal(err)
	}
	ready := 0
	for i, host := range f.hosts {
		conn, err := pgx.Connect(ctx, f.reg.byHost[host].DatabaseURL)
		if err != nil {
			t.Fatal(err)
		}
		var version int
		var dirty bool
		if err := conn.QueryRow(ctx, `SELECT version, dirty FROM schema_migrations`).Scan(&version, &dirty); err != nil || dirty {
			t.Errorf("%s: version %d, dirty %v (%v)", host, version, dirty, err)
		}
		_ = conn.Close(ctx)
		if i > 0 && version != publicSchema {
			t.Errorf("%s was started after the stop: version %d", host, version)
		}
		if f.upToDate(host) {
			ready++
		}
	}
	if ready == len(f.hosts) {
		t.Error("nothing was left to do, so the stop was not tested")
	}
	if _, err := f.cache(2).GetOrCreate(withPatience(stdctx.Background(), patience{running: time.Minute, queued: time.Minute}), f.hosts[0]); err != nil || !f.upToDate(f.hosts[0]) {
		t.Errorf("the next server did not finish the upgrade: %v", err)
	}
}

func TestUpgradeAllReportsEveryContextAndCanRunAgain(t *testing.T) {
	f := newUpgradeFleet(t, 30)
	const broken, unreachable = "ctx-07.example.com", "ctx-08.example.com"
	conn, err := pgx.Connect(stdctx.Background(), f.reg.byHost[broken].DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(stdctx.Background(), `DROP TABLE hosts CASCADE`); err != nil {
		t.Fatal(err)
	}
	_ = conn.Close(stdctx.Background())
	f.reg.byHost[unreachable].DatabaseURL = "postgresql://someone:s3cr3t@127.0.0.1:1/none"

	run := func() map[string]UpgradeResult {
		t.Helper()
		peak := f.watchMigrations()
		got := map[string]UpgradeResult{}
		f.cache(2).UpgradeAll(stdctx.Background(), f.reg.Active(), func(r UpgradeResult) {
			if _, twice := got[r.Host]; twice {
				t.Errorf("%s reported twice", r.Host)
			}
			got[r.Host] = r
		})
		if n := peak(); n > 2 {
			t.Errorf("%d contexts migrated at the same time, want at most 2", n)
		}
		if len(got) != len(f.hosts) {
			t.Errorf("%d contexts reported, want %d", len(got), len(f.hosts))
		}
		for _, host := range []string{broken, unreachable} {
			if err := got[host].Err; err == nil || strings.Contains(err.Error(), "s3cr3t") {
				t.Errorf("%s: %v", host, err)
			}
			delete(got, host)
		}
		return got
	}
	for host, r := range run() {
		if r.Err != nil || r.UpToDate || r.From != publicSchema || r.To <= publicSchema {
			t.Errorf("first run, %s: %+v", host, r)
		}
	}
	for host, r := range run() {
		if r.Err != nil || !r.UpToDate {
			t.Errorf("second run, %s: %+v", host, r)
		}
	}

	stopped, cancel := stdctx.WithCancel(stdctx.Background())
	cancel()
	n := 0
	f.cache(2).UpgradeAll(stopped, f.reg.Active(), func(r UpgradeResult) {
		if len(r.Waiting) > 0 {
			return
		}
		n++
		if r.Err == nil || !r.NotDone {
			t.Errorf("%s reported as done after the command was interrupted", r.Host)
		}
	})
	if n != len(f.hosts) {
		t.Errorf("%d contexts reported after an interruption, want %d", n, len(f.hosts))
	}
}

func TestASuspendedContextUpgradesWhenItIsSwitchedOn(t *testing.T) {
	f := newUpgradeFleet(t, 6)
	old := f.contexts("old", 2, suspendedSchema)
	c := f.cache(2)
	h := f.handler(c)
	peak := f.watchMigrations()
	bg := stdctx.Background()
	for _, host := range f.hosts {
		if _, err := c.GetOrCreate(bg, host); !errors.Is(err, ErrUpgrading) {
			t.Fatalf("%s: %v", host, err)
		}
	}
	f.reg.mu.Lock()
	for _, e := range old {
		f.reg.byHost[e.Host] = e
	}
	f.reg.mu.Unlock()
	if rec := f.get(bg, h, old[0].Host, http.MethodGet, "/api/v1/hosts", ""); rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
		t.Errorf("a context switched on while others migrate: %d %s", rec.Code, rec.Body.String())
	}
	for _, e := range append(old, f.reg.Active()...) {
		for deadline := time.Now().Add(time.Minute); ; time.Sleep(20 * time.Millisecond) {
			if rec := f.get(bg, h, e.Host, http.MethodGet, "/api/v1/hosts", ""); rec.Code == http.StatusOK {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s never became ready", e.Host)
			}
		}
		if !f.upToDate(e.Host) {
			t.Errorf("%s is not at the newest schema", e.Host)
		}
	}
	if n := peak(); n < 1 || n > 2 {
		t.Errorf("%d contexts migrated at the same time, want at most 2", n)
	}
}

func TestTheCommandUpgradesSuspendedContextsFromAnOldSchema(t *testing.T) {
	f := newUpgradeFleet(t, 0)
	old := f.contexts("old", 3, suspendedSchema)
	n := 0
	f.cache(2).UpgradeAll(stdctx.Background(), old, func(r UpgradeResult) {
		n++
		if r.Err != nil || r.From != suspendedSchema || r.To <= publicSchema || r.Took <= 0 {
			t.Errorf("%+v", r)
		}
	})
	if n != len(old) {
		t.Errorf("%d contexts reported, want %d", n, len(old))
	}
}

func TestContextsWithAForeignLockHoldUpNobodyElse(t *testing.T) {
	setSlowUpgrade(t, 3*time.Second)
	prev := waitingNotice
	waitingNotice = 500 * time.Millisecond
	t.Cleanup(func() { waitingNotice = prev })
	f := newUpgradeFleet(t, 8)
	ctx := stdctx.Background()
	var locks []*pgx.Conn
	for _, host := range f.hosts[:2] {
		conn, err := pgx.Connect(ctx, f.reg.byHost[host].DatabaseURL)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close(ctx) }()
		if _, err := conn.Exec(ctx, `BEGIN; LOCK TABLE hosts, users, patch_runs IN ACCESS SHARE MODE`); err != nil {
			t.Fatal(err)
		}
		locks = append(locks, conn)
	}
	var slow, done, waiting []string
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		f.cache(2).UpgradeAll(ctx, f.reg.Active(), func(r UpgradeResult) {
			if r.Slow != "" {
				slow = append(slow, r.Slow)
				return
			}
			if len(r.Waiting) > 0 {
				if waiting == nil && len(done) == 6 && len(r.Waiting) == len(locks) {
					waiting = r.Waiting
					for _, conn := range locks {
						_, _ = conn.Exec(ctx, `COMMIT`)
					}
				}
				return
			}
			if r.Err != nil {
				t.Errorf("%s: %v", r.Host, r.Err)
			}
			done = append(done, r.Host)
		})
	}()
	select {
	case <-stopped:
	case <-time.After(90 * time.Second):
		t.Fatalf("done %v, slow %v", done, slow)
	}
	if len(done) != 8 || slices.Contains(done[:6], f.hosts[0]) || slices.Contains(done[:6], f.hosts[1]) {
		t.Errorf("order %v, want the two locked contexts last", done)
	}
	if len(waiting) != 2 || !strings.HasPrefix(waiting[0], f.hosts[0]) || !strings.HasPrefix(waiting[1], f.hosts[1]) {
		t.Errorf("contexts that hold up the end: %v, want the two locked ones", waiting)
	}
	for _, host := range f.hosts[:2] {
		if !slices.ContainsFunc(slow, func(s string) bool { return strings.HasPrefix(s, host+" (core migration after ") }) {
			t.Errorf("%s is not named as slow: %v", host, slow)
		}
	}
}
