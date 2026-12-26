package context

import (
	stdctx "context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
)

func TestUpgradesRunInOrderOfRankAndArrival(t *testing.T) {
	order := make(chan string, 8)
	gate := make(chan struct{})
	q := newUpgradeQueue(1, func(_ stdctx.Context, u *upgrade) error { order <- u.entry.Host; <-gate; return nil })
	ctx := stdctx.Background()
	entries := map[string]*Entry{}
	for _, h := range []string{"a", "b", "c", "d", "e", "f"} {
		entries[h] = &Entry{ID: h, Host: h, DatabaseURL: h}
		if _, err := q.add(ctx, entries[h]); err != nil {
			t.Fatal(err)
		}
	}
	for _, call := range []struct {
		host string
		rank int
	}{{"c", rankRequest}, {"e", rankResult}, {"b", rankRequest}, {"d", rankResult}, {"c", 0}} {
		if u := q.find(withPatience(ctx, patience{rank: call.rank}), entries[call.host]); u == nil {
			t.Fatalf("%s is not queued", call.host)
		}
	}
	if u := q.find(ctx, &Entry{ID: "other", Host: "b", DatabaseURL: "b"}); u != nil {
		t.Error("another context on the same hostname joined b's upgrade")
	}
	var got []string
	for range 6 {
		got = append(got, <-order)
		gate <- struct{}{}
	}
	if want := []string{"a", "e", "d", "c", "b", "f"}; !slices.Equal(got, want) {
		t.Errorf("order %v, want %v", got, want)
	}
}

func TestCallersWaitAsLongAsTheirPatience(t *testing.T) {
	gate := make(chan struct{})
	q := newUpgradeQueue(1, func(stdctx.Context, *upgrade) error { <-gate; return nil })
	ctx := stdctx.Background()
	running, err := q.add(ctx, &Entry{ID: "a", Host: "a"})
	if err != nil {
		t.Fatal(err)
	}
	<-running.started
	queued, err := q.add(ctx, &Entry{ID: "b", Host: "b"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name     string
		u        *upgrade
		p        patience
		min, max time.Duration
	}{
		{"a job, running", running, patience{}, 0, 200 * time.Millisecond},
		{"a job, queued", queued, patience{}, 0, 200 * time.Millisecond},
		{"a page, running", running, patience{running: 300 * time.Millisecond}, 250 * time.Millisecond, time.Second},
		{"a page, queued", queued, patience{running: 5 * time.Second}, 0, 200 * time.Millisecond},
		{"a result, queued", queued, patience{running: time.Second, queued: 300 * time.Millisecond}, 250 * time.Millisecond, time.Second},
	} {
		began := time.Now()
		if err := tc.u.wait(withPatience(ctx, tc.p)); !errors.Is(err, ErrUpgrading) {
			t.Errorf("%s: %v", tc.name, err)
		}
		if took := time.Since(began); took < tc.min || took > tc.max {
			t.Errorf("%s waited %s, want %s to %s", tc.name, took, tc.min, tc.max)
		}
	}
	heldRequests.Add(maxHeldRequests)
	began := time.Now()
	if err := queued.wait(withPatience(ctx, patience{running: 5 * time.Second, queued: 5 * time.Second, rank: rankResult})); !errors.Is(err, ErrUpgrading) || time.Since(began) > time.Second {
		t.Errorf("a request above the limit waited %s: %v", time.Since(began), err)
	}
	heldRequests.Add(-maxHeldRequests)
	close(gate)
	if err := queued.wait(withPatience(ctx, patience{running: 5 * time.Second, queued: 5 * time.Second})); err != nil {
		t.Errorf("after the upgrades ended: %v", err)
	}
}

func TestAFailedUpgradePausesLongerEachTime(t *testing.T) {
	c := NewPoolCache(nil, &config.Config{}, 0, slog.New(slog.NewTextHandler(io.Discard, nil)))
	var got []time.Duration
	for range 8 {
		_ = c.recordUpgradeFailure("a", "id", errors.New("boom"))
		_ = c.recordFailure("a", "id", errors.New("connection refused"))
		_ = c.recordUpgradeFailure("b", "id", errors.New("boom"))
		got = append(got, time.Until(c.failures["b"].until).Round(time.Second))
	}
	want := []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 15 * time.Minute, 15 * time.Minute, 15 * time.Minute}
	if !slices.Equal(got, want) {
		t.Errorf("pauses %v, want %v", got, want)
	}
	if n := c.failures["a"].upgrades; n != 8 {
		t.Errorf("an outage in between forgot the failed upgrades: %d, want 8", n)
	}
	_ = c.recordUpgradeFailure("b", "another context", errors.New("boom"))
	if n := c.failures["b"].upgrades; n != 1 {
		t.Errorf("another context on the hostname starts at %d failures, want 1", n)
	}
}

