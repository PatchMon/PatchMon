package calendar

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

type slowLayers struct {
	*fakeSource
	hold    time.Duration
	mu      sync.Mutex
	running map[string]int
	peak    map[string]int
	total   int
	peakAll int
}

func (s *slowLayers) ScheduleLayers(ctx context.Context) ([]db.ListPolicyScheduleLayersRow, error) {
	key := hostctx.TenantHostKey(ctx)
	s.mu.Lock()
	s.running[key]++
	s.total++
	s.peak[key] = max(s.peak[key], s.running[key])
	s.peakAll = max(s.peakAll, s.total)
	s.mu.Unlock()
	time.Sleep(s.hold)
	s.mu.Lock()
	s.running[key]--
	s.total--
	s.mu.Unlock()
	return s.fakeSource.ScheduleLayers(ctx)
}

func TestOnRequestExpansionIsGated(t *testing.T) {
	src := &slowLayers{fakeSource: &fakeSource{layers: perHostWindowLayers(10, 2)}, hold: 600 * time.Millisecond,
		running: map[string]int{}, peak: map[string]int{}}
	gate := NewExpansionGate(4, 2)
	q := Query{From: testNow.Add(400 * 24 * time.Hour), To: testNow.Add(401 * 24 * time.Hour), Kinds: []Kind{KindPolicyWindow}, BusyWait: 150 * time.Millisecond}
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok, busy := 0, 0
	for _, host := range []string{"a.example", "b.example", "c.example"} {
		for i := 0; i < 4; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				ctx := hostctx.WithEntry(context.Background(), &hostctx.Entry{Host: host})
				_, err := NewBuilder(src).WithGate(gate).WithBuildGate(NewExpansionGate(100, 100)).WithClock(func() time.Time { return testNow }).Build(ctx, Viewer{Perms: allPerms}, Env{}, q)
				mu.Lock()
				defer mu.Unlock()
				switch {
				case err == nil:
					ok++
				case errors.Is(err, ErrBusy):
					busy++
				default:
					t.Errorf("build: %v", err)
				}
			}()
		}
	}
	wg.Wait()
	if src.peakAll > 4 || gate.MaxRunning() > 4 {
		t.Fatalf("%d expansions ran at once, limit 4", max(src.peakAll, gate.MaxRunning()))
	}
	for host, n := range src.peak {
		if n > 2 {
			t.Errorf("%s ran %d expansions at once, limit 2", host, n)
		}
	}
	if ok != 4 || busy != 8 {
		t.Fatalf("ok=%d busy=%d, want 4 and 8", ok, busy)
	}
	if _, err := NewBuilder(src).WithGate(gate).WithClock(func() time.Time { return testNow }).Build(context.Background(), Viewer{Perms: allPerms}, Env{}, q); err != nil {
		t.Fatalf("a free gate must admit again: %v", err)
	}
}

func TestBuildsAreGatedPerProcess(t *testing.T) {
	src := &slowLayers{fakeSource: &fakeSource{layers: perHostWindowLayers(10, 2)}, hold: 500 * time.Millisecond,
		running: map[string]int{}, peak: map[string]int{}}
	builds := NewExpansionGate(3, 2)
	q := Query{From: testNow, To: testNow.Add(24 * time.Hour), Kinds: []Kind{KindPolicyWindow}, BusyWait: 100 * time.Millisecond}
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok, busy := 0, 0
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx := hostctx.WithEntry(context.Background(), &hostctx.Entry{Host: []string{"a", "b"}[i%2]})
			_, err := NewBuilder(src).WithBuildGate(builds).WithGate(NewExpansionGate(100, 100)).WithClock(func() time.Time { return testNow }).
				Build(ctx, Viewer{Perms: allPerms}, Env{}, q)
			mu.Lock()
			defer mu.Unlock()
			if errors.Is(err, ErrBusy) {
				busy++
			} else if err == nil {
				ok++
			} else {
				t.Errorf("build: %v", err)
			}
		}()
	}
	wg.Wait()
	if builds.MaxRunning() > 3 || src.peakAll > 3 || ok != 3 || busy != 7 {
		t.Fatalf("max running %d (layers %d), ok=%d busy=%d", builds.MaxRunning(), src.peakAll, ok, busy)
	}
}

