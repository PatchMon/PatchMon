package accountlinktest

import (
	"sync"
	"testing"
	"time"
)

const waitLimit = 30 * time.Second

// Receive takes one value, or fails the test instead of holding up the whole run.
func Receive[T any](t testing.TB, what string, from <-chan T) T {
	t.Helper()
	select {
	case v := <-from:
		return v
	case <-time.After(waitLimit):
		t.Fatalf("timed out: %s", what)
		panic("unreachable")
	}
}

func Wait(t testing.TB, what string, wg *sync.WaitGroup) {
	t.Helper()
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	Receive(t, what, done)
}
