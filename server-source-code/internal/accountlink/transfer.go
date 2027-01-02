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
	transferLeast     = 64 << 10
	transfersPerHost  = 2
	transfersPerPod   = 20
	transferBusyPause = 10 * time.Second
	transferMargin    = 3 * time.Minute
)

// ErrTransferTimeout means the browser or the portal stopped sending, or the transfer took too long.
var ErrTransferTimeout = errors.New("account link: the transfer took too long")

// ErrTransferInProgress means this user already has a file going up or down.
var ErrTransferInProgress = errors.New("account link: this user already has a transfer")

var errNoTransferSlot = errors.New("account link: no transfer slot is free")

type transferSlots struct {
	mu    sync.Mutex
	total int
	hosts map[string]int
	users map[string]bool
}

func (s *transferSlots) take(host, userID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	user := host + "|" + userID
	if s.users[user] {
		return ErrTransferInProgress
	}
	if s.total >= transfersPerPod || s.hosts[host] >= transfersPerHost {
		return errNoTransferSlot
	}
	if s.hosts == nil {
		s.hosts, s.users = map[string]int{}, map[string]bool{}
	}
	s.total++
	s.hosts[host]++
	s.users[user] = true
	return nil
}

func (s *transferSlots) give(host, userID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.total--
	delete(s.users, host+"|"+userID)
	if s.hosts[host]--; s.hosts[host] <= 0 {
		delete(s.hosts, host)
	}
}

// Transfer is one upload or download holding a slot. Its slot comes back at the latest when fewer than transferLeast bytes moved in
// transferIdle or it has run for TransferLimit, even if the goroutine using it is stuck.
type Transfer struct {
	ctx       context.Context
	cancel    context.CancelFunc
	interrupt func()
	give      func()
	idleFor   time.Duration

	mu       sync.Mutex
	idle     *time.Timer
	whole    *time.Timer
	moved    int
	sent     bool
	ended    bool
	timedOut bool
}

// BeginTransfer takes a slot or refuses at once. interrupt must unblock the browser's side of the connection.
func (s *Service) BeginTransfer(ctx context.Context, userID string, interrupt func()) (*Transfer, error) {
	host := hostctx.TenantHostKey(ctx)
	switch err := s.slots.take(host, userID); {
	case errors.Is(err, ErrTransferInProgress):
		return nil, err
	case err != nil:
		return nil, &APIError{Code: codeTemporarilyUnavail, RetryAfter: transferBusyPause}
	}
	t := &Transfer{interrupt: interrupt, idleFor: s.transferIdle, give: sync.OnceFunc(func() { s.slots.give(host, userID) })}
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

// Progress notes that n bytes moved.
func (t *Transfer) Progress(n int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.moved += n; t.moved >= transferLeast && !t.ended && !t.timedOut {
		t.moved = 0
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