func TestGateServesContextsRoundRobin(t *testing.T) {
	g := NewExpansionGate(1, 1)
	first, err := g.Acquire(context.Background(), "a", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	order := make(chan string, 4)
	var wg sync.WaitGroup
	start := func(key string) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			release, err := g.Acquire(context.Background(), key, 30*time.Second)
			if err != nil {
				t.Errorf("%s: %v", key, err)
				return
			}
			order <- key
			time.Sleep(20 * time.Millisecond)
			release()
		}()
		time.Sleep(20 * time.Millisecond)
	}
	start("a")
	start("a")
	start("b")
	first()
	wg.Wait()
	close(order)
	var got []string
	for k := range order {
		got = append(got, k)
	}
	if len(got) != 3 || got[0] != "a" || got[1] != "b" || got[2] != "a" {
		t.Fatalf("hand-out order %v, want a b a", got)
	}
}

type slowSource struct {
	*fakeSource
	runHold, layerHold time.Duration
}

func (s *slowSource) PatchRunGroups(context.Context, store.CalendarRange) ([]db.CalendarPatchRunGroupsRow, error) {
	time.Sleep(s.runHold)
	return nil, nil
}

func (s *slowSource) ScheduleLayers(ctx context.Context) ([]db.ListPolicyScheduleLayersRow, error) {
	time.Sleep(s.layerHold)
	return s.fakeSource.ScheduleLayers(ctx)
}

func TestSlowContextsDoNotStarveOthers(t *testing.T) {
	expansions, builds := NewExpansionGate(ExpansionSlots, ExpansionSlotsPerContext), NewExpansionGate(BuildSlots, BuildSlotsPerContext)
	slow := &slowSource{fakeSource: &fakeSource{layers: perHostWindowLayers(10, 2)}, layerHold: 500 * time.Millisecond}
	fast := &slowSource{fakeSource: &fakeSource{}, runHold: 40 * time.Millisecond}
	build := func(src Source, host string, kinds []Kind, wait time.Duration) error {
		ctx := hostctx.WithEntry(context.Background(), &hostctx.Entry{Host: host})
		_, err := NewBuilder(src).WithGate(expansions).WithBuildGate(builds).WithClock(func() time.Time { return testNow }).
			Build(ctx, Viewer{Perms: allPerms}, Env{}, Query{From: testNow, To: testNow.Add(24 * time.Hour), Kinds: kinds, BusyWait: wait})
		return err
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for _, host := range []string{"slow-a", "slow-b", "slow-c"} {
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for {
					select {
					case <-stop:
						return
					default:
					}
					_ = build(slow, host, []Kind{KindPolicyWindow}, 3*time.Second)
				}
			}()
		}
	}
	time.Sleep(600 * time.Millisecond)
	var mu sync.Mutex
	ok, busy := 0, 0
	var others sync.WaitGroup
	for i := 0; i < 30; i++ {
		others.Add(1)
		go func() {
			defer others.Done()
			time.Sleep(time.Duration(i) * 50 * time.Millisecond)
			err := build(fast, fmt.Sprintf("other-%d", i%5), []Kind{KindPatchRun}, time.Second)
			mu.Lock()
			defer mu.Unlock()
			if errors.Is(err, ErrBusy) {
				busy++
			} else if err == nil {
				ok++
			}
		}()
	}
	others.Wait()
	close(stop)
	wg.Wait()
	if busy != 0 || ok != 30 {
		t.Fatalf("other contexts: ok=%d busy=%d while three contexts expand on request", ok, busy)
	}
}

func TestExpansionAdmissionRefusesBeforeExpanding(t *testing.T) {
	src := &slowLayers{fakeSource: &fakeSource{layers: perHostWindowLayers(4, 2)}, running: map[string]int{}, peak: map[string]int{}}
	q := Query{From: testNow, To: testNow.Add(24 * time.Hour), Kinds: []Kind{KindPolicyWindow, KindPatchRun}}
	_, err := NewBuilder(src).WithExpansionAdmission(func(context.Context) error { return ErrBusy }).WithClock(func() time.Time { return testNow }).
		Build(context.Background(), Viewer{Perms: allPerms}, Env{}, q)
	if !errors.Is(err, ErrBusy) || src.peakAll != 0 {
		t.Fatalf("err=%v expansions=%d", err, src.peakAll)
	}
	q.Kinds = []Kind{KindPatchRun}
	if _, err := NewBuilder(src).WithExpansionAdmission(func(context.Context) error { return ErrBusy }).WithClock(func() time.Time { return testNow }).
		Build(context.Background(), Viewer{Perms: allPerms}, Env{}, q); err != nil {
		t.Fatalf("a read that needs no expansion is not counted: %v", err)
	}
}
