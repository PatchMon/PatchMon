package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/hibiken/asynq"
)

const (
	TypeCalendarRebuild  = "calendar-rebuild"
	TypeCalendarMaintain = "calendar-maintain"
	QueueCalendar        = "calendar"

	CalendarRebuildDebounce = 5 * time.Second
	calendarRebuildUnique   = time.Minute
	calendarRebuildTimeout  = 10 * time.Minute
	calendarMaintainUnique  = 23 * time.Hour
	calendarMaintainStagger = 10 * time.Second
	calendarBusyDelay       = 15 * time.Second
	calendarAgedAfter       = 3
	calendarAgedWait        = 20 * time.Second
	calendarMaxDeferrals    = 12
	CalendarRebuildSlots    = 2
)

var (
	calendarRebuildSlots   = make(chan struct{}, CalendarRebuildSlots)
	calendarRebuildWaiters = make(chan struct{}, 1)
)

type CalendarRebuildPayload struct {
	Host      string `json:"host"`
	Full      bool   `json:"full,omitempty"`
	IfMissing bool   `json:"if_missing,omitempty"`
	Deferred  int    `json:"deferred,omitempty"`
}

type CalendarMaintainPayload struct {
	IfMissing bool `json:"if_missing,omitempty"`
}

type CalendarRebuildFunc func(ctx context.Context, d *database.DB, full, ifMissing bool) error

func NewCalendarFirstBuildsTask() (*asynq.Task, error) {
	b, err := json.Marshal(CalendarMaintainPayload{IfMissing: true})
	if err != nil {
		return nil, err
	}
	return asynq.NewTask(TypeCalendarMaintain, b, asynq.Queue(QueueCalendar), asynq.MaxRetry(0), asynq.Unique(10*time.Minute),
		asynq.Retention(time.Hour)), nil
}

type CalendarRebuildLater struct{ After time.Duration }

func (e *CalendarRebuildLater) Error() string {
	return fmt.Sprintf("calendar rebuild deferred for %s", e.After)
}

func newCalendarRebuildTask(p CalendarRebuildPayload, delay time.Duration) (*asynq.Task, error) {
	b, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	opts := []asynq.Option{asynq.Queue(QueueCalendar), asynq.MaxRetry(5), asynq.Timeout(calendarRebuildTimeout), asynq.ProcessIn(delay)}
	if p.Full {
		opts = append(opts, asynq.Unique(calendarMaintainUnique))
	} else {
		opts = append(opts, asynq.Unique(calendarRebuildUnique))
	}
	return asynq.NewTask(TypeCalendarRebuild, b, opts...), nil
}

func NewCalendarRebuildTask(host string, full bool) (*asynq.Task, error) {
	delay := CalendarRebuildDebounce
	if full {
		delay = 0
	}
	return newCalendarRebuildTask(CalendarRebuildPayload{Host: host, Full: full}, delay)
}

func RequestCalendarRebuild(ctx context.Context, q TaskEnqueuer, host string) error {
	if q == nil {
		return nil
	}
	task, err := NewCalendarRebuildTask(host, false)
	if err != nil {
		return err
	}
	if _, err := q.EnqueueContext(ctx, task); err != nil && !errors.Is(err, asynq.ErrDuplicateTask) && !errors.Is(err, asynq.ErrTaskIDConflict) {
		return err
	}
	return nil
}

type CalendarRebuildHandler struct {
	defaultDB *database.DB
	poolCache *hostctx.PoolCache
	queue     TaskEnqueuer
	rebuild   CalendarRebuildFunc
	slots     chan struct{}
	waiters   chan struct{}
	log       *slog.Logger
}

