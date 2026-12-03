package commands

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func setStreamTiming(t *testing.T, every, heartbeat, grace time.Duration, maxPending int) {
	t.Helper()
	e, h, g, m := streamFlushEvery, streamHeartbeat, streamCloseGrace, streamMaxPending
	streamFlushEvery, streamHeartbeat, streamCloseGrace, streamMaxPending = every, heartbeat, grace, maxPending
	t.Cleanup(func() { streamFlushEvery, streamHeartbeat, streamCloseGrace, streamMaxPending = e, h, g, m })
}

type recordingSender struct {
	mu     sync.Mutex
	chunks []string
	block  chan struct{}
}

func (r *recordingSender) send(ctx context.Context, chunk string) error {
	if r.block != nil {
		select {
		case <-r.block:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	r.mu.Lock()
	r.chunks = append(r.chunks, chunk)
	r.mu.Unlock()
	return nil
}

func (r *recordingSender) joined() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Join(r.chunks, "")
}

func (r *recordingSender) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.chunks)
}

func TestStreamSinkWriteDoesNotWaitForASlowServer(t *testing.T) {
	setStreamTiming(t, 5*time.Millisecond, time.Hour, 200*time.Millisecond, 4096)
	rec := &recordingSender{block: make(chan struct{})}
	var full strings.Builder
	sink := newChunkStreamSink(rec.send, &full)

	line := strings.Repeat("x", 99) + "\n"
	start := time.Now()
	for range 2000 {
		sink.WriteString(line)
	}
	if took := time.Since(start); took > time.Second {
		t.Fatalf("writing 200 KB took %v while the server was not answering; the package manager would be blocked", took)
	}
	if full.Len() != 2000*len(line) {
		t.Fatalf("full output has %d bytes, want %d", full.Len(), 2000*len(line))
	}
	sink.mu.Lock()
	pending := len(sink.pending)
	sink.mu.Unlock()
	if pending > streamMaxPending {
		t.Fatalf("queued %d bytes, more than the %d byte bound", pending, streamMaxPending)
	}

	close(rec.block)
	sink.Close()
	got := rec.joined()
	if !strings.Contains(got, "bytes of live output were skipped") {
		t.Errorf("live stream does not say output was skipped:\n%.300s", got)
	}
	if !strings.HasSuffix(got, line) {
		t.Errorf("live stream lost the newest output")
	}
}

func TestStreamSinkCloseGivesUpOnAHungServer(t *testing.T) {
	setStreamTiming(t, 5*time.Millisecond, time.Hour, 100*time.Millisecond, 4096)
	rec := &recordingSender{block: make(chan struct{})}
	var full strings.Builder
	sink := newChunkStreamSink(rec.send, &full)
	sink.WriteString("hello\n")
	sink.Flush()
	time.Sleep(20 * time.Millisecond)

	start := time.Now()
	sink.Close()
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("Close waited %v on a hung server", took)
	}
	select {
	case <-sink.exited:
	default:
		t.Fatal("sender goroutine still running after Close")
	}
	sink.Close()
	sink.WriteString("late\n")
	if !strings.HasSuffix(full.String(), "late\n") {
		t.Error("writes after Close must still reach the full output")
	}
}

func TestStreamSinkDeliversOutputInOrder(t *testing.T) {
	setStreamTiming(t, time.Millisecond, time.Hour, time.Second, 1<<20)
	rec := &recordingSender{}
	var full strings.Builder
	sink := newChunkStreamSink(rec.send, &full)
	var want strings.Builder
	for i := range 500 {
		s := strings.Repeat(string(rune('a'+i%26)), 37) + "\n"
		want.WriteString(s)
		sink.WriteString(s)
		if i%50 == 0 {
			time.Sleep(2 * time.Millisecond)
		}
	}
	sink.Close()
	if rec.joined() != want.String() {
		t.Fatal("live chunks do not add up to the output in order")
	}
	if full.String() != want.String() {
		t.Fatal("full output differs from what was written")
	}
}

func TestStreamSinkSendsHeartbeatsWhileSilent(t *testing.T) {
	setStreamTiming(t, 5*time.Millisecond, 30*time.Millisecond, time.Second, 4096)
	rec := &recordingSender{}
	var full strings.Builder
	sink := newChunkStreamSink(rec.send, &full)
	time.Sleep(200 * time.Millisecond)
	sink.Close()
	if n := rec.count(); n < 3 {
		t.Fatalf("got %d heartbeats in 200ms with a 30ms interval", n)
	}
	if rec.joined() != "" {
		t.Fatalf("heartbeats must be empty, got %q", rec.joined())
	}
}

func TestStreamSinkWithoutClientStartsNoGoroutine(t *testing.T) {
	var full strings.Builder
	sink := newStreamSink(nil, "run", &full)
	if sink.exited != nil {
		t.Fatal("a sink with no client started a sender")
	}
	sink.WriteString("a")
	sink.Flush()
	sink.Close()
	if full.String() != "a" {
		t.Fatalf("full = %q", full.String())
	}
}

func TestStreamSinkStopsHeartbeatsOnceTheRunIsStopped(t *testing.T) {
	setStreamTiming(t, 5*time.Millisecond, 20*time.Millisecond, time.Second, 4096)
	rec := &recordingSender{}
	var full strings.Builder
	sink := newChunkStreamSink(rec.send, &full)
	var stopped atomic.Bool
	stopped.Store(true)
	sink.heartbeatWhile(func() bool { return !stopped.Load() })
	time.Sleep(150 * time.Millisecond)
	if n := rec.count(); n != 0 {
		t.Fatalf("sent %d heartbeats for a stopped run", n)
	}
	sink.WriteString("tail\n")
	sink.Close()
	if rec.joined() != "tail\n" {
		t.Fatalf("output after the stop was not sent: %q", rec.joined())
	}
}
