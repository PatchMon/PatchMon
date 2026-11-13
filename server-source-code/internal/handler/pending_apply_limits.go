package handler

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"os"
	"runtime/debug"
	"strconv"
	"sync"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

// Limits on applying pending config: a host waits in at most one queued task (applyMarkTTL), a host whose
// send timed out is not sent to again for applyBackoff, a context applies at most sendCap hosts at once and
// runs at most maxContextApplyTasks queued tasks at once.
const (
	applyMarkTTL         = 15 * time.Minute
	applyBackoff         = 10 * time.Minute
	maxContextSends      = 8
	taskApplyWorkers     = 2
	maxContextApplyTasks = 2
	maxApplyTaskWaits    = 40
)

// The "none awaiting" marker lets a check-in skip its database check; it only ever means no host was waiting.
const (
	noneAwaitingTTL        = 2 * time.Minute
	awaitingSweepGap       = time.Minute
	checkinDeliveryTimeout = 30 * time.Second
)

var (
	// taskApplyBudget bounds how long one queued apply task starts sends; the rest wait for the agent's next check-in.
	taskApplyBudget = 60 * time.Second
	taskSlotWait    = time.Second
	taskTurnWait    = 15 * time.Second
)

// WithDefaultRedis pins the pending apply coordination keys to the server's Redis, so requests and tasks
// that resolve Redis differently still share them; the keys carry the context.
func (h *HostsHandler) WithDefaultRedis(rdb *redis.Client) *HostsHandler {
	h.rdb = rdb
	return h
}

func (h *HostsHandler) applyRedis(ctx context.Context) *redis.Client {
	if h.rdb != nil {
		return h.rdb
	}
	return hostctx.RedisFromContext(ctx)
}

// sendCap leaves two of the request's pool connections free for other requests.
func (h *HostsHandler) sendCap(ctx context.Context) int {
	d := hostctx.DBFromContext(ctx)
	if d == nil && h.db != nil {
		d = h.db.DB(ctx)
	}
	if n := d.MaxConns(); n > 0 {
		return max(1, min(maxContextSends, n-2))
	}
	return maxContextSends
}

func applyMarkKey(ctx context.Context, hostID string) string {
	return queue.PendingApplyMarkKey(hostctx.TenantHostKey(ctx), hostID)
}

func applyBackoffKey(ctx context.Context, hostID string) string {
	return "pending-apply-timeout:" + hostctx.TenantHostKey(ctx) + ":" + hostID
}

func applyTasksKey(ctx context.Context) string {
	return "pending-apply-tasks:" + hostctx.TenantHostKey(ctx)
}