func NewCalendarRebuildHandler(defaultDB *database.DB, poolCache *hostctx.PoolCache, q TaskEnqueuer, fn CalendarRebuildFunc, log *slog.Logger) *CalendarRebuildHandler {
	if log == nil {
		log = slog.Default()
	}
	return &CalendarRebuildHandler{defaultDB: defaultDB, poolCache: poolCache, queue: q, rebuild: fn, slots: calendarRebuildSlots, waiters: calendarRebuildWaiters, log: log}
}

func (h *CalendarRebuildHandler) ProcessTask(ctx context.Context, t *asynq.Task) error {
	if h.rebuild == nil {
		return nil
	}
	if t.Type() == TypeCalendarMaintain {
		var m CalendarMaintainPayload
		if len(t.Payload()) > 0 {
			if err := json.Unmarshal(t.Payload(), &m); err != nil {
				return fmt.Errorf("calendar maintain payload: %v: %w", err, asynq.SkipRetry)
			}
		}
		return h.fanOut(ctx, m.IfMissing)
	}
	var p CalendarRebuildPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return fmt.Errorf("calendar rebuild payload: %v: %w", err, asynq.SkipRetry)
	}
	if !h.takeSlot(ctx, p.Deferred >= calendarAgedAfter) {
		return h.later(ctx, p, calendarBusyDelay)
	}
	defer func() { <-h.slots }()
	rctx, d, err := resolveDBForHost(ctx, p.Host, h.defaultDB, h.poolCache)
	if err != nil {
		return err
	}
	err = h.rebuild(hostctx.WithDB(rctx, d), d, p.Full, p.IfMissing)
	if later, ok := errors.AsType[*CalendarRebuildLater](err); ok {
		return h.later(ctx, p, later.After)
	}
	return err
}

func (h *CalendarRebuildHandler) takeSlot(ctx context.Context, aged bool) bool {
	select {
	case h.slots <- struct{}{}:
		return true
	default:
	}
	if !aged {
		return false
	}
	select {
	case h.waiters <- struct{}{}:
		defer func() { <-h.waiters }()
	default:
		return false
	}
	t := time.NewTimer(calendarAgedWait)
	defer t.Stop()
	select {
	case h.slots <- struct{}{}:
		return true
	case <-t.C:
		return false
	case <-ctx.Done():
		return false
	}
}

func (h *CalendarRebuildHandler) later(ctx context.Context, p CalendarRebuildPayload, delay time.Duration) error {
	if p.Deferred >= calendarMaxDeferrals {
		h.log.Warn("calendar: rebuild deferred too often, dropping it until the next change, read or daily build", "context", p.Host, "full", p.Full)
		return nil
	}
	if h.queue == nil {
		return fmt.Errorf("calendar rebuild for %q deferred with no queue", p.Host)
	}
	p.Deferred++
	task, err := newCalendarRebuildTask(p, delay)
	if err != nil {
		return err
	}
	if _, err := h.queue.EnqueueContext(ctx, task); err != nil && !errors.Is(err, asynq.ErrDuplicateTask) && !errors.Is(err, asynq.ErrTaskIDConflict) {
		return err
	}
	return nil
}

func (h *CalendarRebuildHandler) fanOut(ctx context.Context, ifMissing bool) error {
	if h.queue == nil {
		return fmt.Errorf("calendar maintenance has no queue to fan out to: %w", asynq.SkipRetry)
	}
	hosts := []string{""}
	if h.poolCache != nil {
		hosts = append(hosts, h.poolCache.ListHosts()...)
	}
	for i, host := range hosts {
		task, err := newCalendarRebuildTask(CalendarRebuildPayload{Host: host, Full: true, IfMissing: ifMissing}, time.Duration(i)*calendarMaintainStagger)
		if err != nil {
			return err
		}
		if _, err := h.queue.EnqueueContext(ctx, task); err != nil && !errors.Is(err, asynq.ErrDuplicateTask) && !errors.Is(err, asynq.ErrTaskIDConflict) {
			h.log.Warn("calendar: could not queue a context rebuild", "context", host, "error", err)
		}
	}
	return nil
}
