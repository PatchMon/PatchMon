package context

import (
	stdctx "context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
)

func TestUpgradesRunInOrderOfRankAndArrival(t *testing.T) {
	order := make(chan string, 8)
	gate := make(chan struct{})
	q := newUpgradeQueue(1, func(_ stdctx.Context, e *Entry) error { order <- e.Host; <-gate; return nil })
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
	q := newUpgradeQueue(1, func(_ stdctx.Context, e *Entry) error { <-gate; return nil })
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
	c.upgrades.run = func(stdctx.Context, *Entry) error { <-never; return nil }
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
	run := func(stdctx.Context, *Entry) error {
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
