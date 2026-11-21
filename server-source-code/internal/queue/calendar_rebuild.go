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
	"github.com/redis/go-redis/v9"
)

const (
	TypeCalendarRebuild  = "calendar-rebuild"
	TypeCalendarMaintain = "calendar-maintain"
	QueueCalendar        = "calendar"

	CalendarRebuildDebounce = 5 * time.Second
	CalendarRebuildMarkTTL  = 10 * time.Minute
	calendarRebuildTimeout  = 10 * time.Minute
	calendarMaintainUnique  = 23 * time.Hour
	calendarMaintainStagger = 10 * time.Second
)

type CalendarRebuildPayload struct {
	Host string `json:"host"`
	Full bool   `json:"full,omitempty"`
}

type CalendarRebuildFunc func(ctx context.Context, d *database.DB, full bool) error

func CalendarRebuildMarkKey(host string) string {
	return "calendar-rebuild:queued:" + host
}

func NewCalendarRebuildTask(host string, full bool) (*asynq.Task, error) {
	b, err := json.Marshal(CalendarRebuildPayload{Host: host, Full: full})
	if err != nil {
		return nil, err
	}
	opts := []asynq.Option{asynq.Queue(QueueCalendar), asynq.MaxRetry(5), asynq.Timeout(calendarRebuildTimeout), asynq.Retention(time.Hour)}
	if full {
		opts = append(opts, asynq.Unique(calendarMaintainUnique))
	} else {
		opts = append(opts, asynq.ProcessIn(CalendarRebuildDebounce))
	}
	return asynq.NewTask(TypeCalendarRebuild, b, opts...), nil
}

func RequestCalendarRebuild(ctx context.Context, rdb *redis.Client, q TaskEnqueuer, host string) error {
	if q == nil {
		return nil
	}
	if rdb != nil {
		fresh, err := rdb.SetNX(ctx, CalendarRebuildMarkKey(host), "1", CalendarRebuildMarkTTL).Result()
		if err == nil && !fresh {
			return nil
		}
	}
	task, err := NewCalendarRebuildTask(host, false)
	if err == nil {
		_, err = q.EnqueueContext(ctx, task)
	}
	if err != nil && rdb != nil {
		_ = rdb.Del(ctx, CalendarRebuildMarkKey(host)).Err()
	}
	return err
}

type CalendarRebuildHandler struct {
	defaultDB *database.DB
	poolCache *hostctx.PoolCache
	rdb       *redis.Client
	redisFor  func(ctx context.Context, host string) (*redis.Client, error)
	queue     TaskEnqueuer
	rebuild   CalendarRebuildFunc
	log       *slog.Logger
}

func NewCalendarRebuildHandler(defaultDB *database.DB, poolCache *hostctx.PoolCache, rdb *redis.Client, redisCache *hostctx.RedisCache, q TaskEnqueuer, fn CalendarRebuildFunc, log *slog.Logger) *CalendarRebuildHandler {
	if log == nil {
		log = slog.Default()
	}
	h := &CalendarRebuildHandler{defaultDB: defaultDB, poolCache: poolCache, rdb: rdb, queue: q, rebuild: fn, log: log}
	if redisCache != nil {
		h.redisFor = redisCache.GetOrCreate
	}
	return h
}

func (h *CalendarRebuildHandler) ProcessTask(ctx context.Context, t *asynq.Task) error {
	if h.rebuild == nil {
		return nil
	}
	if t.Type() == TypeCalendarMaintain {
		return h.fanOut(ctx)
	}
	var p CalendarRebuildPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return fmt.Errorf("calendar rebuild payload: %v: %w", err, asynq.SkipRetry)
	}
	if !p.Full {
		rdb := h.rdb
		if h.redisFor != nil && p.Host != "" {
			if c, err := h.redisFor(ctx, p.Host); err == nil && c != nil {
				rdb = c
			}
		}
		if rdb != nil {
			if err := rdb.Del(ctx, CalendarRebuildMarkKey(p.Host)).Err(); err != nil {
				h.log.Warn("calendar: could not clear the rebuild mark", "context", p.Host, "error", err)
			}
		}
	}
	ctx, d, err := resolveDBForHost(ctx, p.Host, h.defaultDB, h.poolCache)
	if err != nil {
		return err
	}
	return h.rebuild(hostctx.WithDB(ctx, d), d, p.Full)
}

func (h *CalendarRebuildHandler) fanOut(ctx context.Context) error {
	if h.queue == nil {
		return fmt.Errorf("calendar maintenance has no queue to fan out to: %w", asynq.SkipRetry)
	}
	hosts := []string{""}
	if h.poolCache != nil {
		hosts = append(hosts, h.poolCache.ListHosts()...)
	}
	for i, host := range hosts {
		task, err := NewCalendarRebuildTask(host, true)
		if err != nil {
			return err
		}
		if _, err := h.queue.EnqueueContext(ctx, task, asynq.ProcessIn(time.Duration(i)*calendarMaintainStagger)); err != nil && !errors.Is(err, asynq.ErrDuplicateTask) && !errors.Is(err, asynq.ErrTaskIDConflict) {
			h.log.Warn("calendar: could not queue a context rebuild", "context", host, "error", err)
		}
	}
	return nil
}
