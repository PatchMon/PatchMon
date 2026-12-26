package queue

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
)

// TypeHypervisorMatch matches the hosts and guests of one context, or without a payload tidies every context.
const TypeHypervisorMatch = "hypervisor-match"

const (
	hypervisorMatchDebounce = time.Second
	hypervisorMatchMarkTTL  = 10 * time.Minute
	hypervisorMatchMaxWait  = time.Hour
)

// HypervisorMatchPayload names the context, and how often matching has failed in a row.
type HypervisorMatchPayload struct {
	Host     string `json:"host"`
	Failures int    `json:"failures,omitempty"`
}

func hypervisorMatchKey(host string) string { return "hypervisor-match:wanted:" + host }

func newHypervisorMatchTask(p HypervisorMatchPayload, wait time.Duration) (*asynq.Task, error) {
	b, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	return asynq.NewTask(TypeHypervisorMatch, b, asynq.Queue(QueueContextWork), asynq.MaxRetry(3), asynq.ProcessIn(wait)), nil
}

// RequestHypervisorMatch marks the context and queues one run, unless one is already on its way.
func RequestHypervisorMatch(ctx context.Context, rdb *redis.Client, q taskEnqueuer, host string) error {
	if rdb != nil {
		first, err := rdb.SetNX(ctx, hypervisorMatchKey(host), "1", hypervisorMatchMarkTTL).Result()
		if err != nil || !first {
			return err
		}
	}
	t, err := newHypervisorMatchTask(HypervisorMatchPayload{Host: host}, hypervisorMatchDebounce)
	if err == nil {
		_, err = q.Enqueue(t)
	}
	if err != nil && rdb != nil {
		rdb.Del(ctx, hypervisorMatchKey(host))
	}
	return err
}

// NewHypervisorMatchRequest returns a function that asks for one run of matching in the context it is given.
func NewHypervisorMatchRequest(rdb *redis.Client, redisCache *hostctx.RedisCache, q *asynq.Client, log *slog.Logger) func(ctx context.Context, host string) {
	return func(ctx context.Context, host string) {
		client := rdb
		if redisCache != nil && host != "" {
			c, err := redisCache.GetOrCreate(ctx, host)
			if err != nil {
				log.Warn("hypervisor: could not queue matching; the hourly run will do it", "context", host, "error", err)
				return
			}
			client = c
		}
		if err := RequestHypervisorMatch(ctx, client, q, host); err != nil {
			log.Warn("hypervisor: could not queue matching; the hourly run will do it", "context", host, "error", err)
		}
	}
}

// HypervisorMatchHandler runs matching in the context each task names.
type HypervisorMatchHandler struct {
	defaultDB *database.DB
	poolCache *hostctx.PoolCache
	rdb       *redis.Client
	redisFor  func(ctx context.Context, host string) (*redis.Client, error)
	queue     taskEnqueuer
	log       *slog.Logger
}

// NewHypervisorMatchHandler creates the handler; each task's Redis comes from redisCache, else rdb.
func NewHypervisorMatchHandler(defaultDB *database.DB, poolCache *hostctx.PoolCache, rdb *redis.Client, redisCache *hostctx.RedisCache, q *asynq.Client, log *slog.Logger) *HypervisorMatchHandler {
	if log == nil {
		log = slog.Default()
	}
	h := &HypervisorMatchHandler{defaultDB: defaultDB, poolCache: poolCache, rdb: rdb, log: log}
	if redisCache != nil {
		h.redisFor = redisCache.GetOrCreate
	}
	if q != nil {
		h.queue = q
	}
	return h
}

// ProcessTask implements asynq.Handler.
func (h *HypervisorMatchHandler) ProcessTask(ctx context.Context, t *asynq.Task) error {
	if len(t.Payload()) == 0 {
		sweepContexts(ctx, TypeHypervisorMatch, h.defaultDB, h.poolCache, h.log, func(ctx context.Context, d *database.DB, host string) {
			if d == nil {
				return
			}
			if err := store.NewHypervisorsStore(d).Tidy(hostctx.WithDB(ctx, d), time.Now().UTC()); err != nil {
				h.log.Warn("hypervisor: hourly matching failed", "context", host, "error", err)
			}
		})
		return nil
	}
	var p HypervisorMatchPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return fmt.Errorf("hypervisor match payload: %v: %w", err, asynq.SkipRetry)
	}
	rdb := h.rdb
	if h.redisFor != nil && p.Host != "" {
		if c, err := h.redisFor(ctx, p.Host); err == nil && c != nil {
			rdb = c
		}
	}
	ctx, d, err := resolveDBForHost(ctx, p.Host, h.defaultDB, h.poolCache)
	if err != nil {
		return err
	}
	ctx = hostctx.WithDB(ctx, d)
	err = store.NewHypervisorsStore(d).Match(ctx, time.Now().UTC(), func() {
		if rdb != nil {
			rdb.Del(ctx, hypervisorMatchKey(p.Host))
		}
	})
	if err == nil {
		return nil
	}
	return h.backOff(ctx, rdb, p, err)
}

// backOff tries again later and later. The mark stays set until then, so nothing that changes meanwhile starts another
// run that would fail the same way.
func (h *HypervisorMatchHandler) backOff(ctx context.Context, rdb *redis.Client, p HypervisorMatchPayload, cause error) error {
	wait := min(time.Minute<<min(p.Failures, 6), hypervisorMatchMaxWait)
	p.Failures++
	h.log.Warn("hypervisor: matching hosts and guests failed; links may be out of date", "context", p.Host, "failures", p.Failures, "retry_in", wait, "error", cause)
	if h.queue == nil {
		return cause
	}
	if rdb != nil {
		if err := rdb.Set(ctx, hypervisorMatchKey(p.Host), "1", wait+hypervisorMatchMarkTTL).Err(); err != nil {
			h.log.Warn("hypervisor: could not set the matching mark", "error", err)
		}
	}
	t, err := newHypervisorMatchTask(p, wait)
	if err != nil {
		return err
	}
	_, err = h.queue.Enqueue(t)
	return err
}
