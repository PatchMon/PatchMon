package commands

import (
	"testing"
	"time"
)

func TestWSBackoffCeilingStopsAtTheDocumentedMaximum(t *testing.T) {
	want := []time.Duration{1, 2, 4, 8, 16, 30, 30, 30}
	c := wsBackoffBase
	for i, w := range want {
		if c != w*time.Second {
			t.Fatalf("attempt %d: ceiling %v, want %v", i, c, w*time.Second)
		}
		c = nextWSBackoff(c)
	}
}

func TestWSReconnectDelayIsSpreadAndBounded(t *testing.T) {
	for _, ceiling := range []time.Duration{time.Second, 30 * time.Second, time.Minute} {
		lo, hi := time.Duration(1<<62), time.Duration(0)
		for range 2000 {
			d := wsReconnectDelay(ceiling)
			lo, hi = min(lo, d), max(hi, d)
		}
		limit := min(ceiling, wsBackoffMax)
		if lo < wsBackoffFloor || hi > limit {
			t.Errorf("ceiling %v: delays ranged %v..%v, want within %v..%v", ceiling, lo, hi, wsBackoffFloor, limit)
		}
		if hi-lo < limit/2 {
			t.Errorf("ceiling %v: delays only spread over %v..%v; agents would redial together", ceiling, lo, hi)
		}
	}
}
