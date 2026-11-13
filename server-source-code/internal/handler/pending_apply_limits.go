package handler

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"os"
	"sync"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/redis/go-redis/v9"
)

// Limits on applying pending config: a host waits in at most one queued task (applyMarkTTL), a host whose
// send timed out is not sent to again for applyBackoff, and a context applies at most contextSendCap hosts at once.
const (
	applyMarkTTL     = 15 * time.Minute
	applyBackoff     = 10 * time.Minute
	maxContextSends  = 8
	taskApplyWorkers = 2
)

// contextSendCap leaves two of the context's pool connections free for other requests.
func contextSendCap(ctx context.Context) int {
	if n := hostctx.DBFromContext(ctx).MaxConns(); n > 0 {
		return max(1, min(maxContextSends, n-2))
	}
	return maxContextSends
}

// taskApplyBudget bounds how long one queued apply task starts sends; the rest wait for the agent's next check-in.
var taskApplyBudget = 60 * time.Second

func applyMarkKey(ctx context.Context, hostID string) string {
	return "pending-apply:" + hostctx.TenantHostKey(ctx) + ":" + hostID
}

func applyBackoffKey(ctx context.Context, hostID string) string {
	return "pending-apply-timeout:" + hostctx.TenantHostKey(ctx) + ":" + hostID
}

// claimApplyMarks marks each host as waiting in a queued task and returns those not already marked, plus how
// many were. Without Redis every host is returned.
func claimApplyMarks(ctx context.Context, hostIDs []string) ([]string, int) {
	rdb := hostctx.RedisFromContext(ctx)
	if rdb == nil || len(hostIDs) == 0 {
		return hostIDs, 0
	}
	pipe := rdb.Pipeline()
	cmds := make([]*redis.BoolCmd, len(hostIDs))
	for i, id := range hostIDs {
		cmds[i] = pipe.SetNX(ctx, applyMarkKey(ctx, id), "1", applyMarkTTL)
	}
	if _, err := pipe.Exec(ctx); err != nil {
		slog.Warn("pending apply: could not mark hosts as queued", "hosts", len(hostIDs), "error", err)
	}
	claimed := make([]string, 0, len(hostIDs))
	already := 0
	for i, id := range hostIDs {
		if cmds[i].Err() != nil || cmds[i].Val() {
			claimed = append(claimed, id)
			continue
		}
		already++
	}
	return claimed, already
}

func releaseApplyMarks(ctx context.Context, hostIDs ...string) {
	rdb := hostctx.RedisFromContext(ctx)
	if rdb == nil || len(hostIDs) == 0 {
		return
	}
	keys := make([]string, len(hostIDs))
	for i, id := range hostIDs {
		keys[i] = applyMarkKey(ctx, id)
	}
	if err := rdb.Del(context.WithoutCancel(ctx), keys...).Err(); err != nil {
		slog.Warn("pending apply: could not clear queued marks", "hosts", len(hostIDs), "error", err)
	}
}

func sendBackedOff(ctx context.Context, hostID string) bool {
	rdb := hostctx.RedisFromContext(ctx)
	if rdb == nil {
		return false
	}
	n, err := rdb.Exists(ctx, applyBackoffKey(ctx, hostID)).Result()
	return err == nil && n > 0
}

func noteSendTimeout(ctx context.Context, hostID string, err error) {
	var ne net.Error
	if !errors.Is(err, agentregistry.ErrSendTimeout) && !errors.Is(err, os.ErrDeadlineExceeded) && (!errors.As(err, &ne) || !ne.Timeout()) {
		return
	}
	rdb := hostctx.RedisFromContext(ctx)
	if rdb == nil {
		return
	}
	if err := rdb.Set(context.WithoutCancel(ctx), applyBackoffKey(ctx, hostID), "1", applyBackoff).Err(); err != nil {
		slog.Warn("pending apply: could not record a send timeout", "host_id", hostID, "error", err)
	}
}

// contextSends caps concurrent applies per context in this process; an entry lives while it is held or awaited.
var contextSends = struct {
	sync.Mutex
	m map[string]*sendSlots
}{m: map[string]*sendSlots{}}

type sendSlots struct {
	ch   chan struct{}
	refs int
}

// acquireSendSlot waits for one of the context's apply slots until ctx ends or, when set, until.
func acquireSendSlot(ctx context.Context, until time.Time) (func(), bool) {
	if !until.IsZero() && !time.Now().Before(until) {
		return nil, false
	}
	key := hostctx.TenantHostKey(ctx)
	contextSends.Lock()
	s := contextSends.m[key]
	if s == nil {
		s = &sendSlots{ch: make(chan struct{}, contextSendCap(ctx))}
		contextSends.m[key] = s
	}
	s.refs++
	contextSends.Unlock()
	drop := func() {
		contextSends.Lock()
		if s.refs--; s.refs == 0 {
			delete(contextSends.m, key)
		}
		contextSends.Unlock()
	}
	var expire <-chan time.Time
	if !until.IsZero() {
		t := time.NewTimer(time.Until(until))
		defer t.Stop()
		expire = t.C
	}
	select {
	case s.ch <- struct{}{}:
		return func() { <-s.ch; drop() }, true
	case <-ctx.Done():
	case <-expire:
	}
	drop()
	return nil, false
}

func contextSendsHeld() int {
	contextSends.Lock()
	defer contextSends.Unlock()
	return len(contextSends.m)
}
