package commands

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"patchmon-agent/internal/client"
	"patchmon-agent/internal/logutil"
)

// Live output settings. A run's full output is kept separately and sent whole
// with its final stage, so live chunks may be dropped without losing anything.
var (
	streamFlushEvery  = 250 * time.Millisecond
	streamFlushBytes  = 1024
	streamMaxPending  = 256 << 10
	streamHeartbeat   = 2 * time.Minute
	streamSendTimeout = 30 * time.Second
	streamCloseGrace  = 5 * time.Second
)

type chunkSender func(ctx context.Context, chunk string) error

// streamSink collects a patch run's output and streams it to the server as
// stage="progress" chunks from its own goroutine, so Write never waits on the
// network. While the server is slow, chunks coalesce up to streamMaxPending
// and the oldest bytes are dropped beyond that. When the run is silent an
// empty chunk is sent every streamHeartbeat so the server sees the agent is
// still working. Close must be called once the run ends.
type streamSink struct {
	send     chunkSender
	activity func()
	alive    atomic.Pointer[func() bool]

	mu      sync.Mutex
	full    *strings.Builder
	pending []byte
	dropped int
	closed  bool

	kick       chan struct{}
	stop       chan struct{}
	exited     chan struct{}
	sendCtx    context.Context
	sendCancel context.CancelFunc
	closeOnce  sync.Once
}

func newStreamSink(httpClient *client.Client, patchRunID string, full *strings.Builder) *streamSink {
	if httpClient == nil {
		return newChunkStreamSink(nil, full)
	}
	return newChunkStreamSink(func(ctx context.Context, chunk string) error {
		err := httpClient.SendPatchOutput(ctx, patchRunID, "progress", chunk, "")
		if err != nil {
			logger.WithError(err).WithField("patch_run_id", logutil.Sanitize(patchRunID)).Debug("Failed to send patch progress chunk")
		}
		return err
	}, full)
}

func newChunkStreamSink(send chunkSender, full *strings.Builder) *streamSink {
	s := &streamSink{send: send, full: full}
	if send == nil {
		return s
	}
	s.kick = make(chan struct{}, 1)
	s.stop = make(chan struct{})
	s.exited = make(chan struct{})
	s.sendCtx, s.sendCancel = context.WithCancel(context.Background())
	go s.run()
	return s
}

// Write records p in the full output and queues it for the live stream. It never blocks on the server.
func (s *streamSink) Write(p []byte) (int, error) {
	s.mu.Lock()
	s.full.Write(p)
	nudge := false
	if s.send != nil && !s.closed {
		s.pending = append(s.pending, p...)
		if over := len(s.pending) - streamMaxPending; over > 0 {
			cut := over
			if i := bytes.IndexByte(s.pending[cut:], '\n'); i >= 0 {
				cut += i + 1
			}
			s.dropped += cut
			s.pending = append(s.pending[:0], s.pending[cut:]...)
		}
		nudge = len(s.pending) >= streamFlushBytes
	}
	s.mu.Unlock()
	if s.activity != nil {
		s.activity()
	}
	if nudge {
		s.Flush()
	}
	return len(p), nil
}

// WriteString is a convenience wrapper for appending a string.
func (s *streamSink) WriteString(str string) {
	_, _ = s.Write([]byte(str))
}

// Flush asks the sender to send what is queued now. It does not wait for the send.
func (s *streamSink) Flush() {
	if s.kick == nil {
		return
	}
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

// Close stops the sender after a last best-effort send. It waits at most
// streamCloseGrace for a slow server before abandoning the send, and returns
// only once the sender goroutine has exited.
func (s *streamSink) Close() {
	if s.send == nil {
		return
	}
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		s.mu.Unlock()
		close(s.stop)
		timer := time.NewTimer(streamCloseGrace)
		defer timer.Stop()
		select {
		case <-s.exited:
		case <-timer.C:
			s.sendCancel()
			<-s.exited
		}
		s.sendCancel()
	})
}

// heartbeatWhile limits heartbeats to while alive reports true.
func (s *streamSink) heartbeatWhile(alive func() bool) { s.alive.Store(&alive) }

func (s *streamSink) running() bool {
	f := s.alive.Load()
	return f == nil || (*f)()
}

func (s *streamSink) take() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.pending) == 0 && s.dropped == 0 {
		return ""
	}
	var b strings.Builder
	if s.dropped > 0 {
		fmt.Fprintf(&b, "\n[patchmon] %d bytes of live output were skipped while the server was slow to accept them; the full output is sent when the run ends\n", s.dropped)
		s.dropped = 0
	}
	b.Write(s.pending)
	s.pending = s.pending[:0]
	return b.String()
}

func (s *streamSink) post(chunk string) {
	ctx, cancel := context.WithTimeout(s.sendCtx, streamSendTimeout)
	defer cancel()
	_ = s.send(ctx, chunk)
}

func (s *streamSink) finish() {
	if chunk := s.take(); chunk != "" {
		s.post(chunk)
	}
}

func (s *streamSink) run() {
	defer close(s.exited)
	ticker := time.NewTicker(streamFlushEvery)
	defer ticker.Stop()
	lastSent := time.Now()
	for {
		select {
		case <-s.stop:
			s.finish()
			return
		case <-s.kick:
		case <-ticker.C:
		}
		select {
		case <-s.stop:
			s.finish()
			return
		default:
		}
		chunk := s.take()
		if chunk == "" && (time.Since(lastSent) < streamHeartbeat || !s.running()) {
			continue
		}
		s.post(chunk)
		lastSent = time.Now()
	}
}
