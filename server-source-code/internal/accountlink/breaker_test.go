package accountlink

import (
	"fmt"
	"testing"
	"time"
)

func testBreakers(count int) (*breakers, func(time.Duration)) {
	now := time.Unix(1_800_000_000, 0)
	b := newBreakers(func() int { return count })
	b.now = func() time.Time { return now }
	return b, func(d time.Duration) { now = now.Add(d) }
}

func fail(b *breakers, host string, o outcome, times int) {
	for range times {
		b.done(host, true, o)
	}
}

func TestOneContextNeverStopsTheOthers(t *testing.T) {
	b, _ := testBreakers(50)
	fail(b, "a", outcomeFailed, 4)
	if !b.allow("a", true) {
		t.Fatal("open after four failures")
	}
	b.done("a", true, outcomeFailed)
	if b.allow("a", true) {
		t.Error("a's own breaker did not open")
	}
	fail(b, "a", outcomeFailed, 100)
	fail(b, "b", outcomeFailed, 100)
	if !b.allow("c", true) || !b.allow("", false) {
		t.Error("two failing contexts stopped the region")
	}
}

func TestThreeContextsOpenTheSharedBreaker(t *testing.T) {
	b, pass := testBreakers(50)
	for _, h := range []string{"a", "b", "c", "a", "b"} {
		b.done(h, true, outcomeFailed)
	}
	if b.allow("d", true) || b.allow("", false) {
		t.Fatal("the shared breaker did not open")
	}
	pass(breakerPause)
	if !b.allow("d", true) || b.allow("e", true) {
		t.Fatal("want exactly one probe after the pause")
	}
	b.done("d", true, outcomeFailed)
	if b.allow("e", true) {
		t.Fatal("a failed probe must close the door again")
	}
	pass(breakerPause)
	if !b.allow("d", true) {
		t.Fatal("no second probe")
	}
	b.done("d", true, outcomeIgnored)
	if !b.allow("e", true) {
		t.Fatal("a cancelled probe kept its place")
	}
	b.done("e", true, outcomeAnswered)
	if !b.allow("d", true) || !b.allow("f", true) {
		t.Error("an answer did not reset the shared breaker")
	}
}

func TestSharedBreakerCountsFailuresInARowAndNoServerErrors(t *testing.T) {
	b, _ := testBreakers(50)
	for i := range 60 {
		b.done(fmt.Sprint("h", i), true, outcomeServerError)
	}
	for i := range 20 {
		b.done(fmt.Sprint("t", i), true, outcomeFailed)
		if i%4 == 3 {
			b.done("ok", true, outcomeAnswered)
		}
	}
	if !b.allow("z", true) {
		t.Error("the shared breaker opened")
	}
}

func TestTheOnlyContextOpensTheSharedBreaker(t *testing.T) {
	b, _ := testBreakers(1)
	fail(b, "a", outcomeFailed, 5)
	if b.allow("", false) {
		t.Error("not open")
	}
}

func TestBreakerMemoryIsBounded(t *testing.T) {
	b, pass := testBreakers(50)
	for i := range 1000 {
		b.done(fmt.Sprint("h", i), true, outcomeFailed)
	}
	if len(b.failing) > breakerContexts {
		t.Errorf("failing = %d", len(b.failing))
	}
	pass(breakerIdle + time.Second)
	b.done("last", true, outcomeFailed)
	if len(b.contexts) != 1 {
		t.Errorf("contexts = %d", len(b.contexts))
	}
	b.done("last", true, outcomeAnswered)
	if len(b.contexts) != 0 {
		t.Errorf("a healthy context is remembered")
	}
}
