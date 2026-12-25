package vulnscan

import (
	"io"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sirupsen/logrus"
)

func testScanner() *Scanner {
	logger := logrus.New()
	logger.SetOutput(io.Discard)
	return &Scanner{Logger: logger}
}

func TestWatchVulnCapabilityReconnectsOnPolicyChange(t *testing.T) {
	var capable atomic.Bool
	capable.Store(true)
	closed := make(chan struct{})
	done := make(chan struct{})
	defer close(done)
	go testScanner().WatchCapability(true, 10*time.Millisecond, capable.Load, func() { close(closed) }, done)

	select {
	case <-closed:
		t.Fatal("closed the connection while the policy was unchanged")
	case <-time.After(100 * time.Millisecond):
	}
	capable.Store(false)
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("a policy change did not close the connection")
	}
}

func TestWatchVulnCapabilityIgnoresOneDisagreeingRead(t *testing.T) {
	reads := make(chan bool, 16)
	for _, v := range []bool{true, false, true, false, true, true, true, true} {
		reads <- v
	}
	closed := make(chan struct{})
	done := make(chan struct{})
	defer close(done)
	go testScanner().WatchCapability(true, 5*time.Millisecond, func() bool {
		select {
		case v := <-reads:
			return v
		default:
			return true
		}
	}, func() { close(closed) }, done)
	select {
	case <-closed:
		t.Fatal("a single disagreeing read closed a healthy connection")
	case <-time.After(300 * time.Millisecond):
	}
}

func TestWatchVulnCapabilityStopsWithTheConnection(t *testing.T) {
	done := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		testScanner().WatchCapability(false, 10*time.Millisecond, func() bool { return false }, func() { t.Error("closed a connection that had already ended") }, done)
		close(finished)
	}()
	close(done)
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("watcher outlived its connection")
	}
}