func TestAPatientCallerDoesNotHoldUpAJob(t *testing.T) {
	entry := &Entry{ID: "a", Host: "a.example.test", DatabaseURL: "a"}
	reg := &Registry{byHost: map[string]*Entry{entry.Host: entry}}
	c := NewPoolCache(reg, &config.Config{}, 0, slog.New(slog.NewTextHandler(io.Discard, nil)))
	never := make(chan struct{})
	defer close(never)
	c.upgrades.run = func(stdctx.Context, *upgrade) error { <-never; return nil }
	opening, gate := make(chan struct{}, 2), make(chan struct{})
	c.open = func(ctx stdctx.Context, e *Entry) (*database.DB, error) {
		opening <- struct{}{}
		<-gate
		u, err := c.upgrades.add(ctx, e)
		if err != nil {
			return nil, err
		}
		return nil, pendingUpgrade{u}
	}
	patient, cancel := stdctx.WithCancel(withPatience(stdctx.Background(), patience{running: time.Minute, queued: time.Minute}))
	defer cancel()
	go func() { _, _ = c.GetOrCreate(patient, entry.Host) }()
	<-opening
	job := make(chan error, 1)
	go func() { _, err := c.GetOrCreate(stdctx.Background(), entry.Host); job <- err }()
	time.Sleep(100 * time.Millisecond)
	close(gate)
	select {
	case err := <-job:
		if !errors.Is(err, ErrUpgrading) {
			t.Errorf("job: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Error("the job waits as long as the patient caller")
	}
}

func TestAllCachesOfTheProcessShareTheLimit(t *testing.T) {
	var mu sync.Mutex
	running, peak := 0, 0
	run := func(stdctx.Context, *upgrade) error {
		mu.Lock()
		running++
		peak = max(peak, running)
		mu.Unlock()
		time.Sleep(20 * time.Millisecond)
		mu.Lock()
		running--
		mu.Unlock()
		return nil
	}
	ctx := stdctx.Background()
	var all []*upgrade
	for cache := range 3 {
		q := newUpgradeQueue(2, run)
		for i := range 10 {
			u, err := q.add(ctx, &Entry{ID: fmt.Sprint(cache, i), Host: fmt.Sprintf("ctx-%d.example.test", i)})
			if err != nil {
				t.Fatal(err)
			}
			all = append(all, u)
		}
	}
	for i, u := range all {
		select {
		case <-u.done:
		case <-time.After(10 * time.Second):
			t.Fatalf("upgrade %d never ran", i)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if peak != 2 {
		t.Errorf("%d upgrades ran at once in three caches, want 2", peak)
	}
}

func setSlowUpgrade(t *testing.T, d time.Duration) {
	t.Helper()
	prev := slowUpgrade
	slowUpgrade = d
	t.Cleanup(func() { slowUpgrade = prev })
}

func TestAHangingUpgradeGivesItsPlaceBack(t *testing.T) {
	setSlowUpgrade(t, 200*time.Millisecond)
	release := make(chan struct{})
	var mu sync.Mutex
	var done []string
	q := newUpgradeQueue(2, func(_ stdctx.Context, u *upgrade) error {
		if strings.HasPrefix(u.entry.Host, "hang") {
			u.options(0).Doing("core migration after 97")
			<-release
		}
		mu.Lock()
		done = append(done, u.entry.Host)
		mu.Unlock()
		return nil
	})
	slow := make(chan string, 16)
	q.slow = func(u *upgrade) { slow <- u.String() }
	ctx := stdctx.Background()
	var others []*upgrade
	for _, host := range []string{"hang-1", "hang-2", "a", "b", "c"} {
		u, err := q.add(ctx, &Entry{ID: host, Host: host})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(host, "hang") {
			others = append(others, u)
		}
	}
	for _, u := range others {
		if err := u.wait(withPatience(ctx, patience{running: 5 * time.Second, queued: 5 * time.Second})); err != nil {
			t.Errorf("%s behind two hanging contexts: %v", u.entry.Host, err)
		}
	}
	got := []string{<-slow, <-slow}
	slices.Sort(got)
	if want := []string{"hang-1 (core migration after 97)", "hang-2 (core migration after 97)"}; !slices.Equal(got, want) || len(slow) != 0 {
		t.Errorf("reported as slow: %v and %d more, want %v", got, len(slow), want)
	}
	if running, stuck := q.stillRunning(); !slices.Equal(running, got) || !stuck {
		t.Errorf("still running: %q, stuck %v", running, stuck)
	}
	close(release)
	q.ended.Wait()
	if len(done) != 5 {
		t.Errorf("%d upgrades ended, want 5", len(done))
	}
	processUpgrades.mu.Lock()
	defer processUpgrades.mu.Unlock()
	if processUpgrades.running != 0 || processUpgrades.slow != 0 {
		t.Errorf("%d running and %d slow upgrades are left in the count", processUpgrades.running, processUpgrades.slow)
	}
}

func TestHangingUpgradesHaveATotal(t *testing.T) {
	setSlowUpgrade(t, 20*time.Millisecond)
	release := make(chan struct{})
	started := make(chan struct{}, 32)
	q := newUpgradeQueue(2, func(stdctx.Context, *upgrade) error { started <- struct{}{}; <-release; return nil })
	for i := range 12 {
		if _, err := q.add(stdctx.Background(), &Entry{ID: fmt.Sprint(i), Host: fmt.Sprintf("hang-%d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	for range config.MaxContextMigrations {
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			t.Fatal("not every place up to the total was used")
		}
	}
	time.Sleep(200 * time.Millisecond)
	if n := len(started); n != 0 {
		t.Errorf("%d upgrades more than the total of %d run", n, config.MaxContextMigrations)
	}
	close(release)
	for names, _ := q.stillRunning(); len(names) > 0; names, _ = q.stillRunning() {
		time.Sleep(5 * time.Millisecond)
	}
	q.ended.Wait()
}

func TestOneContextCannotTakeEveryWaitingPlace(t *testing.T) {
	gate := make(chan struct{})
	q := newUpgradeQueue(1, func(stdctx.Context, *upgrade) error { <-gate; return nil })
	result := withPatience(stdctx.Background(), patience{running: 20 * time.Second, queued: 20 * time.Second, rank: rankResult})
	flooded, err := q.add(stdctx.Background(), &Entry{ID: "a", Host: "a"})
	if err != nil {
		t.Fatal(err)
	}
	quiet, err := q.add(stdctx.Background(), &Entry{ID: "b", Host: "b"})
	if err != nil {
		t.Fatal(err)
	}
	answers := make(chan error, 600)
	for range 520 {
		go func() { answers <- flooded.wait(result) }()
	}
	for range 520 - maxHeldByContext {
		if err := <-answers; !errors.Is(err, ErrUpgrading) {
			t.Fatalf("a request above the context's limit: %v", err)
		}
	}
	if n := heldRequests.Load(); n != maxHeldByContext {
		t.Errorf("%d requests are held, want %d", n, maxHeldByContext)
	}
	other := make(chan error, 1)
	go func() { other <- quiet.wait(result) }()
	select {
	case err := <-other:
		t.Fatalf("another context's result was not held: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	close(gate)
	if err := <-other; err != nil {
		t.Errorf("another context's result: %v", err)
	}
	for range maxHeldByContext {
		if err := <-answers; err != nil {
			t.Errorf("a held result: %v", err)
		}
	}
	if n := heldRequests.Load(); n != 0 {
		t.Errorf("%d held requests are left in the count", n)
	}
}

func TestAPanicInOneUpgradeIsThatContextsFailure(t *testing.T) {
	entry := &Entry{ID: "a", Host: "a.example.test", DatabaseURL: "a"}
	c := NewPoolCache(&Registry{byHost: map[string]*Entry{entry.Host: entry}}, &config.Config{}, 0, slog.New(slog.NewTextHandler(io.Discard, nil)))
	c.upgrades.run = func(stdctx.Context, *upgrade) error { panic("boom") }
	u, err := c.upgrades.add(stdctx.Background(), entry)
	if err != nil {
		t.Fatal(err)
	}
	if err := u.wait(withPatience(stdctx.Background(), patience{running: 5 * time.Second, queued: 5 * time.Second})); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Errorf("the upgrade that panicked: %v", err)
	}
	if err := c.recentFailure(entry.Host, entry.Identity()); err == nil {
		t.Error("the failure is not remembered, so every request would try again")
	}
}

func TestABurstOfRequestsChecksAContextOnce(t *testing.T) {
	entry := &Entry{ID: "a", Host: "a.example.test", DatabaseURL: "a"}
	c := NewPoolCache(&Registry{byHost: map[string]*Entry{entry.Host: entry}}, &config.Config{}, 0, slog.New(slog.NewTextHandler(io.Discard, nil)))
	never := make(chan struct{})
	defer close(never)
	c.upgrades.run = func(stdctx.Context, *upgrade) error { <-never; return nil }
	var checks atomic.Int64
	c.open = func(ctx stdctx.Context, e *Entry) (*database.DB, error) {
		checks.Add(1)
		time.Sleep(20 * time.Millisecond)
		u, err := c.upgrades.add(ctx, e)
		if err != nil {
			return nil, err
		}
		return nil, pendingUpgrade{u}
	}
	var wg sync.WaitGroup
	for range 200 {
		wg.Go(func() {
			if _, err := c.GetOrCreate(stdctx.Background(), entry.Host); !errors.Is(err, ErrUpgrading) {
				t.Errorf("%v", err)
			}
		})
	}
	wg.Wait()
	if n := checks.Load(); n != 1 {
		t.Errorf("the database was checked %d times for 200 requests, want once", n)
	}
}

func TestOnlyThePlatformAndAgentResultsWait(t *testing.T) {
	var got patience
	seen := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = requestPatience(r) })
	for _, tc := range []struct {
		name, method, path string
		handler            http.Handler
		want               patience
	}{
		{"page", http.MethodGet, "/", seen, patience{running: requestUpgradeWait, rank: rankRequest}},
		{"agent result", http.MethodPost, "/api/v1/patching/runs/r/output", seen, patience{agentResultUpgradeWait, agentResultUpgradeWait, rankResult}},
		{"reading a result", http.MethodGet, "/api/v1/patching/runs/r/output", seen, patience{running: requestUpgradeWait, rank: rankRequest}},
		{"licence path on the public listener", http.MethodPost, "/api/v1/internal/license/key", seen, patience{running: requestUpgradeWait, rank: rankRequest}},
		{"licence delivery on the internal listener", http.MethodPost, "/api/v1/internal/license/key", PlatformRequest(seen), patience{platformUpgradeWait, platformUpgradeWait, rankResult}},
	} {
		tc.handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(tc.method, tc.path, nil))
		if got != tc.want {
			t.Errorf("%s: %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestAHeldResultQueuesAgainWhenAnotherServerUpgrades(t *testing.T) {
	entry := &Entry{ID: "a", Host: "a.example.test", DatabaseURL: "a"}
	c := NewPoolCache(&Registry{byHost: map[string]*Entry{entry.Host: entry}}, &config.Config{}, 0, slog.New(slog.NewTextHandler(io.Discard, nil)))
	var tries atomic.Int64
	c.upgrades.run = func(stdctx.Context, *upgrade) error {
		if tries.Add(1) < 3 {
			time.Sleep(50 * time.Millisecond)
			return errOtherServer
		}
		return nil
	}
	c.open = func(ctx stdctx.Context, e *Entry) (*database.DB, error) {
		if tries.Load() >= 3 {
			return &database.DB{}, nil
		}
		u, err := c.upgrades.add(ctx, e)
		if err != nil {
			return nil, err
		}
		return nil, pendingUpgrade{u}
	}
	page := withPatience(stdctx.Background(), patience{running: 10 * time.Second, rank: rankRequest})
	if _, err := c.GetOrCreate(page, entry.Host); !errors.Is(err, ErrUpgrading) || tries.Load() != 1 {
		t.Errorf("a page while another server upgrades: %v after %d tries, want ErrUpgrading after 1", err, tries.Load())
	}
	result := withPatience(stdctx.Background(), patience{running: 10 * time.Second, queued: 10 * time.Second, rank: rankResult})
	if d, err := c.GetOrCreate(result, entry.Host); err != nil || d == nil || tries.Load() != 3 {
		t.Errorf("a held result while another server upgrades: %v after %d tries", err, tries.Load())
	}

	tries.Store(-1 << 40)
	began := time.Now()
	short := withPatience(stdctx.Background(), patience{running: 300 * time.Millisecond, queued: 300 * time.Millisecond, rank: rankResult})
	c.Evict(entry.Host)
	if _, err := c.GetOrCreate(short, entry.Host); !errors.Is(err, ErrUpgrading) || time.Since(began) < 250*time.Millisecond || time.Since(began) > 2*time.Second {
		t.Errorf("a held result whose time is over: %v after %s", err, time.Since(began))
	}
}

func TestAHeldResultWaitsNoLongerThanItsLimit(t *testing.T) {
	gate := make(chan struct{})
	defer close(gate)
	first := make(chan struct{})
	q := newUpgradeQueue(1, func(_ stdctx.Context, u *upgrade) error {
		if u.entry.Host == "first" {
			<-first
			return nil
		}
		<-gate
		return nil
	})
	if _, err := q.add(stdctx.Background(), &Entry{ID: "first", Host: "first"}); err != nil {
		t.Fatal(err)
	}
	u, err := q.add(stdctx.Background(), &Entry{ID: "b", Host: "b"})
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(300*time.Millisecond, func() { close(first) })
	began := time.Now()
	err = u.wait(withPatience(stdctx.Background(), patience{running: 500 * time.Millisecond, queued: 500 * time.Millisecond, rank: rankResult}))
	if took := time.Since(began); !errors.Is(err, ErrUpgrading) || took < 450*time.Millisecond || took > 700*time.Millisecond {
		t.Errorf("queued for 0.3 s, then running: %v after %s, want ErrUpgrading after 0.5 s", err, took)
	}
}
