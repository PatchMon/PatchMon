package handler

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func mustAcquire(t *testing.T, b *bodyBudget, key string, size int64) func() {
	t.Helper()
	release, err := b.acquire(t.Context(), key, size)
	if err != nil {
		t.Fatalf("%q could not take %d: %v", key, size, err)
	}
	return release
}

func waitsFor(b *bodyBudget, key string, size int64) (granted *atomic.Bool, release func()) {
	granted = &atomic.Bool{}
	got := make(chan func(), 1)
	go func() {
		r, err := b.acquire(context.Background(), key, size)
		if err == nil {
			granted.Store(true)
			got <- r
		}
	}()
	synctest.Wait()
	return granted, func() { (<-got)() }
}

func TestBodyBudgetOneContextCannotTakeItAll(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBodyBudget(100)
		a1 := mustAcquire(t, b, "a", 30)
		a2 := mustAcquire(t, b, "a", 20)
		a3, releaseA3 := waitsFor(b, "a", 1)
		if a3.Load() {
			t.Fatal("a context went over half of the budget")
		}
		b1 := mustAcquire(t, b, "b", 50)
		c1, releaseC1 := waitsFor(b, "c", 10)
		if c1.Load() {
			t.Fatal("the process went over its budget")
		}
		b1()
		synctest.Wait()
		if !c1.Load() || a3.Load() {
			t.Fatalf("after b left: c %v, want in; a %v, want waiting for its own share", c1.Load(), a3.Load())
		}
		a1()
		synctest.Wait()
		if !a3.Load() {
			t.Fatal("a did not get its place back")
		}
		a2()
		releaseA3()
		releaseC1()
		if b.used != 0 || len(b.contexts) != 0 || len(b.waiting) != 0 {
			t.Fatalf("left over: %d bytes, %d contexts, %d waiting", b.used, len(b.contexts), len(b.waiting))
		}
	})
}

func TestBodyBudgetOldestFirst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBodyBudget(100)
		a := mustAcquire(t, b, "a", 50)
		bb := mustAcquire(t, b, "b", 30)
		big, releaseBig := waitsFor(b, "c", 50)
		small, releaseSmall := waitsFor(b, "d", 10)
		if big.Load() || small.Load() {
			t.Fatal("a small request overtook an older one that waits for the process")
		}
		a()
		synctest.Wait()
		if !big.Load() || !small.Load() {
			t.Fatalf("after a left: big %v, small %v", big.Load(), small.Load())
		}
		bb()
		releaseBig()
		releaseSmall()
	})
}

func TestBodyBudgetGivesUpInTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBodyBudget(100)
		release := mustAcquire(t, b, "a", 50)
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		start := time.Now()
		if _, err := b.acquire(ctx, "a", 1); !errors.Is(err, errServerBusy) || time.Since(start) != 10*time.Second {
			t.Fatalf("err = %v after %v", err, time.Since(start))
		}
		release()
		release()
		if b.used != 0 || len(b.contexts) != 0 || len(b.waiting) != 0 {
			t.Fatalf("left over: %d bytes, %d contexts, %d waiting", b.used, len(b.contexts), len(b.waiting))
		}
	})
}

func TestBodyBudgetLargerThanTheShare(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBodyBudget(100)
		mustAcquire(t, b, "", 1000)()
		small := mustAcquire(t, b, "a", 10)
		large, releaseLarge := waitsFor(b, "a", 1000)
		if large.Load() {
			t.Fatal("a request over the share came in beside another of its context")
		}
		small()
		synctest.Wait()
		if !large.Load() || b.used != 75 {
			t.Fatalf("a request over the share, alone: in %v, %d used, want 75", large.Load(), b.used)
		}
		other := mustAcquire(t, b, "b", 25)
		second, releaseSecond := waitsFor(b, "a", 1)
		third, releaseThird := waitsFor(b, "c", 60)
		if second.Load() || third.Load() {
			t.Fatal("the budget went over its limit")
		}
		releaseLarge()
		synctest.Wait()
		if !second.Load() || !third.Load() {
			t.Fatalf("after it left: %v, %v", second.Load(), third.Load())
		}
		other()
		releaseSecond()
		releaseThird()
		if b.used != 0 || len(b.contexts) != 0 {
			t.Fatalf("%d bytes left over", b.used)
		}
	})
}

func TestBodyBudgetLimitsHowManyWait(t *testing.T) {
	for key, most := range map[string]int{"a": 100, "": 1000} {
		synctest.Test(t, func(t *testing.T) {
			b := newBodyBudget(100)
			release := mustAcquire(t, b, key, b.share(key))
			ctx, cancel := context.WithCancel(t.Context())
			for range most {
				go func() { _, _ = b.acquire(ctx, key, 1) }()
			}
			synctest.Wait()
			if len(b.waiting) != most {
				t.Errorf("%q: %d wait, want %d", key, len(b.waiting), most)
			}
			start := time.Now()
			if _, err := b.acquire(ctx, key, 1); !errors.Is(err, errServerBusy) || time.Since(start) != 0 {
				t.Errorf("%q: one more waiter: %v after %v", key, err, time.Since(start))
			}
			if key != "" {
				mustAcquire(t, b, "b", 50)()
			}
			cancel()
			synctest.Wait()
			release()
			if b.used != 0 || len(b.contexts) != 0 || len(b.waiting) != 0 {
				t.Errorf("%q: left over: %d bytes, %d contexts, %d waiting", key, b.used, len(b.contexts), len(b.waiting))
			}
		})
	}
}

