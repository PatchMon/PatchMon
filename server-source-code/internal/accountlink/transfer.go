package accountlink

import (
	"context"
	"errors"
	"sync"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
)

const (
	// TransferLimit is how long one upload or download may take.
	TransferLimit = 120 * time.Second

	transferIdle      = 20 * time.Second
	transfersPerHost  = 2
	transfersPerPod   = 20
	transferBusyPause = 10 * time.Second
	transferMargin    = 3 * time.Minute
)

// ErrTransferTimeout means the browser or the portal stopped sending, or the transfer took too long.
var ErrTransferTimeout = errors.New("account link: the transfer took too long")

type transferSlots struct {
	mu    sync.Mutex
	total int
	hosts map[string]int
}

func (s *transferSlots) take(host string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.total >= transfersPerPod || s.hosts[host] >= transfersPerHost {
		return false
	}
	if s.hosts == nil {
		s.hosts = map[string]int{}
	}
	s.total++
	s.hosts[host]++
	return true
}

func (s *transferSlots) give(host string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.total--
	if s.hosts[host]--; s.hosts[host] <= 0 {
		delete(s.hosts, host)
	}
}

// Transfer is one upload or download holding a slot. Its slot comes back at the latest when it has been silent for transferIdle or
// has run for TransferLimit, even if the goroutine using it is stuck.
type Transfer struct {
	ctx       context.Context
	cancel    context.CancelFunc
	interrupt func()
	give      func()
	idleFor   time.Duration

	mu       sync.Mutex
	idle     *time.Timer
	whole    *time.Timer
	sent     bool
	ended    bool
	timedOut bool
}

// BeginTransfer takes a slot or refuses at once. interrupt must unblock the browser's side of the connection.
func (s *Service) BeginTransfer(ctx context.Context, interrupt func()) (*Transfer, error) {
	host := hostctx.TenantHostKey(ctx)
	if !s.slots.take(host) {
		return nil, &APIError{Code: codeTemporarilyUnavail, RetryAfter: transferBusyPause}
	}
	t := &Transfer{interrupt: interrupt, idleFor: s.transferIdle, give: sync.OnceFunc(func() { s.slots.give(host) })}
	t.ctx, t.cancel = context.WithTimeout(ctx, s.transferLimit)
	t.mu.Lock()
	defer t.mu.Unlock()
	t.idle = time.AfterFunc(s.transferIdle, func() { t.expire(false) })
	t.whole = time.AfterFunc(s.transferLimit, func() { t.expire(true) })
	return t, nil
}

func (t *Transfer) expire(whole bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.ended {
		return
	}
	t.give()
	if t.sent && !whole {
		return
	}
	t.timedOut = true
	t.cancel()
	t.interrupt()
}

// Progress notes that bytes moved.
func (t *Transfer) Progress() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.ended && !t.timedOut {
		t.idle.Reset(t.idleFor)
	}
}

// allSent notes that the whole upload has left. From here silence only gives the slot back: the portal's answer is still worth waiting for.
func (t *Transfer) allSent() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.sent = true
}

func (t *Transfer) uploaded() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.sent
}

func (t *Transfer) stopReading() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.ended {
		t.interrupt()
	}
}

func (t *Transfer) TimedOut() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.timedOut
}

// End gives the slot back. It must run whatever happens, so callers defer it.
func (t *Transfer) End() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.ended = true
	t.idle.Stop()
	t.whole.Stop()
	t.cancel()
	t.give()
}
