package calendar

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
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
