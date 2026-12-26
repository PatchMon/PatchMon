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
	b := newBodyBudget(100)
	mustAcquire(t, b, "a", 1000)()
	mustAcquire(t, b, "", 100)()
	if b.used != 0 {
		t.Fatalf("%d bytes left over", b.used)
	}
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

func TestMemoryShareFollowsGOMEMLIMIT(t *testing.T) {
	old := debug.SetMemoryLimit(-1)
	defer debug.SetMemoryLimit(old)
	for _, tc := range []struct{ limit, want int64 }{
		{math.MaxInt64, 128 << 20}, {128 << 20, 128 << 20}, {256 << 20, 128 << 20}, {1 << 30, 512 << 20}, {64 << 30, 1 << 30},
	} {
		debug.SetMemoryLimit(tc.limit)
		if got := memoryShare(2, 128<<20, 1<<30); got != tc.want {
			t.Errorf("limit %d: share %d, want %d", tc.limit, got, tc.want)
		}
	}
}