// claimApplyMarks marks each host as waiting in a queued task and splits them into newly marked and already
// marked. Without Redis every host is newly marked.
func (h *HostsHandler) claimApplyMarks(ctx context.Context, hostIDs []string) ([]string, []string) {
	rdb := h.applyRedis(ctx)
	if rdb == nil || len(hostIDs) == 0 {
		return hostIDs, nil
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
	var already []string
	for i, id := range hostIDs {
		if cmds[i].Err() != nil || cmds[i].Val() {
			claimed = append(claimed, id)
			continue
		}
		already = append(already, id)
	}
	return claimed, already
}

func (h *HostsHandler) releaseApplyMarks(ctx context.Context, hostIDs ...string) {
	rdb := h.applyRedis(ctx)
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

func (h *HostsHandler) sendBackedOff(ctx context.Context, hostID string) bool {
	rdb := h.applyRedis(ctx)
	if rdb == nil {
		return false
	}
	n, err := rdb.Exists(ctx, applyBackoffKey(ctx, hostID)).Result()
	return err == nil && n > 0
}

func (h *HostsHandler) noteSendTimeout(ctx context.Context, hostID string, err error) {
	var ne net.Error
	if !errors.Is(err, agentregistry.ErrSendTimeout) && !errors.Is(err, os.ErrDeadlineExceeded) && (!errors.As(err, &ne) || !ne.Timeout()) {
		return
	}
	rdb := h.applyRedis(ctx)
	if rdb == nil {
		return
	}
	if err := rdb.Set(context.WithoutCancel(ctx), applyBackoffKey(ctx, hostID), "1", applyBackoff).Err(); err != nil {
		slog.Warn("pending apply: could not record a send timeout", "host_id", hostID, "error", err)
	}
}

func awaitingGenKey(ctx context.Context) string {
	return "pending-apply-awaiting-gen:" + hostctx.TenantHostKey(ctx)
}

func noneAwaitingKey(ctx context.Context) string {
	return "pending-apply-none-awaiting:" + hostctx.TenantHostKey(ctx)
}

func awaitingSweepKey(ctx context.Context) string {
	return "pending-apply-awaiting-sweep:" + hostctx.TenantHostKey(ctx)
}

// noteAwaitingCheckIn runs after a host may have been left waiting for its next check-in (after the write
// commits): it bumps the generation and drops the "none awaiting" marker.
func (h *HostsHandler) noteAwaitingCheckIn(ctx context.Context) {
	rdb := h.applyRedis(ctx)
	if rdb == nil {
		return
	}
	bg := context.WithoutCancel(ctx)
	pipe := rdb.TxPipeline()
	pipe.Incr(bg, awaitingGenKey(ctx))
	pipe.Del(bg, noneAwaitingKey(ctx))
	if _, err := pipe.Exec(bg); err != nil {
		slog.Warn("pending apply: could not note a host waiting for check-in", "error", err)
	}
}

// noneAwaitingCheckIn is true only while the marker holds the current generation, so a generation bumped
// without its marker deleted still sends the check-in to the database.
func (h *HostsHandler) noneAwaitingCheckIn(ctx context.Context) bool {
	rdb := h.applyRedis(ctx)
	if rdb == nil {
		return false
	}
	vals, err := rdb.MGet(ctx, noneAwaitingKey(ctx), awaitingGenKey(ctx)).Result()
	if err != nil || len(vals) != 2 {
		return false
	}
	marker, ok := vals[0].(string)
	if !ok {
		return false
	}
	gen, _ := vals[1].(string)
	if gen == "" {
		gen = "0"
	}
	return marker == gen
}

// setNoneAwaiting stores the generation in the marker, only if no host was noted waiting since the sweep read it.
var setNoneAwaiting = redis.NewScript(`
local g = redis.call('GET', KEYS[1]) or '0'
if g ~= ARGV[1] then return 0 end
redis.call('SET', KEYS[2], g, 'PX', ARGV[2])
return 1`)

// sweepAwaitingCheckIn sets the marker, at most once a minute per context, when no host is waiting.
func (h *HostsHandler) sweepAwaitingCheckIn(ctx context.Context) {
	rdb := h.applyRedis(ctx)
	if rdb == nil {
		return
	}
	if ok, err := rdb.SetNX(ctx, awaitingSweepKey(ctx), "1", awaitingSweepGap).Result(); err != nil || !ok {
		return
	}
	gen, err := rdb.Get(ctx, awaitingGenKey(ctx)).Result()
	switch {
	case errors.Is(err, redis.Nil):
		gen = "0"
	case err != nil:
		return
	}
	if waiting, err := h.pendingConfig.AnyNeedsDelivery(ctx); err != nil || waiting {
		return
	}
	if err := setNoneAwaiting.Run(ctx, rdb, []string{awaitingGenKey(ctx), noneAwaitingKey(ctx)}, gen, noneAwaitingTTL.Milliseconds()).Err(); err != nil {
		slog.Warn("pending apply: could not record that no host is waiting", "error", err)
	}
}

// claimTaskTurn holds one of the context's queued-task turns; each turn expires on its own if its holder dies.
var claimTaskTurn = redis.NewScript(`
redis.call('ZREMRANGEBYSCORE', KEYS[1], '-inf', ARGV[1])
if redis.call('ZCARD', KEYS[1]) >= tonumber(ARGV[2]) then return 0 end
redis.call('ZADD', KEYS[1], ARGV[3], ARGV[4])
redis.call('PEXPIRE', KEYS[1], ARGV[5])
return 1`)

// taskTurn holds a turn to run a queued apply task in this context, or reports that the context's turns are taken.
func (h *HostsHandler) taskTurn(ctx context.Context) (func(), bool) {
	rdb := h.applyRedis(ctx)
	if rdb == nil {
		return func() {}, true
	}
	hold := taskApplyBudget + 2*applySendTimeout + 30*time.Second
	now := time.Now()
	token := uuid.NewString()
	key := applyTasksKey(ctx)
	n, err := claimTaskTurn.Run(ctx, rdb, []string{key}, strconv.FormatInt(now.UnixMilli(), 10), maxContextApplyTasks,
		strconv.FormatInt(now.Add(hold).UnixMilli(), 10), token, hold.Milliseconds()).Int()
	if err != nil {
		slog.Warn("pending apply: could not take a task turn", "error", err)
		return func() {}, true
	}
	if n == 0 {
		return nil, false
	}
	return func() {
		if err := rdb.ZRem(context.WithoutCancel(ctx), key, token).Err(); err != nil {
			slog.Warn("pending apply: could not give back a task turn", "error", err)
		}
	}, true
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

// tryAcquireSendSlot takes one of the context's apply slots only if one is free now.
func (h *HostsHandler) tryAcquireSendSlot(ctx context.Context) (func(), bool) {
	s, drop := h.sendSlotsFor(ctx)
	select {
	case s.ch <- struct{}{}:
		return func() { <-s.ch; drop() }, true
	default:
	}
	drop()
	return nil, false
}

// acquireSendSlot waits for one of the context's apply slots until ctx ends or, when set, until.
func (h *HostsHandler) acquireSendSlot(ctx context.Context, until time.Time) (func(), bool) {
	if !until.IsZero() && !time.Now().Before(until) {
		return nil, false
	}
	s, drop := h.sendSlotsFor(ctx)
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

func (h *HostsHandler) sendSlotsFor(ctx context.Context) (*sendSlots, func()) {
	key := hostctx.TenantHostKey(ctx)
	contextSends.Lock()
	s := contextSends.m[key]
	if s == nil {
		s = &sendSlots{ch: make(chan struct{}, h.sendCap(ctx))}
		contextSends.m[key] = s
	}
	s.refs++
	contextSends.Unlock()
	return s, func() {
		contextSends.Lock()
		if s.refs--; s.refs == 0 {
			delete(contextSends.m, key)
		}
		contextSends.Unlock()
	}
}

// recoverApplyPanic logs a panic in a detached apply goroutine so it cannot take down the process.
func recoverApplyPanic(where string, attrs ...any) {
	if r := recover(); r != nil {
		slog.Error("pending apply: recovered from a panic", append([]any{"where", where, "panic", r, "stack", string(debug.Stack())}, attrs...)...)
	}
}

func contextSendsHeld() int {
	contextSends.Lock()
	defer contextSends.Unlock()
	return len(contextSends.m)
}