func TestBodyBudgetUnderLoad(t *testing.T) {
	const limit = 1000
	b := newBodyBudget(limit)
	var total atomic.Int64
	var perContext [4]atomic.Int64
	var wg sync.WaitGroup
	for i := range 200 {
		wg.Go(func() {
			for range 50 {
				k, size := i%len(perContext), rand.Int64N(500)+1
				ctx, cancel := context.WithTimeout(context.Background(), time.Duration(rand.IntN(3))*time.Millisecond)
				release, err := b.acquire(ctx, fmt.Sprint(k), size)
				cancel()
				if err != nil {
					continue
				}
				if total.Add(size) > limit || perContext[k].Add(size) > limit/2 {
					t.Error("over the budget")
				}
				total.Add(-size)
				perContext[k].Add(-size)
				release()
			}
		})
	}
	wg.Wait()
	if b.used != 0 || len(b.contexts) != 0 || len(b.waiting) != 0 {
		t.Fatalf("left over: %d bytes, %d contexts, %d waiting", b.used, len(b.contexts), len(b.waiting))
	}
}

func TestMemoryUnitFollowsGOMEMLIMIT(t *testing.T) {
	old := debug.SetMemoryLimit(-1)
	defer debug.SetMemoryLimit(old)
	for _, tc := range []struct{ limit, want int64 }{
		{math.MaxInt64, 16 << 20}, {128 << 20, 16 << 20}, {256 << 20, 16 << 20}, {1 << 30, 64 << 20}, {64 << 30, 128 << 20},
	} {
		debug.SetMemoryLimit(tc.limit)
		if got := memoryUnit(); got != tc.want {
			t.Errorf("limit %d: unit %d, want %d", tc.limit, got, tc.want)
		}
	}
}

func TestBodyBudgetTheContextThatHoldsLeastGoesFirst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBodyBudget(100)
		a1 := mustAcquire(t, b, "a", 25)
		a2 := mustAcquire(t, b, "a", 25)
		b1 := mustAcquire(t, b, "b", 50)
		a3, releaseA3 := waitsFor(b, "a", 25)
		b2, releaseB2 := waitsFor(b, "b", 25)
		c1, releaseC1 := waitsFor(b, "c", 25)
		c2, releaseC2 := waitsFor(b, "c", 25)
		a1()
		synctest.Wait()
		if a3.Load() || b2.Load() || !c1.Load() || c2.Load() {
			t.Fatalf("after a gave 25 back: a %v, b %v, c %v and %v; want the first of c only", a3.Load(), b2.Load(), c1.Load(), c2.Load())
		}
		a2()
		synctest.Wait()
		if !a3.Load() || c2.Load() {
			t.Fatalf("after a gave everything back: a %v, c %v; want a, which now holds least", a3.Load(), c2.Load())
		}
		b1()
		synctest.Wait()
		if !b2.Load() || !c2.Load() {
			t.Fatalf("after b left: b %v, c %v", b2.Load(), c2.Load())
		}
		releaseA3()
		releaseB2()
		releaseC1()
		releaseC2()
	})
}

func TestBodyBudgetGiveWay(t *testing.T) {
	for _, tc := range []struct {
		name, waiter string
		size         int64
		cut          bool
	}{
		{"nobody waits", "", 0, false},
		{"the same context waits", "a", 10, true},
		{"another context waits for the process", "b", 20, true},
		{"another context waits for its own share", "c", 10, false},
	} {
		synctest.Test(t, func(t *testing.T) {
			b := newBodyBudget(100)
			release := mustAcquire(t, b, "a", 45)
			full := mustAcquire(t, b, "c", 45)
			ctx, cancel := context.WithCancel(t.Context())
			if tc.waiter != "" {
				go func() { _, _ = b.acquire(ctx, tc.waiter, tc.size) }()
			}
			start := time.Now()
			var cutAfter time.Duration
			time.Sleep(time.Second)
			stop := b.giveWay("a", 5*time.Second, func() { cutAfter = time.Since(start) })
			time.Sleep(20 * time.Second)
			if was := stop(); was != tc.cut || tc.cut && cutAfter != 6*time.Second {
				t.Errorf("%s: cut %v after %v, want %v", tc.name, was, cutAfter, tc.cut)
			}
			cancel()
			synctest.Wait()
			release()
			full()
		})
	}
	synctest.Test(t, func(t *testing.T) {
		b := newBodyBudget(100)
		release := mustAcquire(t, b, "a", 50)
		start := time.Now()
		var cut atomic.Int64
		stop := b.giveWay("a", 5*time.Second, func() { cut.Store(int64(time.Since(start))) })
		time.Sleep(6 * time.Second)
		for range 3 {
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			if _, err := b.acquire(ctx, "a", 10); err == nil {
				t.Error("a full context let another request in")
			}
			cancel()
		}
		if cut.Load() != 0 {
			t.Errorf("cut after %v for requests that waited 4 seconds each", time.Duration(cut.Load()))
		}
		waited := time.Since(start)
		ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
		defer cancel()
		_, _ = b.acquire(ctx, "a", 10)
		if late := time.Duration(cut.Load()) - waited; !stop() || late < 5*time.Second || late > 5200*time.Millisecond {
			t.Errorf("cut %v after a request began to wait, want 5 seconds", late)
		}
		release()
	})
	synctest.Test(t, func(t *testing.T) {
		b := newBodyBudget(100)
		release := mustAcquire(t, b, "a", 50)
		stop := b.giveWay("a", 5*time.Second, func() { t.Error("cut after stop") })
		if stop() {
			t.Error("cut before its time")
		}
		waiting, releaseWaiting := waitsFor(b, "a", 10)
		time.Sleep(time.Minute)
		release()
		synctest.Wait()
		if !waiting.Load() {
			t.Error("the waiting request got no place")
		}
		releaseWaiting()
	})
}
